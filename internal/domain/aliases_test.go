package domain

import (
	"encoding/json"
	"fmt"
	"testing"
)

func TestResolveAliases(t *testing.T) {
	cases := []struct {
		name    string
		doc     string
		known   map[string]string
		want    string
		bad     string
		aliases map[string]string
	}{
		{name: "no placeholders", doc: `{"a":1,"b":[true,"x"]}`, want: `{"a":1,"b":[true,"x"]}`, aliases: map[string]string{}},
		{name: "one placeholder", doc: `{"project_id":{"$new":"web"}}`, want: `{"project_id":"id-1"}`, aliases: map[string]string{"web": "id-1"}},
		{name: "same alias, same id", doc: `{"a":{"$new":"x"},"b":[{"$new":"x"}]}`, want: `{"a":"id-1","b":["id-1"]}`, aliases: map[string]string{"x": "id-1"}},
		{name: "keys in order", doc: `{"b":{"$new":"second"},"a":{"$new":"first"}}`, want: `{"a":"id-1","b":"id-2"}`, aliases: map[string]string{"first": "id-1", "second": "id-2"}},
		{name: "known from an earlier step", doc: `{"status_id":{"$new":"done"}}`, known: map[string]string{"done": "id-9"}, want: `{"status_id":"id-9"}`, aliases: map[string]string{"done": "id-9"}},
		{name: "extra key", doc: `{"a":{"$new":"x","name":"y"}}`, bad: "/a"},
		{name: "not a string", doc: `{"a":[{"$new":3}]}`, bad: "/a/0"},
		{name: "empty alias", doc: `{"a":{"$new":""}}`, bad: "/a"},
		{name: "alias too long", doc: fmt.Sprintf(`{"a":{"$new":"%065d"}}`, 0), bad: "/a"},
		{name: "escaped pointer", doc: `{"a/b":{"$new":"no spaces"}}`, bad: "/a~1b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var doc any
			if err := json.Unmarshal([]byte(c.doc), &doc); err != nil {
				t.Fatal(err)
			}
			aliases := map[string]string{}
			for k, v := range c.known {
				aliases[k] = v
			}
			n := 0
			newID := func() string { n++; return fmt.Sprintf("id-%d", n) }
			got, bad, ok := ResolveAliases(doc, aliases, newID)
			if c.bad != "" {
				if ok || bad != c.bad {
					t.Fatalf("got ok=%v at %q, want invalid at %q", ok, bad, c.bad)
				}
				return
			}
			if !ok {
				t.Fatalf("invalid at %q", bad)
			}
			out, _ := json.Marshal(got)
			if string(out) != c.want {
				t.Errorf("got %s, want %s", out, c.want)
			}
			if fmt.Sprint(aliases) != fmt.Sprint(c.aliases) {
				t.Errorf("aliases %v, want %v", aliases, c.aliases)
			}
		})
	}
}
