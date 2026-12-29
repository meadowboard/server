package mcp

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// promptRows returns the prompt names in the table rows of a Markdown
// section that start with a backquoted prompt name.
func promptRows(t *testing.T, path string, doc []byte, err error, heading string) []string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	section := string(doc)
	start := strings.Index(section, "\n"+heading+"\n")
	if start < 0 {
		t.Fatalf("%s has no %q section", path, heading)
	}
	section = section[start+1:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	listed := []string{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\|").FindAllStringSubmatch(section, -1) {
		listed = append(listed, m[1])
	}
	return listed
}

// The prompts in specs/mcp.md and in the guide for connecting an assistant
// are exactly those the server offers, in the same order, so neither drifts.
func TestPrompts_Documented(t *testing.T) {
	want := []string{}
	for _, p := range prompts {
		want = append(want, p["name"].(string))
	}
	spec, err := os.ReadFile("../../specs/mcp.md")
	if got := promptRows(t, "specs/mcp.md", spec, err, "## Prompts"); !slices.Equal(got, want) {
		t.Errorf("specs/mcp.md lists %v, the server offers %v", got, want)
	}
	guide, err := os.ReadFile("../../docs/connecting-ai-assistants.md")
	if got := promptRows(t, "docs/connecting-ai-assistants.md", guide, err, "## Ready-made prompts"); !slices.Equal(got, want) {
		t.Errorf("docs/connecting-ai-assistants.md lists %v, the server offers %v", got, want)
	}
}
