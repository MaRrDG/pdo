// Package seedtest builds a second, test-only project so the multi-project
// machinery can be tested with more than the one project the demo ships.
// Only _test.go files import it; the demo binary never links it.
package seedtest

import (
	"sync"

	"pdo/internal/seed"
)

// The test project: a clone of the Acme seed under its own slug, ids and name.
const (
	Slug       = "demo2"
	ProjectID  = "prj_demo2"
	Name       = "Sample Co Field App"
	ClientName = "Sample Co"
)

// Marker is a non-ASCII glyph (U+1F538) the test brief carries, so tests can
// check that client content renders verbatim and only inside its region.
const Marker = "\U0001F538"

// Brief is the frozen v0 text of the test project: the Acme brief with a
// client note appended (appended, so every requirement's source span into
// the brief stays valid).
const Brief = seed.Brief + "\n\n" + Marker + " Sample Co note: field staff also log site visits offline."

// Build returns fresh data for the test project (new pointers on every call).
func Build() *seed.Data {
	d := seed.Build()
	d.Project.ID, d.Project.Slug, d.Project.Name, d.Project.ClientName = ProjectID, Slug, Name, ClientName
	d.Input.ProjectID, d.Input.Brief = ProjectID, Brief
	d.Input.ContentHash = d.Input.ComputeHash()
	for i := range d.Memberships {
		d.Memberships[i].ProjectID = ProjectID
	}
	for _, v := range d.Versions {
		v.ProjectID = ProjectID
	}
	return d
}

// Entry is the registry entry of the test project (Acme's demo script).
func Entry() seed.Entry {
	acme, _ := seed.ForSlug(seed.Slug)
	return seed.Entry{Slug: Slug, Build: Build, Demo: acme.Demo}
}

var once sync.Once

// Register adds the test project to the seed registry (once per test
// binary), so seed.Projects lists two projects and Reset finds its seed.
func Register() { once.Do(func() { seed.Register(Entry()) }) }
