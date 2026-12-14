package web

import (
	"html"
	"html/template"
	"regexp"
	"strings"
	"testing"

	"pdo/internal/domain"
)

// Review fix 9: values inside Datastar expressions in non-JS attributes
// (data-class:*, data-init) are JS string literals; a quote cannot break out.
func TestJSStrInDatastarAttributes(t *testing.T) {
	evil := `x' || alert(1) || '" onmouseover="alert(2)`
	tm := template.Must(template.New("t").Funcs(template.FuncMap{"jsstr": jsString}).
		Parse(`<i data-class:on="$sel == {{jsstr .}}"></i>`))
	var b strings.Builder
	if err := tm.Execute(&b, evil); err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`^<i data-class:on="([^"]*)"></i>$`).FindStringSubmatch(b.String())
	if m == nil {
		t.Fatalf("attribute broke out: %s", b.String())
	}
	if got, want := html.UnescapeString(m[1]), `$sel == `+jsString(evil); got != want {
		t.Fatalf("expression %q, want %q", got, want)
	}
	if !strings.HasPrefix(jsString(evil), `"x' || alert(1) || '\"`) {
		t.Fatalf("not a single JS string literal: %s", jsString(evil))
	}
}

func TestFlowSVGEscapesIntentKeys(t *testing.T) {
	f := &domain.BpmnFlow{ID: "f", Key: "f", Lanes: []domain.Lane{{ID: "l", Name: "L"}},
		Nodes: []domain.Node{{ID: "n", Type: "task", Label: "T", LaneID: "l", IntentID: "i"}}}
	s := &domain.Snapshot{Intents: map[string]*domain.Intent{"i": {ID: "i", Key: `a'b`}}}
	tgt := func(n domain.Node) *TargetVM {
		return &TargetVM{Sel: s.Intents[n.IntentID].Key, Label: s.Intents[n.IntentID].Key}
	}
	svg := string(renderFlowSVG(f, s, "", tgt))
	if strings.Contains(svg, `'a'b'`) || strings.Contains(svg, `x'y'`) {
		t.Fatalf("raw quote inside expression: %s", svg)
	}
	if !strings.Contains(svg, `$sel == &#34;a&#39;b&#34;`) {
		t.Fatalf("intent key not JSON-encoded: %s", svg)
	}
}
