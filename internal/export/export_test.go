package export_test

import (
	"context"
	"testing"

	"pdo/internal/export"
	"pdo/internal/seed"
)

func seedInput() export.Input {
	d := seed.Build()
	head := d.Versions[len(d.Versions)-1]
	names := map[string]string{}
	for _, u := range d.Users {
		names[u.ID] = u.Name
	}
	return export.Input{Project: d.Project, Baseline: d.Input, Version: head, HeadID: head.ID, Versions: d.Versions, Users: names}
}

func TestChecksOnSeedV3(t *testing.T) {
	in := seedInput()
	got := map[string]export.CheckResult{}
	for _, r := range export.Check(in) {
		got[r.Code] = r
	}
	want := map[string]string{
		"PKG001": "pass", // v3 is HEAD and Social plan is validated
		"PKG002": "pass", // baseline hash intact
		"PKG003": "pass",
		"PKG004": "pass",
		"PKG005": "pass", // publish-post flow validates
		"PKG006": "pass", // posts wireframe validates
		"PKG007": "warn", // feed.list, react, report, list_flagged are not in a flow
		"PKG008": "fail", // wireframe is accepted, not validated yet
		"PKG009": "pass",
		"PKG010": "warn", // REQ-006 stories / REQ-007 badges have no intent yet
	}
	for code, st := range want {
		if got[code].Status != st {
			t.Errorf("%s = %s, want %s (%v)", code, got[code].Status, st, got[code].Details)
		}
	}
	if export.Passed(export.Check(in)) {
		t.Fatal("v3 must not pass")
	}
	pkg := export.BuildPackage(in)
	if pkg.Format != "pdo.package/v0.1" || len(pkg.Intents) != 6 || len(pkg.Wireframes) != 0 || len(pkg.Flows) != 1 {
		t.Fatalf("unexpected package content: %d intents, %d flows, %d wireframes", len(pkg.Intents), len(pkg.Flows), len(pkg.Wireframes))
	}
	if len(pkg.Scope.Excluded) != 2 { // runs, events: plan not validated
		t.Fatalf("excluded = %v", pkg.Scope.Excluded)
	}
}

func TestPackageDeterministicAndTamperEvident(t *testing.T) {
	in := seedInput()
	a, _ := export.DraftJSON{}.Export(context.Background(), export.BuildPackage(in))
	b, _ := export.DraftJSON{}.Export(context.Background(), export.BuildPackage(seedInput()))
	if a.Hash != b.Hash || string(a.Bytes) != string(b.Bytes) {
		t.Fatal("same version must export byte-identical output")
	}
	y, _ := export.Ymirr{}.Export(context.Background(), export.BuildPackage(in))
	if !y.UnverifiedTargetContract || y.ContractVersion != "ymirr/UNDEFINED" {
		t.Fatal("ymirr stub must flag unverified contract")
	}
	in.Baseline.Brief += " (tampered)"
	for _, r := range export.Check(in) {
		if r.Code == "PKG002" && r.Status != "fail" {
			t.Fatal("PKG002 must detect a tampered baseline")
		}
	}
}
