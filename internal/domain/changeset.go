package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Op kinds.
const (
	OpAdd        = "add"
	OpRemove     = "remove"
	OpUpdate     = "update"
	OpAssign     = "assign"
	OpUnassign   = "unassign"
	OpTransition = "transition"
	OpLock       = "lock"
	OpUnlock     = "unlock"
	// Pseudo-ops evaluated by the policy engine but never applied.
	OpApprove = "approve"
	OpExport  = "export"
)

// Op is one change. Path is a JSON pointer inside the entity; list items are
// addressed by their stable key (id | key | name | code), never by index.
type Op struct {
	Kind        string          `json:"kind"`
	EntityType  string          `json:"entity_type"`
	EntityID    string          `json:"entity_id"`
	Path        string          `json:"path,omitempty"`
	Before      json.RawMessage `json:"before,omitempty"`
	After       json.RawMessage `json:"after,omitempty"`
	OriginAgent string          `json:"origin_agent,omitempty"` // provenance: which agent produced this op
	Derived     bool            `json:"derived,omitempty"`      // added by platform code (e.g. stale marking)
}

// ChangeSet is a diff against a base version.
type ChangeSet struct {
	BaseVersionID string `json:"base_version_id"`
	Ops           []Op   `json:"ops"`
}

// ErrConflict is returned when an op's Before does not match the current value.
var ErrConflict = errors.New("conflict")

// TransitionTarget returns the target status for a /status transition/update op.
func (o Op) TransitionTarget() (Status, bool) {
	if o.Path != "/status" || len(o.After) == 0 {
		return "", false
	}
	var s Status
	if err := json.Unmarshal(o.After, &s); err != nil {
		return "", false
	}
	return s, true
}

// StatusTargets returns every status value the op would write, detected
// semantically: the value of a ".../status" path, or any "status" string
// anywhere inside an object/array After (whole-entity update, add of an
// entity or of a nested item such as a screen).
func (o Op) StatusTargets() []Status {
	if len(o.After) == 0 {
		return nil
	}
	if o.Path == "/status" || strings.HasSuffix(o.Path, "/status") {
		var s Status
		if err := json.Unmarshal(o.After, &s); err != nil {
			return nil
		}
		return []Status{s}
	}
	v, err := decode(o.After)
	if err != nil {
		return nil
	}
	var out []Status
	collectStatus(v, &out)
	return out
}

func collectStatus(v any, out *[]Status) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok && k == "status" {
				*out = append(*out, Status(s))
				continue
			}
			collectStatus(x, out)
		}
	case []any:
		for _, x := range t {
			collectStatus(x, out)
		}
	}
}

// WritesStatus is true when the op would write status s (see StatusTargets).
func (o Op) WritesStatus(s Status) bool {
	switch o.Kind {
	case OpRemove, OpUnlock, OpApprove, OpExport:
		return false
	}
	for _, x := range o.StatusTargets() {
		if x == s {
			return true
		}
	}
	return false
}

// IsValidateOp is true for any op that would set a status to validated,
// whatever its kind or path (transition, whole-entity update, add, ...).
func (o Op) IsValidateOp() bool { return o.WritesStatus(StatusValidated) }

// IsLockOp is true for lock/unlock ops and for any op touching a Lock entity.
func (o Op) IsLockOp() bool {
	return o.Kind == OpLock || o.Kind == OpUnlock || (o.EntityType == TypeLock && o.Kind != OpApprove)
}

// StatusIndex maps "type/id<pointer>" to every status string stored in the
// snapshot: entity statuses and nested ones (e.g. wireframe screens).
func (s *Snapshot) StatusIndex() map[string]Status {
	out := map[string]Status{}
	for _, t := range EntityTypes {
		for _, id := range s.IDs(t) {
			raw, ok := s.Raw(t, id)
			if !ok {
				continue
			}
			v, err := decode(raw)
			if err != nil {
				continue
			}
			indexStatus(v, t+"/"+id, out)
		}
	}
	return out
}

func indexStatus(v any, path string, out map[string]Status) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			if s, ok := x.(string); ok && k == "status" {
				out[path+"/status"] = Status(s)
				continue
			}
			indexStatus(x, path+"/"+escapeSeg(k), out)
		}
	case []any:
		kf := listKeyField(t)
		for i, x := range t {
			seg := strconv.Itoa(i)
			if kf != "" {
				seg = elemKey(x, kf)
			}
			indexStatus(x, path+"/"+escapeSeg(seg), out)
		}
	}
}

// MustJSON marshals or panics (for building ops in code).
func MustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// ---- generic JSON helpers ----

func decode(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func canon(v any) string {
	if v == nil {
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func canonRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	v, err := decode(raw)
	if err != nil {
		return string(raw)
	}
	return canon(v)
}

// JSONEqual compares two raw JSON values canonically.
func JSONEqual(a, b json.RawMessage) bool { return canonRaw(a) == canonRaw(b) }

func escapeSeg(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func unescapeSeg(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
}

func splitPath(p string) []string {
	if p == "" || p == "/" {
		return nil
	}
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i := range parts {
		parts[i] = unescapeSeg(parts[i])
	}
	return parts
}

var keyFields = []string{"id", "key", "name", "code"}

// listKeyField returns the key field shared by all elements (unique values), or "".
func listKeyField(lists ...[]any) string {
	for _, kf := range keyFields {
		ok := true
		any1 := false
		for _, l := range lists {
			seen := map[string]bool{}
			for _, e := range l {
				m, isMap := e.(map[string]any)
				if !isMap {
					ok = false
					break
				}
				s, isStr := m[kf].(string)
				if !isStr || s == "" || seen[s] {
					ok = false
					break
				}
				seen[s] = true
				any1 = true
			}
			if !ok {
				break
			}
		}
		if ok && any1 {
			return kf
		}
	}
	return ""
}

func elemKey(e any, kf string) string {
	if m, ok := e.(map[string]any); ok {
		if s, ok := m[kf].(string); ok {
			return s
		}
	}
	return ""
}

// findInList locates a list element by key (or numeric index as a fallback).
func findInList(l []any, seg string) int {
	kf := listKeyField(l)
	if kf != "" {
		for i, e := range l {
			if elemKey(e, kf) == seg {
				return i
			}
		}
	}
	if kf == "" {
		if i, err := strconv.Atoi(seg); err == nil && i >= 0 && i < len(l) {
			return i
		}
	}
	return -1
}

func getAt(doc any, segs []string) (any, bool) {
	cur := doc
	for _, s := range segs {
		switch c := cur.(type) {
		case map[string]any:
			v, ok := c[s]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			i := findInList(c, s)
			if i < 0 {
				return nil, false
			}
			cur = c[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

// setAt sets (or with del=true deletes; with add=true inserts) the value at segs.
// It returns the updated root (lists may be reallocated).
func setAt(doc any, segs []string, val any, del, add bool) (any, error) {
	if len(segs) == 0 {
		if del {
			return nil, nil
		}
		return val, nil
	}
	s := segs[0]
	rest := segs[1:]
	switch c := doc.(type) {
	case map[string]any:
		if len(rest) == 0 {
			if del {
				delete(c, s)
				return c, nil
			}
			if add {
				if _, exists := c[s]; exists {
					return nil, fmt.Errorf("%w: key %q already exists", ErrConflict, s)
				}
			}
			c[s] = val
			return c, nil
		}
		child, ok := c[s]
		if !ok {
			if add && len(rest) == 1 {
				// adding an element into a list that does not exist yet
				child = []any{}
			} else {
				return nil, fmt.Errorf("%w: missing %q", ErrConflict, s)
			}
		}
		nv, err := setAt(child, rest, val, del, add)
		if err != nil {
			return nil, err
		}
		c[s] = nv
		return c, nil
	case []any:
		if len(rest) == 0 {
			if add || s == "-" {
				if s != "-" {
					if findInList(c, s) >= 0 {
						return nil, fmt.Errorf("%w: list item %q already exists", ErrConflict, s)
					}
					kf := listKeyField(append(append([]any{}, c...), val))
					if kf == "" || elemKey(val, kf) != s {
						return nil, fmt.Errorf("added list item key does not match path segment %q", s)
					}
				}
				return append(c, val), nil
			}
			i := findInList(c, s)
			if i < 0 {
				return nil, fmt.Errorf("%w: list item %q not found", ErrConflict, s)
			}
			if del {
				return append(c[:i:i], c[i+1:]...), nil
			}
			c[i] = val
			return c, nil
		}
		i := findInList(c, s)
		if i < 0 {
			return nil, fmt.Errorf("%w: list item %q not found", ErrConflict, s)
		}
		nv, err := setAt(c[i], rest, val, del, add)
		if err != nil {
			return nil, err
		}
		c[i] = nv
		return c, nil
	}
	return nil, fmt.Errorf("%w: cannot descend into scalar at %q", ErrConflict, s)
}

// ---- Apply ----

// Apply returns a new snapshot with the changeset applied. The base is not
// modified. Every op checks its Before against the current value, so applying
// a stale changeset fails with ErrConflict (used for rebase / conflicted CRs).
func Apply(base *Snapshot, cs ChangeSet) (*Snapshot, error) {
	out := base.Clone()
	for i, op := range cs.Ops {
		if err := applyOp(out, op); err != nil {
			return nil, fmt.Errorf("op %d (%s %s %s%s): %w", i, op.Kind, op.EntityType, op.EntityID, op.Path, err)
		}
	}
	return out, nil
}

func applyOp(s *Snapshot, op Op) error {
	cur, exists := s.Raw(op.EntityType, op.EntityID)
	switch op.Kind {
	case OpApprove, OpExport:
		return fmt.Errorf("pseudo-op %q cannot be applied", op.Kind)
	}
	if op.Path == "" {
		switch op.Kind {
		case OpAdd, OpLock:
			if exists {
				return fmt.Errorf("%w: %s %s already exists", ErrConflict, op.EntityType, op.EntityID)
			}
			return s.SetRaw(op.EntityType, op.EntityID, op.After)
		case OpRemove, OpUnlock:
			if !exists {
				return fmt.Errorf("%w: %s %s not found", ErrConflict, op.EntityType, op.EntityID)
			}
			if !JSONEqual(cur, op.Before) {
				return fmt.Errorf("%w: %s %s changed since base", ErrConflict, op.EntityType, op.EntityID)
			}
			s.Delete(op.EntityType, op.EntityID)
			return nil
		case OpUpdate:
			if !exists || !JSONEqual(cur, op.Before) {
				return fmt.Errorf("%w: %s %s changed since base", ErrConflict, op.EntityType, op.EntityID)
			}
			return s.SetRaw(op.EntityType, op.EntityID, op.After)
		}
		return fmt.Errorf("op kind %q needs a path", op.Kind)
	}
	if !exists {
		return fmt.Errorf("%w: %s %s not found", ErrConflict, op.EntityType, op.EntityID)
	}
	doc, err := decode(cur)
	if err != nil {
		return err
	}
	segs := splitPath(op.Path)
	curVal, has := getAt(doc, segs)
	after, err := decode(op.After)
	if err != nil {
		return err
	}
	switch op.Kind {
	case OpAdd:
		if has {
			return fmt.Errorf("%w: %s already exists", ErrConflict, op.Path)
		}
		doc, err = setAt(doc, segs, after, false, true)
	case OpRemove:
		if !has || canon(curVal) != canonRaw(op.Before) {
			return fmt.Errorf("%w: %s changed since base", ErrConflict, op.Path)
		}
		doc, err = setAt(doc, segs, nil, true, false)
	case OpUpdate, OpTransition:
		if len(op.Before) == 0 {
			if has {
				return fmt.Errorf("%w: %s already set", ErrConflict, op.Path)
			}
		} else if !has || canon(curVal) != canonRaw(op.Before) {
			return fmt.Errorf("%w: %s is %s, expected %s", ErrConflict, op.Path, canon(curVal), canonRaw(op.Before))
		}
		if len(op.After) == 0 {
			doc, err = setAt(doc, segs, nil, true, false)
		} else {
			doc, err = setAt(doc, segs, after, false, false)
		}
	case OpAssign, OpUnassign:
		var list []any
		if has {
			l, ok := curVal.([]any)
			if !ok {
				return fmt.Errorf("%s is not a list", op.Path)
			}
			list = l
		}
		idx := -1
		for i, e := range list {
			if canon(e) == canon(after) {
				idx = i
			}
		}
		if op.Kind == OpAssign {
			if idx >= 0 {
				return fmt.Errorf("%w: already assigned", ErrConflict)
			}
			list = append(list, after)
		} else {
			if idx < 0 {
				return fmt.Errorf("%w: not assigned", ErrConflict)
			}
			list = append(list[:idx:idx], list[idx+1:]...)
		}
		if len(list) == 0 {
			doc, err = setAt(doc, segs, nil, true, false)
		} else {
			doc, err = setAt(doc, segs, list, false, false)
		}
	default:
		return fmt.Errorf("op kind %q not supported with a path", op.Kind)
	}
	if err != nil {
		return err
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return s.SetRaw(op.EntityType, op.EntityID, b)
}

// ---- Diff ----

// Diff computes a deterministic changeset that turns a into b: entities are
// ordered by type then stable ID, fields by sorted key, list items by key.
func Diff(a, b *Snapshot) ChangeSet {
	if a == nil {
		a = NewSnapshot()
	}
	cs := ChangeSet{}
	for _, t := range EntityTypes {
		ids := map[string]bool{}
		for _, id := range a.IDs(t) {
			ids[id] = true
		}
		for _, id := range b.IDs(t) {
			ids[id] = true
		}
		sorted := make([]string, 0, len(ids))
		for id := range ids {
			sorted = append(sorted, id)
		}
		sort.Strings(sorted)
		for _, id := range sorted {
			ra, ina := a.Raw(t, id)
			rb, inb := b.Raw(t, id)
			switch {
			case !ina && inb:
				k := OpAdd
				if t == TypeLock {
					k = OpLock
				}
				cs.Ops = append(cs.Ops, Op{Kind: k, EntityType: t, EntityID: id, After: rb})
			case ina && !inb:
				k := OpRemove
				if t == TypeLock {
					k = OpUnlock
				}
				cs.Ops = append(cs.Ops, Op{Kind: k, EntityType: t, EntityID: id, Before: ra})
			default:
				va, _ := decode(ra)
				vb, _ := decode(rb)
				diffValue(&cs, t, id, "", va, vb)
			}
		}
	}
	return cs
}

func rawOrNil(v any, present bool) json.RawMessage {
	if !present {
		return nil
	}
	b, _ := json.Marshal(v)
	return b
}

func diffValue(cs *ChangeSet, t, id, path string, a, b any) {
	if canon(a) == canon(b) {
		return
	}
	emit := func(kind, p string, before, after json.RawMessage) {
		if p == "/status" && kind == OpUpdate {
			kind = OpTransition
		}
		if strings.HasSuffix(p, "/status") && kind == OpUpdate {
			kind = OpTransition
		}
		cs.Ops = append(cs.Ops, Op{Kind: kind, EntityType: t, EntityID: id, Path: p, Before: before, After: after})
	}
	switch av := a.(type) {
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok {
			break
		}
		keys := map[string]bool{}
		for k := range av {
			keys[k] = true
		}
		for k := range bv {
			keys[k] = true
		}
		sorted := make([]string, 0, len(keys))
		for k := range keys {
			sorted = append(sorted, k)
		}
		sort.Strings(sorted)
		for _, k := range sorted {
			x, inA := av[k]
			y, inB := bv[k]
			p := path + "/" + escapeSeg(k)
			switch {
			case inA && !inB:
				emit(OpUpdate, p, rawOrNil(x, true), nil)
			case !inA && inB:
				emit(OpUpdate, p, nil, rawOrNil(y, true))
			default:
				diffValue(cs, t, id, p, x, y)
			}
		}
		return
	case []any:
		bv, ok := b.([]any)
		if !ok {
			break
		}
		kf := listKeyField(av, bv)
		if kf == "" {
			break
		}
		inA := map[string]any{}
		var orderA []string
		for _, e := range av {
			k := elemKey(e, kf)
			inA[k] = e
			orderA = append(orderA, k)
		}
		inB := map[string]any{}
		var orderB []string
		for _, e := range bv {
			k := elemKey(e, kf)
			inB[k] = e
			orderB = append(orderB, k)
		}
		// Expected order after apply: survivors in a-order, then additions in b-order.
		var expected []string
		for _, k := range orderA {
			if _, ok := inB[k]; ok {
				expected = append(expected, k)
			}
		}
		for _, k := range orderB {
			if _, ok := inA[k]; !ok {
				expected = append(expected, k)
			}
		}
		if strings.Join(expected, "\x00") != strings.Join(orderB, "\x00") {
			break // reorder: replace the whole list
		}
		for _, k := range orderA {
			if _, ok := inB[k]; !ok {
				emit(OpRemove, path+"/"+escapeSeg(k), rawOrNil(inA[k], true), nil)
			}
		}
		for _, k := range orderA {
			if y, ok := inB[k]; ok {
				diffValue(cs, t, id, path+"/"+escapeSeg(k), inA[k], y)
			}
		}
		for _, k := range orderB {
			if _, ok := inA[k]; !ok {
				emit(OpAdd, path+"/"+escapeSeg(k), nil, rawOrNil(inB[k], true))
			}
		}
		return
	}
	emit(OpUpdate, path, rawOrNil(a, a != nil), rawOrNil(b, b != nil))
}

// ---- display helpers ----

// Short renders a raw JSON value compactly for diff views. It is display
// text, not JSON for a script: <, > and & stay literal ("list<User>"),
// never json.Marshal's unicode escapes; html/template escapes them at render.
// Long values are cut on a rune boundary.
func Short(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "∅"
	}
	s := string(raw)
	if v, err := decode(raw); err == nil {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		if enc.Encode(v) == nil {
			s = strings.TrimSuffix(b.String(), "\n")
		}
	}
	if r := []rune(s); len(r) > 140 {
		s = string(r[:137]) + "…"
	}
	return s
}
