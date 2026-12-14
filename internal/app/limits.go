package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"pdo/internal/domain"
)

// Limits bound how fast and how far one demo instance can grow. Every write
// clones the whole snapshot into a new Version, so the public demo caps the
// rate per user and the total since the seed (Reset starts over).
type Limits struct {
	FlagEvery      time.Duration // min gap between two ambiguity flags by one user
	WritesPerMin   int           // versions + new change requests one user may create per minute
	MaxVersions    int           // versions created since the seed / last reset
	MaxCRs         int           // change requests created since the seed / last reset
	MaxAmbiguities int           // ambiguities recorded on one entity
}

// DefaultLimits are the public-demo limits.
func DefaultLimits() Limits {
	return Limits{FlagEvery: 2 * time.Second, WritesPerMin: 30, MaxVersions: 150, MaxCRs: 300, MaxAmbiguities: 10}
}

// ErrDemoLimit is returned once the demo has grown to its cap.
var ErrDemoLimit = errors.New("Demo limit reached") //nolint:staticcheck // shown to users as is

// SetClock replaces the clock (tests).
func (a *App) SetClock(now func() time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// markSeed records the store size the caps are counted from (New, Reset).
func (a *App) markSeed() {
	a.seedVersions = len(a.st.Versions())
	a.seedCRs = len(a.st.ChangeRequests())
	a.writes = map[string][]time.Time{}
	a.lastFlag = map[string]time.Time{}
}

// checkWriteRate refuses a write when user already made WritesPerMin
// writes in the last minute. Caller holds a.mu.
func (a *App) checkWriteRate(user string) error {
	if a.Limits.WritesPerMin <= 0 {
		return nil
	}
	now := a.now()
	keep := a.writes[user][:0]
	for _, t := range a.writes[user] {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	a.writes[user] = keep
	if len(keep) >= a.Limits.WritesPerMin {
		wait := time.Minute - now.Sub(keep[0])
		return fmt.Errorf("%w: at most %d changes per minute; try again in %ds", ErrRateLimited, a.Limits.WritesPerMin, int(wait.Seconds())+1)
	}
	return nil
}

func (a *App) noteWrite(user string) {
	if a.Limits.WritesPerMin > 0 {
		a.writes[user] = append(a.writes[user], a.now())
	}
}

func (a *App) checkVersionCap() error {
	if n := len(a.st.Versions()) - a.seedVersions; a.Limits.MaxVersions > 0 && n >= a.Limits.MaxVersions {
		return fmt.Errorf("%w: %d versions since the seed. Use Reset demo to start over", ErrDemoLimit, n)
	}
	return nil
}

func (a *App) checkCRCap() error {
	if n := len(a.st.ChangeRequests()) - a.seedCRs; a.Limits.MaxCRs > 0 && n >= a.Limits.MaxCRs {
		return fmt.Errorf("%w: %d change requests since the seed. Use Reset demo to start over", ErrDemoLimit, n)
	}
	return nil
}

// normAmbiguity folds case, whitespace and trailing punctuation so the same
// question asked twice is recognised as a duplicate.
func normAmbiguity(s string) string {
	s = strings.Join(strings.Fields(strings.ToLower(s)), " ")
	return strings.TrimRightFunc(s, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) })
}

// checkAmbiguities refuses a flag when the entity already holds
// MaxAmbiguities or the same question.
func (a *App) checkAmbiguities(sn *domain.Snapshot, entityType, entityID, text string) error {
	raw, _ := sn.Raw(entityType, entityID)
	var ent struct {
		Ambiguities []domain.Ambiguity `json:"ambiguities"`
	}
	_ = json.Unmarshal(raw, &ent)
	want := normAmbiguity(text)
	for _, am := range ent.Ambiguities {
		if normAmbiguity(am.Text) == want {
			return fmt.Errorf("%w: this question is already flagged here", ErrInvalid)
		}
	}
	if a.Limits.MaxAmbiguities > 0 && len(ent.Ambiguities) >= a.Limits.MaxAmbiguities {
		return fmt.Errorf("%w: %d open questions already; resolve some before flagging more", ErrInvalid, len(ent.Ambiguities))
	}
	return nil
}
