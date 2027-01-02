package mcp

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v4"
)

// param is a path or query parameter of an operation.
type param struct {
	Name     string
	In       string // path or query
	Required bool
	Explode  bool // for arrays in the query: repeated (true) or comma-separated
	Schema   map[string]any
}

// readTool is one operation with x-meadowboard-mcp-tool (specs/mcp.md,
// Read tools).
type readTool struct {
	Name         string
	Description  string
	Method       string
	Path         string // relative to the API base, such as /items/{itemId}
	Params       []param
	Body         []string // properties sent as the JSON request body
	Scopes       []string // x-meadowboard-scopes: the token needs one of them to see the tool
	Writes       bool     // the operation needs a write scope, such as next_item, which claims
	OpenWorld    bool     // the operation sends data outside the workspace
	InputSchema  map[string]any
	OutputSchema map[string]any
}

// mutationTool is one named mutation (specs/mcp.md, Mutation tools).
type mutationTool struct {
	Name         string // snake case
	Mutation     string // the mutation name
	Version      int    // the newest version
	Description  string
	Scopes       []string
	Proposable   bool
	Actors       []string
	Commutative  bool
	InputSchema  map[string]any
	ArgsRequired bool
	// Creates is the arg that holds the id of the entity the mutation
	// creates (x-meadowboard-mutation.creates), or "". The tool fills it in
	// with a new UUIDv7 when the caller leaves it out.
	Creates string
}

// catalog is every tool the spec defines.
type catalog struct {
	reads          map[string]*readTool
	mutations      map[string]*mutationTool
	order          []string // tool names in a stable order
	mutationResult map[string]any
}

// destructive lists the mutations whose tools carry destructiveHint.
var destructive = map[string]bool{
	"deleteItem": true, "deleteComment": true, "deleteStatus": true, "deleteLabel": true, "deleteCycle": true, "deleteRelease": true, "deleteTeam": true, "deleteView": true,
	"removeAttachment": true, "removeProjectMember": true, "revokeItemAccess": true, "archiveProject": true,
}

// openWorldReads are the read tools that send data outside the workspace:
// find_similar_items sends its text to the workspace's embedding provider.
var openWorldReads = map[string]bool{"find_similar_items": true}

// mutationExtras are the properties a mutation tool takes besides the
// mutation's args.
var mutationExtras = []string{"base_item_version", "evidence", "client_mutation_id"}

// loadCatalog builds the tools from the OpenAPI document.
func loadCatalog(openapi []byte) (*catalog, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(openapi, &doc); err != nil {
		return nil, fmt.Errorf("mcp: parse openapi: %w", err)
	}
	r := resolver{doc: doc}
	c := &catalog{reads: map[string]*readTool{}, mutations: map[string]*mutationTool{}}

	paths, _ := doc["paths"].(map[string]any)
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		item, _ := paths[path].(map[string]any)
		for _, method := range []string{"get", "post", "put", "patch", "delete"} {
			op, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			name, _ := op["x-meadowboard-mcp-tool"].(string)
			if name == "" {
				continue
			}
			t, err := r.readTool(name, strings.ToUpper(method), path, op)
			if err != nil {
				return nil, fmt.Errorf("mcp: tool %s: %w", name, err)
			}
			c.reads[name] = t
		}
	}

	schemas := r.schemas()
	for _, key := range slices.Sorted(maps.Keys(schemas)) {
		s, _ := schemas[key].(map[string]any)
		meta, ok := s["x-meadowboard-mutation"].(map[string]any)
		if !ok {
			continue
		}
		t, err := r.mutationTool(s, meta)
		if err != nil {
			return nil, fmt.Errorf("mcp: mutation schema %s: %w", key, err)
		}
		c.mutations[t.Name] = t
	}
	if result, err := r.resolve(map[string]any{"$ref": "#/components/schemas/MutationResult"}, nil); err == nil {
		c.mutationResult, _ = result.(map[string]any)
	} else {
		return nil, fmt.Errorf("mcp: MutationResult: %w", err)
	}

	c.order = append(slices.Sorted(maps.Keys(c.reads)), slices.Sorted(maps.Keys(c.mutations))...)
	if len(c.reads) == 0 || len(c.mutations) == 0 {
		return nil, fmt.Errorf("mcp: the spec defines no tools")
	}
	return c, nil
}

// resolver inlines $ref pointers of an OpenAPI document.
type resolver struct {
	doc map[string]any
}

func (r resolver) components(kind string) map[string]any {
	comps, _ := r.doc["components"].(map[string]any)
	m, _ := comps[kind].(map[string]any)
	return m
}

func (r resolver) schemas() map[string]any { return r.components("schemas") }

// lookup follows a local reference such as #/components/schemas/Item.
func (r resolver) lookup(ref string) (any, error) {
	parts := strings.Split(strings.TrimPrefix(ref, "#/"), "/")
	if !strings.HasPrefix(ref, "#/") || len(parts) != 3 || parts[0] != "components" {
		return nil, fmt.Errorf("unsupported reference %q", ref)
	}
	v, ok := r.components(parts[1])[parts[2]]
	if !ok {
		return nil, fmt.Errorf("unknown reference %q", ref)
	}
	return v, nil
}

// resolve returns v with every $ref replaced by a copy of its target.
// Recursive references are replaced by an unconstrained schema.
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
			// Keywords next to $ref, such as a description, win.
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
				continue // extensions are not JSON Schema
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

func (r resolver) readTool(name, method, path string, op map[string]any) (*readTool, error) {
	t := &readTool{Name: name, Method: method, Path: path, OpenWorld: openWorldReads[name]}
	scopes, _ := op["x-meadowboard-scopes"].([]any)
	for _, sc := range scopes {
		s, _ := sc.(string)
		t.Scopes = append(t.Scopes, s)
		if strings.HasSuffix(s, ":write") {
			t.Writes = true
		}
	}
	summary, _ := op["summary"].(string)
	description, _ := op["description"].(string)
	t.Description = strings.TrimSpace(strings.Join(slices.DeleteFunc([]string{summary, strings.TrimSpace(description)}, func(s string) bool { return s == "" }), "\n\n"))

	props := map[string]any{}
	var required []string
	params, _ := op["parameters"].([]any)
	for _, p := range params {
		resolved, err := r.resolve(p, nil)
		if err != nil {
			return nil, err
		}
		pm, _ := resolved.(map[string]any)
		pa := param{}
		pa.Name, _ = pm["name"].(string)
		pa.In, _ = pm["in"].(string)
		pa.Required, _ = pm["required"].(bool)
		pa.Schema, _ = pm["schema"].(map[string]any)
		explode, set := pm["explode"].(bool)
		pa.Explode = explode || !set
		if pa.Name == "" || (pa.In != "path" && pa.In != "query") {
			return nil, fmt.Errorf("unsupported parameter %v", pm)
		}
		pa.Required = pa.Required || pa.In == "path"
		t.Params = append(t.Params, pa)
		schema := maps.Clone(pa.Schema)
		if schema == nil {
			schema = map[string]any{}
		}
		if d, ok := pm["description"].(string); ok {
			schema["description"] = d
		}
		props[pa.Name] = schema
		if pa.Required {
			required = append(required, pa.Name)
		}
	}
	if rb, ok := op["requestBody"]; ok {
		resolved, err := r.resolve(rb, nil)
		if err != nil {
			return nil, err
		}
		rbm, _ := resolved.(map[string]any)
		content, _ := rbm["content"].(map[string]any)
		js, _ := content["application/json"].(map[string]any)
		schema, _ := js["schema"].(map[string]any)
		bodyProps, _ := schema["properties"].(map[string]any)
		for _, name := range slices.Sorted(maps.Keys(bodyProps)) {
			if _, clash := props[name]; clash {
				return nil, fmt.Errorf("body property %q clashes with a parameter", name)
			}
			props[name] = bodyProps[name]
			t.Body = append(t.Body, name)
		}
		required = append(required, anySlice(schema["required"])...)
	}
	t.InputSchema = map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		t.InputSchema["required"] = required
	}

	responses, _ := op["responses"].(map[string]any)
	ok, err := r.resolve(responses["200"], nil)
	if err != nil {
		return nil, err
	}
	okm, _ := ok.(map[string]any)
	content, _ := okm["content"].(map[string]any)
	js, _ := content["application/json"].(map[string]any)
	if schema, _ := js["schema"].(map[string]any); schema != nil && schema["type"] == "object" {
		t.OutputSchema = schema
	}
	return t, nil
}

func (r resolver) mutationTool(s, meta map[string]any) (*mutationTool, error) {
	// The mutation schema is allOf [MutationEnvelope, {name, version, args}].
	var body map[string]any
	all, _ := s["allOf"].([]any)
	for _, part := range all {
		if pm, ok := part.(map[string]any); ok {
			if props, ok := pm["properties"].(map[string]any); ok {
				body = props
			}
		}
	}
	nameSchema, _ := body["name"].(map[string]any)
	names, _ := nameSchema["enum"].([]any)
	versionSchema, _ := body["version"].(map[string]any)
	versions, _ := versionSchema["enum"].([]any)
	if len(names) != 1 || len(versions) == 0 {
		return nil, fmt.Errorf("no single name or no version")
	}
	t := &mutationTool{}
	t.Mutation, _ = names[0].(string)
	t.Name = snake(t.Mutation)
	for _, v := range versions {
		if n, ok := v.(int); ok && n > t.Version {
			t.Version = n
		}
	}
	args, err := r.resolve(body["args"], nil)
	if err != nil {
		return nil, err
	}
	argSchema, _ := args.(map[string]any)
	if argSchema == nil {
		return nil, fmt.Errorf("no args schema")
	}
	input := maps.Clone(argSchema)
	props, _ := input["properties"].(map[string]any)
	props = maps.Clone(props)
	if props == nil {
		props = map[string]any{}
	}
	for _, extra := range mutationExtras {
		if _, clash := props[extra]; clash {
			return nil, fmt.Errorf("args property %q clashes with a tool property", extra)
		}
	}
	evidence, err := r.resolve(map[string]any{"$ref": "#/components/schemas/Evidence"}, nil)
	if err != nil {
		return nil, err
	}
	props["base_item_version"] = map[string]any{"type": "integer", "minimum": 1,
		"description": "The item version you read. The change is refused with a conflict if the item changed since."}
	props["evidence"] = evidence
	props["client_mutation_id"] = map[string]any{"type": "string", "format": "uuid",
		"description": "A UUIDv7 that makes a retry idempotent. Generated per call when omitted."}
	req, _ := argSchema["required"].([]any)
	t.ArgsRequired = len(req) > 0
	if creates, _ := meta["creates"].(string); creates != "" {
		prop, _ := props[creates].(map[string]any)
		if prop == nil || prop["format"] != "uuid" || !slices.Contains(req, any(creates)) {
			return nil, fmt.Errorf("creates %q is not a required uuid arg", creates)
		}
		t.Creates = creates
		prop = maps.Clone(prop)
		description, _ := prop["description"].(string)
		prop["description"] = strings.TrimSpace(description + " Generated when left out; the result names it.")
		props[creates] = prop
		req = slices.DeleteFunc(slices.Clone(req), func(v any) bool { return v == any(creates) })
		if len(req) == 0 {
			delete(input, "required")
		} else {
			input["required"] = req
		}
	}
	input["properties"] = props
	input["type"] = "object"
	t.InputSchema = input

	description, _ := argSchema["description"].(string)
	risk, _ := meta["risk"].(string)
	t.Proposable, _ = meta["proposable"].(bool)
	t.Commutative, _ = meta["commutative"].(bool)
	t.Scopes = anySlice(meta["scopes"])
	t.Actors = anySlice(meta["actors"])
	t.Description = strings.TrimSpace(description)
	if risk != "" {
		t.Description += " Risk: " + risk + "."
	}
	if t.Proposable {
		t.Description += " Depending on your autonomy level, the change may become a proposal that a person reviews before it is applied."
	}
	return t, nil
}

func anySlice(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// snake turns a mutation name such as setStatus into set_status.
func snake(name string) string {
	var b strings.Builder
	for i, r := range name {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}
