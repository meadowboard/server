package apiclient

import (
	"reflect"
	"testing"

	"go.yaml.in/yaml/v4"

	server "github.com/meadowboard/server"
)

// TestClientCoversEveryOperation fails when the generated client is older
// than specs/openapi/v1.yaml: run go generate ./internal/apiclient.
func TestClientCoversEveryOperation(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			OperationID string `yaml:"operationId"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(server.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	client := reflect.TypeFor[ClientInterface]()
	n := 0
	for path, ops := range doc.Paths {
		for method, op := range ops {
			if op.OperationID == "" {
				continue
			}
			n++
			name := string(op.OperationID[0]-'a'+'A') + op.OperationID[1:]
			if _, ok := client.MethodByName(name); !ok {
				if _, ok := client.MethodByName(name + "WithBody"); !ok {
					t.Errorf("%s %s: no client method %s; regenerate with go generate ./internal/apiclient", method, path, name)
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no operations found")
	}
}
