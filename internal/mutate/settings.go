package mutate

import (
	"context"
	"net/http"
	"regexp"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// localePattern is a BCP 47 tag of a language with an optional script and
// region, such as en, cs or pt-BR.
var localePattern = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z][a-z]{3})?(-[A-Z]{2})?$`)

type updateWorkspaceSettingsArgs struct {
	Fields struct {
		DefaultLocale *string `json:"default_locale"`
		Timezone      *string `json:"timezone"`
		WeekStartsOn  *string `json:"week_starts_on"`
	} `json:"fields"`
}

// updateWorkspaceSettings implements
// specs/mutations/updateWorkspaceSettings.md.
func updateWorkspaceSettings(ctx context.Context, m *Mutation) error {
	var a updateWorkspaceSettingsArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if role := m.Caller.Viewer.Role; role != "owner" && role != "admin" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	cur, err := m.Tx.LockSettings(ctx)
	if err != nil {
		return err
	}
	next := cur
	if f := a.Fields.DefaultLocale; f != nil {
		if !localePattern.MatchString(*f) {
			return InvalidArg("/fields/default_locale")
		}
		next.DefaultLocale = *f
	}
	if f := a.Fields.Timezone; f != nil {
		if *f == "" || *f == "Local" {
			return InvalidArg("/fields/timezone")
		}
		if _, err := time.LoadLocation(*f); err != nil {
			return InvalidArg("/fields/timezone")
		}
		next.Timezone = *f
	}
	if f := a.Fields.WeekStartsOn; f != nil {
		next.WeekStartsOn = *f
	}
	if next.DefaultLocale == cur.DefaultLocale && next.Timezone == cur.Timezone && next.WeekStartsOn == cur.WeekStartsOn {
		return nil // nothing changes
	}
	if next.Version, err = m.Tx.UpdateSettings(ctx, next, m.Now); err != nil {
		return err
	}
	next.UpdatedAt = m.Now
	changes := map[string]fieldChange{}
	for key, pair := range map[string][2]string{
		"default_locale": {cur.DefaultLocale, next.DefaultLocale},
		"timezone":       {cur.Timezone, next.Timezone},
		"week_starts_on": {cur.WeekStartsOn, next.WeekStartsOn},
	} {
		if pair[0] != pair[1] {
			changes[key] = fieldChange{From: pair[0], To: pair[1]}
		}
	}
	return m.Emit(ctx, "settings.updated", store.Subject{Kind: "settings", ID: m.exec.WorkspaceID}, struct {
		Settings wire.Settings          `json:"settings"`
		Changes  map[string]fieldChange `json:"changes"`
	}{wire.FromSettings(next), changes})
}
