package domain

import (
	"encoding/json"
	"net/url"
	"slices"
	"time"
	"unicode/utf8"
)

// CustomField is a field an app declares in its manifest.
type CustomField struct {
	Key     string   `json:"key"`
	Type    string   `json:"type"` // string, number, boolean, date, url or enum
	Options []string `json:"-"`    // enum option values
}

// ManifestCustomFields returns the custom fields a manifest declares.
// The manifest was validated when the app was installed.
func ManifestCustomFields(manifest json.RawMessage) ([]CustomField, error) {
	var m struct {
		CustomFields []struct {
			Key     string `json:"key"`
			Type    string `json:"type"`
			Options []struct {
				Value string `json:"value"`
			} `json:"options"`
		} `json:"custom_fields"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return nil, err
	}
	fields := make([]CustomField, 0, len(m.CustomFields))
	for _, f := range m.CustomFields {
		cf := CustomField{Key: f.Key, Type: f.Type}
		for _, o := range f.Options {
			cf.Options = append(cf.Options, o.Value)
		}
		fields = append(fields, cf)
	}
	return fields, nil
}

// ValidCustomFieldValue reports whether a non-null JSON value matches the
// field's type (specs/mutations/setCustomFieldValue.md).
func (f CustomField) ValidCustomFieldValue(raw json.RawMessage) bool {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	switch f.Type {
	case "number":
		_, ok := v.(float64) // JSON has no NaN or infinities
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	}
	s, ok := v.(string)
	if !ok {
		return false
	}
	switch f.Type {
	case "string":
		return utf8.RuneCountInString(s) <= 2000
	case "date":
		d, err := time.Parse(time.DateOnly, s)
		return err == nil && d.Format(time.DateOnly) == s
	case "url":
		u, err := url.Parse(s)
		return err == nil && len(s) <= 2048 && u.Scheme == "https" && u.Host != "" && u.User == nil
	case "enum":
		return slices.Contains(f.Options, s)
	}
	return false
}
