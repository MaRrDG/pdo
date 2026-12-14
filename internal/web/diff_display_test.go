package web

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"pdo/internal/domain"
)

// Diff cells are display text: a type like list<User> reads as written
// (json.Marshal's HTML escaping of < as a unicode escape must not leak into
// the UI), and the template still escapes it once at render.
//
// uEsc is that escape, built so no tool turns it back into "<".
const uEsc = "\\" + "u003c"

func TestDiffShowsAngleBracketsLiterally(t *testing.T) {
	s := newViewServer(t)
	sn := s.app.Head().Snapshot
	field := domain.FieldSpec{Name: "participants", Type: "list<User>"}
	after, _ := json.Marshal(field) // HTML-escaped, as stored ops are
	if !strings.Contains(string(after), uEsc) {
		t.Fatalf("fixture: expected HTML-escaped JSON, got %s", after)
	}
	ops := []domain.Op{
		{Kind: domain.OpUpdate, EntityType: domain.TypeIntent, EntityID: "int_post_create", Path: "/input/0", Before: json.RawMessage(`"a & b"`), After: after},
		{Kind: domain.OpUpdate, EntityType: domain.TypeIntent, EntityID: "int_post_create", Path: "/description", After: json.RawMessage(`"` + strings.Repeat("é", 200) + `"`)},
	}
	rows := diffRows(sn, ops, nil)
	if got := rows[0].After; !strings.Contains(got, `list<User>`) || strings.Contains(got, uEsc) {
		t.Fatalf("diff After = %q, want list<User> literally", got)
	}
	if rows[0].Before != `"a & b"` {
		t.Fatalf("diff Before = %q", rows[0].Before)
	}
	if got := []rune(rows[1].After); len(got) != 138 || !strings.HasSuffix(string(got), "…") || strings.ContainsRune(string(got), utf8.RuneError) {
		t.Fatalf("long value not cut on a rune boundary: %q", string(got))
	}
	var b strings.Builder
	if err := s.tmpl.ExecuteTemplate(&b, "diff", rows); err != nil {
		t.Fatal(err)
	}
	if html := b.String(); !strings.Contains(html, `list&lt;User&gt;`) || strings.Contains(html, uEsc) || strings.Contains(html, `&amp;lt;`) {
		t.Fatalf("rendered diff escapes wrongly:\n%s", html)
	}
}
