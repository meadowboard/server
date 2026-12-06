package appmanifest

import (
	"context"
	"testing"
)

type docs map[string]string

func (d docs) Fetch(_ context.Context, u string) ([]byte, error) {
	if body, ok := d[u]; ok {
		return []byte(body), nil
	}
	return nil, ErrUnreachable
}

func TestFetchCatalogues(t *testing.T) {
	m := Manifest{BaseURL: "https://files.example.com/app/", Locales: []string{"en", "de", "cs", "fr"}}
	got := FetchCatalogues(context.Background(), docs{
		"https://files.example.com/app/locales/en.json": `{"app.name":"Files","fields.path":"Storage path"}`,
		"https://files.example.com/app/locales/de.json": `{"app.name":"Dateien"}`,
		"https://files.example.com/app/locales/cs.json": `{"app.name":3}`,
	}, m)
	if len(got) != 2 || got["en"]["fields.path"] != "Storage path" || got["de"]["app.name"] != "Dateien" {
		t.Fatalf("catalogues = %v", got)
	}
}

func TestCataloguesMessage(t *testing.T) {
	c := Catalogues{
		"en": {"app.name": "Files", "fields.path": "Storage path"},
		"de": {"app.name": "Dateien"},
	}
	locales := []string{"en", "de"}
	tests := []struct {
		accept, key, want string
		ok                bool
	}{
		{"de-AT,de;q=0.9", "app.name", "Dateien", true},
		{"de", "fields.path", "Storage path", true},
		{"cs", "app.name", "Files", true},
		{"", "app.name", "Files", true},
		{"de", "missing", "", false},
		{"de", "", "", false},
	}
	for _, tt := range tests {
		got, ok := c.Message(locales, tt.accept, tt.key)
		if got != tt.want || ok != tt.ok {
			t.Errorf("Message(%q, %q) = %q, %v; want %q, %v", tt.accept, tt.key, got, ok, tt.want, tt.ok)
		}
	}
}
