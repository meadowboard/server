// Package playbook loads the setup playbooks embedded in the server and
// renders them into change set steps (specs/playbooks.md). Rendering
// writes nothing: the caller submits the steps with createChangeSet.
package playbook

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/meadowboard/server/internal/domain"
)

//go:embed playbooks/*.json
var embedded embed.FS

// Playbook is a parsed playbook (the Playbook schema).
type Playbook struct {
	PlaybookVersion int        `json:"playbook_version"`
	ID              string     `json:"id"`
	Version         string     `json:"version"`
	NameKey         string     `json:"name_key"`
	DescriptionKey  string     `json:"description_key"`
	Questions       []Question `json:"questions"`
	RecommendedApps []string   `json:"recommended_apps"`
	Steps           []Step     `json:"steps"`
}

// Question is something a playbook asks before it is rendered.
type Question struct {
	ID       string          `json:"id"`
	Type     string          `json:"type"` // text, text_list, boolean or choice
	LabelKey string          `json:"label_key"`
	HelpKey  string          `json:"help_key,omitempty"`
	Required bool            `json:"required"`
	Pattern  string          `json:"pattern,omitempty"` // for text answers
	Default  json.RawMessage `json:"default,omitempty"`
	Options  []Option        `json:"options,omitempty"`
}

// Option is a choice of a choice question.
type Option struct {
	ID       string `json:"id"`
	LabelKey string `json:"label_key"`
}

// Step is a configuration mutation a playbook makes, perhaps only for
// some answers, or once for every entry of a list answer.
type Step struct {
	Mutation string          `json:"mutation"`
	Version  int             `json:"version"`
	Args     json.RawMessage `json:"args"`
	When     *When           `json:"when,omitempty"`
	ForEach  string          `json:"for_each,omitempty"`
}

// When makes a step depend on one answer.
type When struct {
	Answer    string          `json:"answer"`
	Equals    json.RawMessage `json:"equals,omitempty"`
	NotEquals json.RawMessage `json:"not_equals,omitempty"`
}

// Load reads the embedded playbooks, ordered by id. validate checks each
// one against the Playbook schema.
func Load(validate func([]byte) error) ([]Playbook, error) {
	return load(embedded, validate)
}

func load(fsys fs.FS, validate func([]byte) error) ([]Playbook, error) {
	files, err := fs.Glob(fsys, "playbooks/*.json")
	if err != nil {
		return nil, err
	}
	var out []Playbook
	for _, name := range files {
		raw, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		if err := validate(raw); err != nil {
			return nil, fmt.Errorf("playbook: %s: %w", path.Base(name), err)
		}
		var p Playbook
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, fmt.Errorf("playbook: %s: %w", path.Base(name), err)
		}
		if err := p.check(); err != nil {
			return nil, fmt.Errorf("playbook: %s: %w", path.Base(name), err)
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Playbook) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// check verifies what the schema can't: that steps refer to questions of
// the right type.
func (p Playbook) check() error {
	question := func(id string) (Question, bool) {
		i := slices.IndexFunc(p.Questions, func(q Question) bool { return q.ID == id })
		if i < 0 {
			return Question{}, false
		}
		return p.Questions[i], true
	}
	for i, q := range p.Questions {
		if slices.ContainsFunc(p.Questions[:i], func(o Question) bool { return o.ID == q.ID }) {
			return fmt.Errorf("question %s twice", q.ID)
		}
		if q.Pattern != "" {
			if _, err := regexp.Compile(q.Pattern); err != nil {
				return fmt.Errorf("question %s: pattern: %w", q.ID, err)
			}
		}
		if q.Default != nil {
			if _, err := q.answer(q.Default); err != nil {
				return fmt.Errorf("question %s: default: %w", q.ID, err)
			}
		}
	}
	for i, st := range p.Steps {
		if st.When != nil {
			if _, ok := question(st.When.Answer); !ok {
				return fmt.Errorf("step %d: no question %s", i, st.When.Answer)
			}
		}
		if st.ForEach != "" {
			if q, ok := question(st.ForEach); !ok || q.Type != "text_list" {
				return fmt.Errorf("step %d: for_each needs a text_list question", i)
			}
		}
		var args any
		if err := json.Unmarshal(st.Args, &args); err != nil {
			return fmt.Errorf("step %d: %w", i, err)
		}
		var bad error
		walk(args, func(op, ref string) {
			if op != "$answer" || bad != nil {
				return
			}
			if ref == "item" {
				if st.ForEach == "" {
					bad = fmt.Errorf("step %d: $answer item outside for_each", i)
				}
				return
			}
			if _, ok := question(ref); !ok {
				bad = fmt.Errorf("step %d: no question %s", i, ref)
			}
		})
		if bad != nil {
			return bad
		}
	}
	return nil
}

// walk calls f for every {"$answer"|"$t"|"$new": ref} in v.
func walk(v any, f func(op, ref string)) {
	switch v := v.(type) {
	case map[string]any:
		if op, ref, ok := expression(v); ok {
			f(op, ref)
			return
		}
		for _, c := range v {
			walk(c, f)
		}
	case []any:
		for _, c := range v {
			walk(c, f)
		}
	}
}

// expression recognises {"$answer": id}, {"$t": key} and {"$new": alias}.
func expression(v map[string]any) (op, ref string, ok bool) {
	if len(v) != 1 {
		return "", "", false
	}
	for k, x := range v {
		s, isString := x.(string)
		if isString && (k == "$answer" || k == "$t" || k == "$new") {
			return k, s, true
		}
	}
	return "", "", false
}

// AnswersError is an answer that doesn't fit its question. Pointer is its
// JSON pointer in the request, such as /answers/team_size.
type AnswersError struct{ Pointer string }

func (e *AnswersError) Error() string { return "playbook: invalid answer at " + e.Pointer }

// answer checks one answer and returns it as a Go value.
func (q Question) answer(raw json.RawMessage) (any, error) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	invalid := fmt.Errorf("does not fit a %s question", q.Type)
	switch q.Type {
	case "boolean":
		if _, ok := v.(bool); !ok {
			return nil, invalid
		}
	case "text":
		s, ok := v.(string)
		if !ok {
			return nil, invalid
		}
		s = domain.NormalizeText(s)
		if !domain.TextLengthBetween(s, 1, 100) {
			return nil, invalid
		}
		if q.Pattern != "" {
			re, err := regexp.Compile(q.Pattern)
			if err != nil || !re.MatchString(s) {
				return nil, invalid
			}
		}
		v = s
	case "choice":
		s, ok := v.(string)
		if !ok || !slices.ContainsFunc(q.Options, func(o Option) bool { return o.ID == s }) {
			return nil, invalid
		}
	case "text_list":
		list, ok := v.([]any)
		if !ok || len(list) > 20 {
			return nil, invalid
		}
		out := make([]any, 0, len(list))
		var seen []string
		for _, e := range list {
			s, ok := e.(string)
			s = domain.NormalizeText(s)
			if !ok || !domain.TextLengthBetween(s, 1, 50) || slices.Contains(seen, strings.ToLower(s)) {
				return nil, invalid
			}
			seen = append(seen, strings.ToLower(s))
			out = append(out, s)
		}
		v = out
	default:
		return nil, invalid
	}
	return v, nil
}

// RenderedStep is a change set step (the ChangeSetStep schema).
type RenderedStep struct {
	Name    string          `json:"name"`
	Version int             `json:"version"`
	Args    json.RawMessage `json:"args"`
}

// Render turns a playbook and the answers into change set steps. t
// renders a message key in the workspace's default locale. Ids stay
// {"$new": alias} placeholders, which createChangeSet resolves. In a
// for_each step, an alias that no other step uses gets the entry's index,
// as alias:0, alias:1 and so on, so each entry creates its own entity;
// aliases other steps use keep naming the same id.
func (p Playbook) Render(rawAnswers map[string]json.RawMessage, t func(key string) string) ([]RenderedStep, error) {
	answers := map[string]any{}
	for id := range rawAnswers {
		if !slices.ContainsFunc(p.Questions, func(q Question) bool { return q.ID == id }) {
			return nil, &AnswersError{Pointer: "/answers/" + id}
		}
	}
	for _, q := range p.Questions {
		raw, ok := rawAnswers[q.ID]
		if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			raw = q.Default
		}
		if raw == nil {
			if q.Required {
				return nil, &AnswersError{Pointer: "/answers/" + q.ID}
			}
			continue
		}
		v, err := q.answer(raw)
		if err != nil {
			return nil, &AnswersError{Pointer: "/answers/" + q.ID}
		}
		answers[q.ID] = v
	}
	// shared counts the steps that use each alias.
	shared := map[string]int{}
	for _, st := range p.Steps {
		var args any
		_ = json.Unmarshal(st.Args, &args)
		seen := map[string]bool{}
		walk(args, func(op, ref string) {
			if op == "$new" && !seen[ref] {
				seen[ref] = true
				shared[ref]++
			}
		})
	}
	steps := []RenderedStep{}
	for _, st := range p.Steps {
		if st.When != nil && !st.When.holds(answers[st.When.Answer]) {
			continue
		}
		var args any
		if err := json.Unmarshal(st.Args, &args); err != nil {
			return nil, err
		}
		items := []any{nil}
		if st.ForEach != "" {
			items, _ = answers[st.ForEach].([]any)
		}
		version := st.Version
		if version == 0 {
			version = 1
		}
		for i, item := range items {
			alias := func(a string) string { return a }
			if st.ForEach != "" {
				alias = func(a string) string {
					if shared[a] > 1 {
						return a
					}
					return a + ":" + strconv.Itoa(i)
				}
			}
			var buf bytes.Buffer
			enc := json.NewEncoder(&buf)
			enc.SetEscapeHTML(false)
			if err := enc.Encode(substitute(args, answers, item, alias, t)); err != nil {
				return nil, err
			}
			raw := bytes.TrimSpace(buf.Bytes())
			steps = append(steps, RenderedStep{Name: st.Mutation, Version: version, Args: raw})
		}
	}
	return steps, nil
}

func (w When) holds(answer any) bool {
	equal := func(raw json.RawMessage) bool {
		var v any
		_ = json.Unmarshal(raw, &v)
		a, _ := json.Marshal(answer)
		b, _ := json.Marshal(v)
		return bytes.Equal(a, b)
	}
	if w.Equals != nil {
		return equal(w.Equals)
	}
	return !equal(w.NotEquals)
}

// substitute replaces the expressions in v.
func substitute(v any, answers map[string]any, item any, alias func(string) string, t func(string) string) any {
	switch v := v.(type) {
	case map[string]any:
		if op, ref, ok := expression(v); ok {
			switch op {
			case "$answer":
				if ref == "item" {
					return item
				}
				return answers[ref]
			case "$t":
				return t(ref)
			case "$new":
				return map[string]any{"$new": alias(ref)}
			}
		}
		out := make(map[string]any, len(v))
		for k, c := range v {
			out[k] = substitute(c, answers, item, alias, t)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, c := range v {
			out[i] = substitute(c, answers, item, alias, t)
		}
		return out
	}
	return v
}
