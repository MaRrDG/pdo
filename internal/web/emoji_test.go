package web_test

import (
	"fmt"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"pdo/internal/seed"
	"pdo/internal/seed/seedtest"
	"pdo/internal/web"
)

// The UI uses the Lucide sprite for every symbol. Arrows, dingbats, emoji and
// the emoji variation selector render differently per platform, so neither
// our templates and static assets nor any rendered page may contain them.
func forbiddenRune(r rune) bool {
	return (r >= 0x2190 && r <= 0x2BFF) || // arrows, math/technical symbols, shapes, misc symbols, dingbats
		(r >= 0x2600 && r <= 0x27BF) || // misc symbols and dingbats (inside the range above; kept explicit)
		(r >= 0x1F000 && r <= 0x1FAFF) || // emoji blocks
		r == 0xFE0F // emoji presentation selector
}

// vendored files we do not own and that may legitimately carry such runes
// (e.g. inside minified regexes). datastar.js is scanned and currently clean,
// so nothing is excluded.
var vendored = map[string]bool{}

func scanText(name, text string) []string {
	var out []string
	for i, line := range strings.Split(text, "\n") {
		col := 0
		for _, r := range line {
			col++
			if forbiddenRune(r) {
				ctx := []rune(line)
				lo, hi := max(0, col-25), min(len(ctx), col+25)
				out = append(out, fmt.Sprintf("%s:%d:%d U+%04X %q in ...%s...", name, i+1, col, r, string(r), strings.TrimSpace(string(ctx[lo:hi]))))
			}
		}
	}
	return out
}

func TestNoEmojiInTemplatesAndStatic(t *testing.T) {
	var files []string
	for _, pat := range []string{"templates/*.html", "static/*.css", "static/*.js"} {
		m, err := filepath.Glob(pat)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	if len(files) < 5 {
		t.Fatalf("expected templates and static files, found %v", files)
	}
	var bad []string
	for _, f := range files {
		if vendored[filepath.Base(f)] {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		bad = append(bad, scanText(filepath.ToSlash(filepath.Join("internal/web", f)), string(b))...)
	}
	if len(bad) > 0 {
		t.Errorf("%d forbidden symbol rune(s) in source files (use the icon sprite):\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// chrome drops the client-content regions (data-client-content: the client's
// own words, rendered verbatim) and keeps everything the app renders itself.
func chrome(page string) string {
	var b strings.Builder
	pos := 0
	for _, r := range web.ClientRegions(page) {
		b.WriteString(page[pos:r[0]])
		pos = r[1]
	}
	b.WriteString(page[pos:])
	return b.String()
}

func TestNoEmojiInRenderedViews(t *testing.T) {
	e := newMultiEnv(t)
	views := []string{"brief", "plan", "intents", "wireframe", "approvals", "export", "history"}
	var bad []string
	plain := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if code, body := e.get(plain, "/signin"); code == 200 {
		bad = append(bad, scanText("GET /signin", body)...)
	}
	for _, u := range seed.Build().Users {
		c := e.client(u.ID)
		if code, body := e.get(c, "/projects"); code == 200 {
			bad = append(bad, scanText("GET /projects as "+u.Name, body)...)
		}
		for _, p := range seed.Projects() {
			for _, v := range views {
				path := "/p/" + p.Slug + "/" + v
				code, body := e.get(c, path)
				if code != 200 {
					t.Fatalf("GET %s as %s = %d", path, u.Name, code)
				}
				bad = append(bad, scanText(fmt.Sprintf("GET %s as %s", path, u.Name), chrome(body))...)
			}
		}
	}
	if len(bad) > 0 {
		t.Errorf("%d forbidden symbol rune(s) in rendered pages:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}

// The test project's brief carries a client marker (U+1F538): v0 is frozen
// and verbatim, so the brief page shows it inside the client-content region
// (and only there).
func TestClientBriefRendersVerbatim(t *testing.T) {
	e := newMultiEnv(t)
	_, page := e.get(e.client(seed.Ana), "/p/"+seedtest.Slug+"/brief")
	regions := web.ClientRegions(page)
	if len(regions) < 1 {
		t.Fatal("no client-content region on the brief page")
	}
	var pre string
	for _, r := range regions {
		if strings.HasPrefix(page[r[0]:], `<pre class="brief" data-client-content>`) {
			pre = page[r[0]:r[1]]
		}
	}
	if pre == "" {
		t.Fatal("the brief <pre> is not a client-content region")
	}
	if !strings.Contains(pre, seedtest.Marker+" Sample Co note") {
		t.Fatal("the brief lost the client's marker")
	}
	// strip the requirement marks: what remains is exactly the frozen brief
	text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(pre, "")
	if html.UnescapeString(text) != seedtest.Brief {
		t.Fatal("the rendered brief is not the verbatim v0 text")
	}
	if strings.ContainsRune(chrome(page), 0x1F538) {
		t.Fatal("the client's marker leaked outside the client-content region")
	}
	if len(scanText("probe", page)) == 0 {
		t.Fatal("the whole page must still contain the marker (scan would catch it without the region rule)")
	}
}

func TestClientRegionsMatchNesting(t *testing.T) {
	page := `<p>a</p><div data-client-content><div>x\U0001F538</div>y</div><b>z</b><pre class="brief" data-client-content>q<mark>m</mark></pre>!`
	rs := web.ClientRegions(page)
	if len(rs) != 2 {
		t.Fatalf("regions = %v", rs)
	}
	if got := page[rs[0][0]:rs[0][1]]; got != `<div data-client-content><div>x\U0001F538</div>y</div>` {
		t.Fatalf("first region = %q", got)
	}
	if got := chrome(page); got != `<p>a</p><b>z</b>!` {
		t.Fatalf("chrome = %q", got)
	}
}

func TestEmojiScannerCatches(t *testing.T) {
	for _, s := range []string{"a\u2192b", "\u2205", "React \u25be", "\u2705", "\U0001F680", "x\ufe0f", "\u2728"} {
		if len(scanText("probe", s)) != 1 {
			t.Errorf("scanner missed %q", s)
		}
	}
	if got := scanText("probe", "Social \u00b7 Posts, \u2014 dash, caf\u00e9"); len(got) != 0 {
		t.Errorf("false positive: %v", got)
	}
}
