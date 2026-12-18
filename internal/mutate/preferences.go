package mutate

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"

	"github.com/meadowboard/server/internal/store"
)

var (
	preferenceChoices = map[string][]string{
		"theme":    {"system", "light", "dark"},
		"contrast": {"system", "standard", "more"},
		"density":  {"system", "compact", "comfortable"},
		"motion":   {"system", "reduced", "off"},
		"sidebar":  {"start", "end"},
		// The first day of the week and the clock; system follows the
		// conventions of the person's language and region.
		"week_start":  {"system", "monday", "saturday", "sunday"},
		"time_format": {"system", "12h", "24h"},
	}
	// languageTag is a BCP 47 language tag, loosely: a language and
	// optional subtags.
	languageTag = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8})*$`)
)

func validPreference(key, value string) bool {
	if key == "language" {
		return value == "system" || (len(value) <= 35 && languageTag.MatchString(value))
	}
	choices, ok := preferenceChoices[key]
	return ok && slices.Contains(choices, value)
}

// setPreferences implements specs/mutations/setPreferences.md.
func setPreferences(ctx context.Context, m *Mutation) error {
	var a struct {
		Preferences map[string]json.RawMessage `json:"preferences"`
	}
	if err := m.DecodeArgs(&a); err != nil || len(a.Preferences) == 0 {
		return InvalidArg("/preferences")
	}
	changes := store.Preferences{}
	keys := slices.Sorted(maps.Keys(a.Preferences))
	for _, k := range keys {
		var v string
		if json.Unmarshal(a.Preferences[k], &v) != nil || !validPreference(k, v) {
			return InvalidArg("/preferences/" + k)
		}
		changes[k] = v
	}
	after, changed, err := m.Tx.SetPreferences(ctx, m.Caller.Actor.ID, changes, m.Now)
	if err != nil || !changed {
		return err
	}
	return m.EmitToPerson(ctx, "preferences.changed", store.Subject{Kind: "actor", ID: m.Caller.Actor.ID}, m.Caller.Actor.ID,
		struct {
			Preferences store.Preferences `json:"preferences"`
		}{after})
}
