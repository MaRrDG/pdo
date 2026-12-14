package web_test

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pdo/internal/seed"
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

func TestNoEmojiInRenderedViews(t *testing.T) {
	e := newEnv(t)
	views := []string{"brief", "plan", "intents", "wireframe", "approvals", "export", "history"}
	var bad []string
	plain := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if code, body := e.get(plain, "/signin"); code == 200 {
		bad = append(bad, scanText("GET /signin", body)...)
	}
	for _, u := range seed.Build().Users {
		c := e.client(u.ID)
		for _, v := range views {
			code, body := e.get(c, "/p/acme/"+v)
			if code != 200 {
				t.Fatalf("GET %s as %s = %d", v, u.Name, code)
			}
			bad = append(bad, scanText(fmt.Sprintf("GET /p/acme/%s as %s", v, u.Name), body)...)
		}
	}
	if len(bad) > 0 {
		t.Errorf("%d forbidden symbol rune(s) in rendered pages:\n%s", len(bad), strings.Join(bad, "\n"))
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
