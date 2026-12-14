package agents

import (
	"testing"

	"pdo/internal/domain"
	"pdo/internal/seed"
	"pdo/internal/seed/seedtest"
)

func TestProjectOf(t *testing.T) {
	acme, other := seed.Build(), seedtest.Build()
	head := func(d *seed.Data) *domain.Snapshot { return d.Versions[len(d.Versions)-1].Snapshot }
	unknown := domain.InitialInput{ProjectID: "prj_other", Brief: "pallets between depots"}
	byBrief := domain.InitialInput{Brief: acme.Input.Brief}
	cases := []struct {
		name string
		c    Context
		want string
	}{
		{"acme baseline", Context{Snapshot: domain.NewSnapshot(), Req: Request{Baseline: &acme.Input}}, projectAcme},
		{"acme brief only", Context{Snapshot: domain.NewSnapshot(), Req: Request{Baseline: &byBrief}}, projectAcme},
		// the test-only clone keeps the Acme brief, so it runs the Acme script
		{"acme clone baseline", Context{Snapshot: domain.NewSnapshot(), Req: Request{Baseline: &other.Input}}, projectAcme},
		{"unknown baseline wins over snapshot", Context{Snapshot: head(acme), Req: Request{Baseline: &unknown}}, ""},
		{"unknown baseline", Context{Snapshot: domain.NewSnapshot(), Req: Request{Baseline: &unknown}}, ""},
		{"acme snapshot", Context{Snapshot: head(acme)}, projectAcme},
		{"empty snapshot", Context{Snapshot: domain.NewSnapshot()}, ""},
		{"no snapshot", Context{}, ""},
	}
	for _, tc := range cases {
		if got := projectOf(tc.c); got != tc.want {
			t.Errorf("%s: projectOf = %q, want %q", tc.name, got, tc.want)
		}
	}
}
