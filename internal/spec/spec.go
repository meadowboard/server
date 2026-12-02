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
	args        *jsonschema.Schema
}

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
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(args))
	if err != nil {
		return &ArgsError{}
	}
	err = m.args.Validate(inst)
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

// Catalog is the set of mutations the server accepts.
type Catalog struct {
	byName map[string]*Mutation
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
	Scopes      []string `json:"scopes"`
	Events      []string `json:"events"`
	Risk        string   `json:"risk"`
	Commutative bool     `json:"commutative"`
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
	cat := &Catalog{byName: map[string]*Mutation{}}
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
		m := &Mutation{Scopes: ms.Ext.Scopes, Events: ms.Ext.Events, Risk: ms.Ext.Risk, Commutative: ms.Ext.Commutative}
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
