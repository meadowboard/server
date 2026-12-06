package appmanifest

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"golang.org/x/text/language"
)

// Catalogues holds an app's message catalogues: locale, then message key,
// then message (specs/app-manifest.md, Localisation).
type Catalogues map[string]map[string]string

// DocumentFetcher fetches app documents. *Fetcher implements it.
type DocumentFetcher interface {
	Fetch(ctx context.Context, url string) ([]byte, error)
}

// FetchCatalogues fetches the catalogue of each of the manifest's locales
// from base_url/locales/<locale>.json. A catalogue that can't be fetched,
// or isn't a JSON object of strings, is left out.
func FetchCatalogues(ctx context.Context, f DocumentFetcher, m Manifest) Catalogues {
	out := Catalogues{}
	for _, locale := range m.Locales {
		u := strings.TrimSuffix(m.BaseURL, "/") + "/locales/" + url.PathEscape(locale) + ".json"
		raw, err := f.Fetch(ctx, u)
		if err != nil {
			if ctx.Err() != nil {
				return out
			}
			continue
		}
		var messages map[string]string
		if err := json.Unmarshal(raw, &messages); err != nil || messages == nil {
			continue
		}
		out[locale] = messages
	}
	return out
}

// Message returns the message for key in the best of the app's locales for
// the Accept-Language header value, falling back to en. ok is false when
// neither has it.
func (c Catalogues) Message(locales []string, acceptLanguage, key string) (msg string, ok bool) {
	if key == "" {
		return "", false
	}
	if prefs, _, err := language.ParseAcceptLanguage(acceptLanguage); err == nil && len(prefs) > 0 && len(locales) > 0 {
		tags := make([]language.Tag, len(locales))
		for i, l := range locales {
			tags[i], _ = language.Parse(l)
		}
		if _, idx, conf := language.NewMatcher(tags).Match(prefs...); conf != language.No {
			if msg, ok := c[locales[idx]][key]; ok {
				return msg, true
			}
		}
	}
	msg, ok = c["en"][key]
	return msg, ok
}
