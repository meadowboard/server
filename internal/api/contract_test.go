package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"go.yaml.in/yaml/v4"

	server "github.com/meadowboard/server"
)

// contractURL names the OpenAPI document inside the schema compiler.
const contractURL = "https://meadowboard.com/specs/openapi/v1.json"

// contract checks API responses against specs/openapi/v1.yaml: every
// successful response must belong to a documented operation and status,
// and every JSON body must match the schema documented for it. Error
// statuses an operation doesn't list must still be problem documents.
type contract struct {
	doc      map[string]any
	routes   []route
	compiler *jsonschema.Compiler
	mu       sync.Mutex
	schemas  map[string]*jsonschema.Schema
}

type route struct {
	pattern  *regexp.Regexp
	template string
	method   string
	op       map[string]any
}

var (
	contractOnce sync.Once
	theContract  *contract
	contractErr  error
)

func loadContract() (*contract, error) {
	contractOnce.Do(func() {
		var tree map[string]any
		if contractErr = yaml.Unmarshal(server.OpenAPI, &tree); contractErr != nil {
			return
		}
		raw, err := json.Marshal(tree)
		if err != nil {
			contractErr = err
			return
		}
		inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
		if err != nil {
			contractErr = err
			return
		}
		c := &contract{doc: tree, compiler: jsonschema.NewCompiler(), schemas: map[string]*jsonschema.Schema{}}
		c.compiler.DefaultDraft(jsonschema.Draft2020)
		c.compiler.AssertFormat()
		if contractErr = c.compiler.AddResource(contractURL, inst); contractErr != nil {
			return
		}
		paths, _ := tree["paths"].(map[string]any)
		param := regexp.MustCompile(`\\\{[^}]+\\\}`)
		for template, item := range paths {
			ops, _ := item.(map[string]any)
			for method, op := range ops {
				opm, ok := op.(map[string]any)
				if !ok {
					continue
				}
				re := "^" + param.ReplaceAllString(regexp.QuoteMeta(template), `[^/]+`) + "$"
				c.routes = append(c.routes, route{regexp.MustCompile(re), template, strings.ToUpper(method), opm})
			}
		}
		// Literal paths win over templated ones, such as /items/{id} vs
		// a fixed segment.
		slices.SortFunc(c.routes, func(a, b route) int { return strings.Count(a.template, "{") - strings.Count(b.template, "{") })
		theContract = c
	})
	return theContract, contractErr
}

// checkContract returns an observer that reports contract violations as
// test errors.
func checkContract(t *testing.T) func(*http.Request, int, http.Header, []byte) {
	c, err := loadContract()
	if err != nil {
		t.Fatalf("load contract: %v", err)
	}
	return func(r *http.Request, status int, h http.Header, body []byte) {
		// A compressed body is checked as the client reads it.
		if h.Get("Content-Encoding") == "gzip" {
			zr, err := gzip.NewReader(bytes.NewReader(body))
			if err == nil {
				body, err = io.ReadAll(zr)
			}
			if err != nil {
				t.Errorf("contract: %s %s → %d: gzip body: %v", r.Method, r.URL.Path, status, err)
				return
			}
		}
		if err := c.check(r.Method, r.URL.Path, status, h.Get("Content-Type"), body); err != nil {
			t.Errorf("contract: %s %s → %d: %v\nbody: %.300s", r.Method, r.URL.Path, status, err, body)
		}
	}
}

func pointerEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func (c *contract) check(method, path string, status int, contentType string, body []byte) error {
	if !strings.HasPrefix(path, "/v1/") {
		return nil // OAuth and other endpoints are outside the OpenAPI document
	}
	apiPath := strings.TrimPrefix(path, "/v1")
	var rt *route
	for i := range c.routes {
		if c.routes[i].method == method && c.routes[i].pattern.MatchString(apiPath) {
			rt = &c.routes[i]
			break
		}
	}
	if rt == nil {
		if status < 400 {
			return fmt.Errorf("no operation in the spec for %s %s", method, apiPath)
		}
		return c.checkProblem(status, contentType, body)
	}
	responses, _ := rt.op["responses"].(map[string]any)
	code := strconv.Itoa(status)
	resp, ok := responses[code]
	if !ok {
		resp, ok = responses[code[:1]+"XX"]
	}
	if !ok {
		resp, ok = responses["default"]
	}
	if !ok {
		if status >= 400 {
			return c.checkProblem(status, contentType, body)
		}
		return fmt.Errorf("status %d is not documented for %s", status, rt.op["operationId"])
	}
	base := "#/paths/" + pointerEscape(rt.template) + "/" + strings.ToLower(method) + "/responses/" + pointerEscape(code)
	respMap, _ := resp.(map[string]any)
	if ref, ok := respMap["$ref"].(string); ok {
		base = ref
		name := strings.TrimPrefix(ref, "#/components/responses/")
		comps, _ := c.doc["components"].(map[string]any)
		all, _ := comps["responses"].(map[string]any)
		respMap, _ = all[name].(map[string]any)
	}
	content, _ := respMap["content"].(map[string]any)
	if len(content) == 0 {
		switch {
		case len(body) == 0:
			return nil
		case status >= 400: // such as 410 on the sync feed
			return c.checkProblem(status, contentType, body)
		}
		return fmt.Errorf("documented without a body, but has one")
	}
	mt, _, _ := mime.ParseMediaType(contentType)
	media, ok := content[mt].(map[string]any)
	if !ok {
		return fmt.Errorf("content type %q is not documented", mt)
	}
	if _, ok := media["schema"]; !ok {
		return nil
	}
	return c.validate(base+"/content/"+pointerEscape(mt)+"/schema", body)
}

func (c *contract) checkProblem(status int, contentType string, body []byte) error {
	if status == http.StatusMethodNotAllowed && len(body) == 0 {
		return nil
	}
	if mt, _, _ := mime.ParseMediaType(contentType); mt != "application/problem+json" {
		return fmt.Errorf("an error response is %q, not a problem document", mt)
	}
	return c.validate("#/components/schemas/Problem", body)
}

func (c *contract) validate(pointer string, body []byte) error {
	c.mu.Lock()
	s, ok := c.schemas[pointer]
	if !ok {
		var err error
		if s, err = c.compiler.Compile(contractURL + pointer); err != nil {
			c.mu.Unlock()
			return fmt.Errorf("compile %s: %w", pointer, err)
		}
		c.schemas[pointer] = s
	}
	c.mu.Unlock()
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("body is not JSON: %w", err)
	}
	if err := s.Validate(inst); err != nil {
		// GoString lists every failing keyword with its location; Error
		// gives only the first line.
		var verr *jsonschema.ValidationError
		if errors.As(err, &verr) {
			return fmt.Errorf("body does not match %s: %s", pointer, verr.GoString())
		}
		return fmt.Errorf("body does not match %s: %w", pointer, err)
	}
	return nil
}

func TestContract_Checker(t *testing.T) {
	c, err := loadContract()
	if err != nil {
		t.Fatal(err)
	}
	me := `{"actor":{"id":"0193a5e0-0000-7000-8000-00000000a001","kind":"human","display_name":"Ada"},"scopes":[],"role":"member"}`
	problem := `{"type":"about:blank","title":"Not found","status":404,"reason_key":"problem.not_found"}`
	tests := []struct {
		name, method, path string
		status             int
		contentType, body  string
		wantErr            bool
	}{
		{"documented response", "GET", "/v1/me", 200, "application/json", me, false},
		{"wrong shape", "GET", "/v1/me", 200, "application/json", `{"actor":1}`, true},
		{"undocumented endpoint", "GET", "/v1/secret", 200, "application/json", `{}`, true},
		{"problem for an unknown endpoint", "GET", "/v1/secret", 404, "application/problem+json", problem, false},
		{"error that is no problem", "GET", "/v1/me", 500, "text/plain", "oops", true},
		{"outside the API", "POST", "/oauth/token", 200, "application/json", `{}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := c.check(tt.method, tt.path, tt.status, tt.contentType, []byte(tt.body))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
