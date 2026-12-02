// Package locales holds the server's ICU MessageFormat catalogues and looks
// messages up for a request's preferred language.
//
// Only en is maintained here. Translators add other languages through
// Weblate.
package locales

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"golang.org/x/text/language"
)

//go:embed *.json
var files embed.FS

// Catalog holds every message in every available language.
type Catalog struct {
	messages map[language.Tag]map[string]string
	tags     []language.Tag // in matcher order
	matcher  language.Matcher
	fallback language.Tag
}

// Load reads the embedded catalogues. en is the fallback language and must
// exist.
func Load() (*Catalog, error) { return load(files) }

func load(fsys fs.FS) (*Catalog, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	c := &Catalog{messages: map[language.Tag]map[string]string{}, fallback: language.English}
	tags := []language.Tag{language.English} // the matcher's first tag is its default
	for _, e := range entries {
		name := e.Name()
		if path.Ext(name) != ".json" {
			continue
		}
		tag, err := language.Parse(strings.TrimSuffix(name, ".json"))
		if err != nil {
			return nil, fmt.Errorf("locales: %s: %w", name, err)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		msgs := map[string]string{}
		if err := json.Unmarshal(data, &msgs); err != nil {
			return nil, fmt.Errorf("locales: %s: %w", name, err)
		}
		c.messages[tag] = msgs
		if tag != language.English {
			tags = append(tags, tag)
		}
	}
	if _, ok := c.messages[language.English]; !ok {
		return nil, fmt.Errorf("locales: en.json is missing")
	}
	c.tags = tags
	c.matcher = language.NewMatcher(tags)
	return c, nil
}

// Message returns the message for key in the best language for the
// Accept-Language header value, falling back to en and then to the key
// itself.
func (c *Catalog) Message(acceptLanguage, key string) string {
	tag := c.fallback
	if prefs, _, err := language.ParseAcceptLanguage(acceptLanguage); err == nil && len(prefs) > 0 {
		_, idx, conf := c.matcher.Match(prefs...)
		if conf != language.No {
			tag = c.tags[idx]
		}
	}
	if msg, ok := c.messages[tag][key]; ok {
		return msg
	}
	if msg, ok := c.messages[c.fallback][key]; ok {
		return msg
	}
	return key
}

// Has reports whether key exists in the fallback language.
func (c *Catalog) Has(key string) bool {
	_, ok := c.messages[c.fallback][key]
	return ok
}
