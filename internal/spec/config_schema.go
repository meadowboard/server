package spec

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v4"

	"github.com/meadowboard/server"
)

// kindOrder lists configured kinds in the order they can be built: a
// project before what belongs to it, statuses and labels before views that
// use them. Kinds not listed follow in alphabetical order.
var kindOrder = []string{"project", "team", "status", "label", "cycle", "release", "field", "view", "automation", "item_template", "intake", "initiative", "settings"}

// entitySchemas names the schema of kinds whose schema is not named after
// the kind.
var entitySchemas = map[string]string{"settings": "WorkspaceSettings", "item_template": "ItemTemplate"}

// ConfigSchema returns the configuration schema document
// (specs/config.md, Schema) as JSON.
func ConfigSchema() ([]byte, error) { return configSchemaOnce() }

var configSchemaOnce = sync.OnceValues(buildConfigSchema)

type configSchemaDoc struct {
	SpecsVersion string             `json:"specs_version"`
	Kinds        []configSchemaKind `json:"kinds"`
}

type configSchemaKind struct {
	Kind         string                 `json:"kind"`
	EntitySchema any                    `json:"entity_schema"`
	Mutations    []configSchemaMutation `json:"mutations"`
}

type configSchemaMutation struct {
	Name       string   `json:"name"`
	Version    int      `json:"version"`
	Op         string   `json:"op"`
	Reversible bool     `json:"reversible"`
	Risk       string   `json:"risk"`
	Scopes     []string `json:"scopes"`
	Reasons    []string `json:"reasons"`
	ArgsSchema any      `json:"args_schema"`
}

func buildConfigSchema() ([]byte, error) {
	cat, err := Mutations()
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(server.OpenAPI, &doc); err != nil {
		return nil, fmt.Errorf("spec: parse openapi: %w", err)
	}
	r := resolver{doc: doc}
	byKind := map[string][]configSchemaMutation{}
	for _, name := range cat.Names() {
		m, _ := cat.Lookup(name)
		if m.Config == nil {
			continue
		}
		args, err := r.resolve(map[string]any{"$ref": m.argsRef}, nil)
		if err != nil {
			return nil, fmt.Errorf("spec: %s args: %w", name, err)
		}
		reasons := slices.Sorted(maps.Keys(m.Reasons))
		if reasons == nil {
			reasons = []string{}
		}
		byKind[m.Config.Kind] = append(byKind[m.Config.Kind], configSchemaMutation{Name: name, Version: slices.Max(m.Versions),
			Op: m.Config.Op, Reversible: m.Config.Reversible, Risk: m.Risk, Scopes: m.Scopes, Reasons: reasons, ArgsSchema: args})
	}
	kinds := slices.Clone(kindOrder)
	for _, k := range slices.Sorted(maps.Keys(byKind)) {
		if !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	out := configSchemaDoc{SpecsVersion: strings.TrimSpace(server.SpecsVersion)}
	for _, k := range kinds {
		muts, ok := byKind[k]
		if !ok {
			continue
		}
		schema, ok := entitySchemas[k]
		if !ok {
			schema = strings.ToUpper(k[:1]) + k[1:]
		}
		entity, err := r.resolve(map[string]any{"$ref": "#/components/schemas/" + schema}, nil)
		if err != nil {
			return nil, fmt.Errorf("spec: %s entity: %w", k, err)
		}
		opRank := map[string]int{"create": 0, "update": 1, "member": 2, "delete": 3}
		slices.SortStableFunc(muts, func(a, b configSchemaMutation) int { return opRank[a.Op] - opRank[b.Op] })
		out.Kinds = append(out.Kinds, configSchemaKind{Kind: k, EntitySchema: entity, Mutations: muts})
	}
	return json.Marshal(out)
}

// resolver inlines the $ref pointers of an OpenAPI document.
type resolver struct {
	doc map[string]any
}

func (r resolver) lookup(ref string) (any, error) {
	parts := strings.Split(strings.TrimPrefix(ref, "#/"), "/")
	if !strings.HasPrefix(ref, "#/") || len(parts) != 3 || parts[0] != "components" {
		return nil, fmt.Errorf("unsupported reference %q", ref)
	}
	comps, _ := r.doc["components"].(map[string]any)
	group, _ := comps[parts[1]].(map[string]any)
	v, ok := group[parts[2]]
	if !ok {
		return nil, fmt.Errorf("unknown reference %q", ref)
	}
	return v, nil
}

// resolve returns v with every $ref replaced by a copy of its target and
// extensions left out. A recursive reference becomes an unconstrained
// schema.
func (r resolver) resolve(v any, seen []string) (any, error) {
	switch v := v.(type) {
	case map[string]any:
		if ref, ok := v["$ref"].(string); ok {
			if slices.Contains(seen, ref) {
				return map[string]any{}, nil
			}
			target, err := r.lookup(ref)
			if err != nil {
				return nil, err
			}
			resolved, err := r.resolve(target, append(seen, ref))
			if err != nil {
				return nil, err
			}
			if m, ok := resolved.(map[string]any); ok && len(v) > 1 {
				out := maps.Clone(m)
				for k, x := range v {
					if k != "$ref" {
						out[k] = x
					}
				}
				return out, nil
			}
			return resolved, nil
		}
		out := make(map[string]any, len(v))
		for k, x := range v {
			if strings.HasPrefix(k, "x-") {
				continue
			}
			res, err := r.resolve(x, seen)
			if err != nil {
				return nil, err
			}
			out[k] = res
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			res, err := r.resolve(x, seen)
			if err != nil {
				return nil, err
			}
			out[i] = res
		}
		return out, nil
	default:
		return v, nil
	}
}
