package playbook

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/meadowboard/server/internal/spec"
)

func validator(t *testing.T) func([]byte) error {
	t.Helper()
	cat, err := spec.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	return cat.ValidatePlaybook
}

// Every embedded playbook matches the schema, and its steps name
// configuration mutations the server knows.
func TestLoad_Embedded(t *testing.T) {
	all, err := Load(validator(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 {
		t.Fatal("no playbooks")
	}
	cat, _ := spec.Mutations()
	for _, p := range all {
		for i, st := range p.Steps {
			m, ok := cat.Lookup(st.Mutation)
			if !ok || m.Config == nil || !m.SupportsVersion(st.Version) {
				t.Errorf("%s step %d: %s v%d is not a configuration mutation", p.ID, i, st.Mutation, st.Version)
			}
		}
	}
}

const testPlaybook = `{
  "playbook_version": 1, "id": "core.test", "version": "1.0.0",
  "name_key": "playbook.test.name", "description_key": "playbook.test.description",
  "questions": [
    {"id": "name", "type": "text", "label_key": "playbook.test.q", "required": true, "pattern": "^[A-Z][a-z]+$"},
    {"id": "tier", "type": "choice", "label_key": "playbook.test.q", "required": false,
     "options": [{"id": "small", "label_key": "playbook.test.o"}, {"id": "large", "label_key": "playbook.test.o"}]},
    {"id": "review", "type": "boolean", "label_key": "playbook.test.q", "required": true, "default": true},
    {"id": "channels", "type": "text_list", "label_key": "playbook.test.q", "required": false}
  ],
  "recommended_apps": [],
  "steps": [
    {"mutation": "createProject", "version": 1, "args": {"project_id": {"$new": "p"}, "key": "TST", "name": {"$answer": "name"}}},
    {"when": {"answer": "review", "equals": true}, "mutation": "createStatus", "version": 1,
     "args": {"status_id": {"$new": "s"}, "project_id": {"$new": "p"}, "name": {"$t": "playbook.test.review"}, "category": "in_progress"}},
    {"when": {"answer": "tier", "not_equals": "large"}, "mutation": "createLabel", "version": 1,
     "args": {"label_id": {"$new": "l"}, "project_id": {"$new": "p"}, "name": "Small", "color": "gray"}},
    {"for_each": "channels", "mutation": "createLabel", "version": 1,
     "args": {"label_id": {"$new": "c"}, "project_id": {"$new": "p"}, "name": {"$answer": "item"}, "color": "blue"}}
  ]
}`

func loadTest(t *testing.T, doc string) ([]Playbook, error) {
	t.Helper()
	return load(fstest.MapFS{"playbooks/test.json": {Data: []byte(doc)}}, validator(t))
}

func TestRender(t *testing.T) {
	all, err := loadTest(t, testPlaybook)
	if err != nil {
		t.Fatal(err)
	}
	p := all[0]
	tr := func(key string) string { return "<" + key + ">" }
	render := func(answers string) (string, error) {
		var a map[string]json.RawMessage
		if err := json.Unmarshal([]byte(answers), &a); err != nil {
			t.Fatal(err)
		}
		steps, err := p.Render(a, tr)
		if err != nil {
			return "", err
		}
		var out []string
		for _, s := range steps {
			out = append(out, s.Name+" "+string(s.Args))
		}
		return strings.Join(out, "\n"), nil
	}
	got, err := render(`{"name": "Desk", "channels": ["Email", " Chat "]}`)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		`createProject {"key":"TST","name":"Desk","project_id":{"$new":"p"}}`,
		`createStatus {"category":"in_progress","name":"<playbook.test.review>","project_id":{"$new":"p"},"status_id":{"$new":"s"}}`,
		`createLabel {"color":"gray","label_id":{"$new":"l"},"name":"Small","project_id":{"$new":"p"}}`,
		`createLabel {"color":"blue","label_id":{"$new":"c:0"},"name":"Email","project_id":{"$new":"p"}}`,
		`createLabel {"color":"blue","label_id":{"$new":"c:1"},"name":"Chat","project_id":{"$new":"p"}}`,
	}, "\n")
	if got != want {
		t.Fatalf("rendered:\n%s\nwant:\n%s", got, want)
	}
	got, err = render(`{"name": "Desk", "review": false, "tier": "large", "channels": []}`)
	if err != nil || got != `createProject {"key":"TST","name":"Desk","project_id":{"$new":"p"}}` {
		t.Fatalf("without the optional steps: %v\n%s", err, got)
	}

	for _, tc := range []struct{ answers, pointer string }{
		{`{}`, "/answers/name"},
		{`{"name": "desk"}`, "/answers/name"},
		{`{"name": "Desk", "tier": "medium"}`, "/answers/tier"},
		{`{"name": "Desk", "review": "yes"}`, "/answers/review"},
		{`{"name": "Desk", "channels": ["a", "A"]}`, "/answers/channels"},
		{`{"name": "Desk", "color": "red"}`, "/answers/color"},
	} {
		_, err := render(tc.answers)
		var ae *AnswersError
		if !errors.As(err, &ae) || ae.Pointer != tc.pointer {
			t.Errorf("%s: %v, want invalid at %s", tc.answers, err, tc.pointer)
		}
	}
}

func TestLoad_Rejects(t *testing.T) {
	for name, edit := range map[string][2]string{
		"an unknown answer":            {`{"$answer": "name"}`, `{"$answer": "nobody"}`},
		"item outside for_each":        {`{"$answer": "name"}`, `{"$answer": "item"}`},
		"for_each over a non-list":     {`"for_each": "channels"`, `"for_each": "tier"`},
		"a default that doesn't fit":   {`"default": true`, `"default": "yes"`},
		"a step without a mutation":    {`"mutation": "createProject", `, ``},
		"when about an unknown answer": {`"answer": "review"`, `"answer": "other"`},
	} {
		if !strings.Contains(testPlaybook, edit[0]) {
			t.Fatalf("%s: %q not in the test playbook", name, edit[0])
		}
		if _, err := loadTest(t, strings.Replace(testPlaybook, edit[0], edit[1], 1)); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}
