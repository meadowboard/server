package locales

import (
	"testing"
	"testing/fstest"
)

func TestCatalog_Message(t *testing.T) {
	c, err := load(fstest.MapFS{
		"en.json": {Data: []byte(`{"greeting": "Hello", "only_en": "English only"}`)},
		"cs.json": {Data: []byte(`{"greeting": "Ahoj"}`)},
	})
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	tests := []struct {
		accept, key, want string
	}{
		{"", "greeting", "Hello"},
		{"cs", "greeting", "Ahoj"},
		{"cs-CZ,cs;q=0.9,en;q=0.8", "greeting", "Ahoj"},
		{"de", "greeting", "Hello"},
		{"cs", "only_en", "English only"},
		{"cs", "missing.key", "missing.key"},
		{"!!!garbage", "greeting", "Hello"},
	}
	for _, tt := range tests {
		if got := c.Message(tt.accept, tt.key); got != tt.want {
			t.Errorf("Message(%q, %q) = %q, want %q", tt.accept, tt.key, got, tt.want)
		}
	}
}

func TestLoad_RequiresEnglish(t *testing.T) {
	if _, err := load(fstest.MapFS{"cs.json": {Data: []byte(`{}`)}}); err == nil {
		t.Fatal("load without en.json succeeded")
	}
}

func TestLoad_EmbeddedCatalogues(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !c.Has("problem.internal") {
		t.Fatal("en catalogue is missing problem.internal")
	}
}

func TestLoad_RejectsDuplicateKeys(t *testing.T) {
	_, err := load(fstest.MapFS{"en.json": {Data: []byte(`{"greeting": "Hello", "other": "x", "greeting": "Hi"}`)}})
	if err == nil {
		t.Fatal("load with a duplicate key succeeded")
	}
}
