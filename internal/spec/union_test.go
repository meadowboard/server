package spec

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/meadowboard/server"
)

// The Mutation union, its discriminator mapping and the MutationName enum
// must list the same mutations as the schemas that declare
// x-meadowboard-mutation. Generated clients build their catalogue from the
// union, so a mutation left out of it is missing from every SDK.
func TestMutationUnion_ListsEveryMutation(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]map[string]any `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(server.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	schemas := doc.Components.Schemas
	const prefix = "#/components/schemas/"

	var declared []string
	for key, s := range schemas {
		if strings.HasSuffix(key, "Mutation") && s["x-meadowboard-mutation"] != nil {
			declared = append(declared, key)
		}
	}
	slices.Sort(declared)

	union := schemas["Mutation"]
	var inUnion []string
	for _, v := range union["oneOf"].([]any) {
		inUnion = append(inUnion, strings.TrimPrefix(v.(map[string]any)["$ref"].(string), prefix))
	}
	slices.Sort(inUnion)
	if !slices.Equal(inUnion, declared) {
		t.Errorf("Mutation.oneOf differs from the declared mutations:\nmissing: %v\nextra: %v", diff(declared, inUnion), diff(inUnion, declared))
	}

	var mapped, mappedNames []string
	for name, ref := range union["discriminator"].(map[string]any)["mapping"].(map[string]any) {
		mapped = append(mapped, strings.TrimPrefix(ref.(string), prefix))
		mappedNames = append(mappedNames, name)
	}
	slices.Sort(mapped)
	if !slices.Equal(mapped, declared) {
		t.Errorf("Mutation discriminator mapping differs from the declared mutations:\nmissing: %v\nextra: %v", diff(declared, mapped), diff(mapped, declared))
	}

	var enum []string
	for _, v := range schemas["MutationName"]["enum"].([]any) {
		enum = append(enum, v.(string))
	}
	slices.Sort(enum)
	slices.Sort(mappedNames)
	if !slices.Equal(enum, mappedNames) {
		t.Errorf("MutationName enum differs from the discriminator mapping:\nmissing: %v\nextra: %v", diff(mappedNames, enum), diff(enum, mappedNames))
	}
}

// diff returns the entries of a that b lacks.
func diff(a, b []string) []string {
	var out []string
	for _, s := range a {
		if !slices.Contains(b, s) {
			out = append(out, s)
		}
	}
	return out
}
