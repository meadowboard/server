// Package spec gives the server runtime access to the public contract in
// specs/: the mutation catalogue and the JSON Schemas that mutation args
// are validated against.
package spec

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
	"go.yaml.in/yaml/v4"

	"github.com/meadowboard/server"
)

const docURL = "https://meadowboard.com/specs/openapi/v1.json"

// Mutation describes one named mutation, as declared by its
// <Name>Mutation schema and x-meadowboard-mutation.
type Mutation struct {
	Name        string
	Versions    []int
	Scopes      []string
	Events      []string
	Risk        string // low or high
	Commutative bool
	Proposable  bool     // agents below the needed autonomy get a proposal instead
	Actors      []string // the actor kinds that may submit it: human, agent, app
	// Reasons maps the mutation's own rejection reasons to the HTTP status
	// they are answered with.
	Reasons map[string]int
	// Config is set for mutations that change workspace configuration
	// rather than items (specs/mutations/README.md, Configuration).
	Config  *Config
	args    *jsonschema.Schema
	argsRef string // #/components/schemas/<Name>Args
}

// Config says which configuration a mutation changes and how.
type Config struct {
	Kind       string `json:"kind"`       // the configured entity: project, status, label, …
	Op         string `json:"op"`         // create, update, delete or member
	Reversible bool   `json:"reversible"` // whether an inverse restores everything it changed
}

// AllowsActor reports whether an actor of the given kind may submit it.
func (m *Mutation) AllowsActor(kind string) bool { return slices.Contains(m.Actors, kind) }

// SupportsVersion reports whether the server accepts version v.
func (m *Mutation) SupportsVersion(v int) bool { return slices.Contains(m.Versions, v) }

// ArgsError says which field of a mutation's args failed validation.
type ArgsError struct {
	Field string // a JSON pointer into args, such as /status_id; empty for args itself
}

func (e *ArgsError) Error() string {
	return "spec: invalid mutation args at " + e.Field
}

// ValidateArgs checks args (JSON) against the mutation's args schema. On
// failure it returns an *ArgsError naming the first failing field.
func (m *Mutation) ValidateArgs(args []byte) error {
	return validate(m.args, args)
}

func validate(s *jsonschema.Schema, doc []byte) error {
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return &ArgsError{}
	}
	err = s.Validate(inst)
	var verr *jsonschema.ValidationError
	if errors.As(err, &verr) {
		return &ArgsError{Field: firstField(verr)}
	}
	return err
}

// firstField finds the location of the first leaf error. Unknown
// properties are reported at the property, not at its parent object.
func firstField(e *jsonschema.ValidationError) string {
	for len(e.Causes) > 0 {
		e = e.Causes[0]
	}
	loc := e.InstanceLocation
	switch k := e.ErrorKind.(type) {
	case *kind.AdditionalProperties:
		loc = append(slices.Clone(loc), slices.Min(k.Properties))
	case *kind.Required:
		loc = append(slices.Clone(loc), slices.Min(k.Missing))
	}
	if len(loc) == 0 {
		return ""
	}
	return "/" + strings.Join(loc, "/")
}

// Catalog is the set of mutations the server accepts, with the other
// schemas the server validates against.
type Catalog struct {
	byName   map[string]*Mutation
	evidence *jsonschema.Schema
	manifest *jsonschema.Schema
	export   *jsonschema.Schema
	playbook *jsonschema.Schema
	payloads map[string]*jsonschema.Schema
}

// ValidatePlaybook checks a playbook (JSON) against the Playbook schema.
func (c *Catalog) ValidatePlaybook(doc []byte) error {
	return validate(c.playbook, doc)
}

// ValidateAppManifest checks an app manifest (JSON) against the
// AppManifest schema. On failure it returns an *ArgsError whose Field is a
// pointer into the manifest.
func (c *Catalog) ValidateAppManifest(manifest []byte) error {
	return validate(c.manifest, manifest)
}

// ValidateExportDocument checks an export document (JSON) against the
// ExportDocument schema. On failure it returns an *ArgsError whose Field
// is a pointer into the document.
func (c *Catalog) ValidateExportDocument(doc []byte) error {
	return validate(c.export, doc)
}

// ValidateEvidence checks a mutation's evidence (JSON) against the
// Evidence schema. On failure it returns an *ArgsError whose Field is a
// pointer into the evidence.
func (c *Catalog) ValidateEvidence(evidence []byte) error {
	return validate(c.evidence, evidence)
}

// ValidateEventPayload checks an event payload (JSON) against the payload
// schema of its type, from x-meadowboard-event-payloads.
func (c *Catalog) ValidateEventPayload(eventType string, payload []byte) error {
	s, ok := c.payloads[eventType]
	if !ok {
		return fmt.Errorf("spec: no payload schema for event type %q", eventType)
	}
	return validate(s, payload)
}

// Lookup returns a mutation by name.
func (c *Catalog) Lookup(name string) (*Mutation, bool) {
	m, ok := c.byName[name]
	return m, ok
}

// Names returns every mutation name, sorted.
func (c *Catalog) Names() []string {
	names := make([]string, 0, len(c.byName))
	for n := range c.byName {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

var loadOnce = sync.OnceValues(load)

// Mutations returns the mutation catalogue of the embedded spec.
func Mutations() (*Catalog, error) { return loadOnce() }

type mutationExt struct {
	Scopes      []string        `json:"scopes"`
	Events      []string        `json:"events"`
	Risk        string          `json:"risk"`
	Commutative bool            `json:"commutative"`
	Proposable  *bool           `json:"proposable"`
	Actors      []string        `json:"actors"`
	Reasons     map[string]int  `json:"reasons"`
	Config      json.RawMessage `json:"config"` // null for item-level mutations; missing is an error
}

type mutationSchema struct {
	AllOf []struct {
		Properties struct {
			Name    struct{ Enum []string } `json:"name"`
			Version struct{ Enum []int }    `json:"version"`
			Args    struct {
				Ref string `json:"$ref"`
			} `json:"args"`
		} `json:"properties"`
	} `json:"allOf"`
	Ext *mutationExt `json:"x-meadowboard-mutation"`
}

func load() (*Catalog, error) {
	var tree any
	if err := yaml.Unmarshal(server.OpenAPI, &tree); err != nil {
		return nil, fmt.Errorf("spec: parse specs/openapi/v1.yaml: %w", err)
	}
	raw, err := json.Marshal(tree)
	if err != nil {
		return nil, fmt.Errorf("spec: specs/openapi/v1.yaml as JSON: %w", err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("spec: read components: %w", err)
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	if err := c.AddResource(docURL, inst); err != nil {
		return nil, fmt.Errorf("spec: add openapi document: %w", err)
	}
	cat := &Catalog{byName: map[string]*Mutation{}, payloads: map[string]*jsonschema.Schema{}}
	if cat.evidence, err = c.Compile(docURL + "#/components/schemas/Evidence"); err != nil {
		return nil, fmt.Errorf("spec: compile Evidence: %w", err)
	}
	if cat.manifest, err = c.Compile(docURL + "#/components/schemas/AppManifest"); err != nil {
		return nil, fmt.Errorf("spec: compile AppManifest: %w", err)
	}
	if cat.export, err = c.Compile(docURL + "#/components/schemas/ExportDocument"); err != nil {
		return nil, fmt.Errorf("spec: compile ExportDocument: %w", err)
	}
	if cat.playbook, err = c.Compile(docURL + "#/components/schemas/Playbook"); err != nil {
		return nil, fmt.Errorf("spec: compile Playbook: %w", err)
	}
	var event struct {
		Payloads map[string]string `json:"x-meadowboard-event-payloads"`
	}
	if err := json.Unmarshal(doc.Components.Schemas["Event"], &event); err != nil {
		return nil, fmt.Errorf("spec: Event: %w", err)
	}
	for typ, ref := range event.Payloads {
		if cat.payloads[typ], err = c.Compile(docURL + ref); err != nil {
			return nil, fmt.Errorf("spec: compile %s: %w", ref, err)
		}
	}
	for key, s := range doc.Components.Schemas {
		if !strings.HasSuffix(key, "Mutation") {
			continue
		}
		var ms mutationSchema
		if err := json.Unmarshal(s, &ms); err != nil {
			return nil, fmt.Errorf("spec: %s: %w", key, err)
		}
		if ms.Ext == nil {
			continue
		}
		if ms.Ext.Proposable == nil || len(ms.Ext.Actors) == 0 {
			return nil, fmt.Errorf("spec: %s: x-meadowboard-mutation needs proposable and actors", key)
		}
		if len(ms.Ext.Config) == 0 {
			return nil, fmt.Errorf("spec: %s: x-meadowboard-mutation needs config", key)
		}
		m := &Mutation{Scopes: ms.Ext.Scopes, Events: ms.Ext.Events, Risk: ms.Ext.Risk, Commutative: ms.Ext.Commutative,
			Proposable: *ms.Ext.Proposable, Actors: ms.Ext.Actors, Reasons: ms.Ext.Reasons}
		if err := json.Unmarshal(ms.Ext.Config, &m.Config); err != nil {
			return nil, fmt.Errorf("spec: %s: config: %w", key, err)
		}
		if c := m.Config; c != nil && (c.Kind == "" || !slices.Contains([]string{"create", "update", "delete", "member"}, c.Op)) {
			return nil, fmt.Errorf("spec: %s: config needs a kind and an op of create, update, delete or member", key)
		}
		var argsRef string
		for _, part := range ms.AllOf {
			if n := part.Properties.Name.Enum; len(n) == 1 {
				m.Name = n[0]
			}
			if v := part.Properties.Version.Enum; len(v) > 0 {
				m.Versions = v
			}
			if r := part.Properties.Args.Ref; r != "" {
				argsRef = r
			}
		}
		if m.Name == "" || len(m.Versions) == 0 || argsRef == "" || (m.Risk != "low" && m.Risk != "high") {
			return nil, fmt.Errorf("spec: %s: incomplete mutation declaration", key)
		}
		m.argsRef = argsRef
		if m.args, err = c.Compile(docURL + argsRef); err != nil {
			return nil, fmt.Errorf("spec: compile %s: %w", argsRef, err)
		}
		cat.byName[m.Name] = m
	}
	var names struct {
		Enum []string `json:"enum"`
	}
	if err := json.Unmarshal(doc.Components.Schemas["MutationName"], &names); err != nil {
		return nil, fmt.Errorf("spec: MutationName: %w", err)
	}
	slices.Sort(names.Enum)
	if !slices.Equal(names.Enum, cat.Names()) {
		return nil, fmt.Errorf("spec: MutationName lists %v but these mutations are declared: %v", names.Enum, cat.Names())
	}
	return cat, nil
}

// ArgNames returns the top-level property names of the mutation's args,
// sorted.
func (m *Mutation) ArgNames() []string {
	names := make([]string, 0, len(m.args.Properties))
	for k := range m.args.Properties {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}
