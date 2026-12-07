package appui

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	long := strings.Repeat("x", 201)
	for _, tc := range []struct {
		name string
		in   string
		want string // the cleaned tree as JSON, or "" for ErrInvalid
	}{
		{"a text", `{"type":"text","text":"Hi"}`, `{"type":"text","text":"Hi"}`},
		{"unknown properties go", `{"type":"text","text":"Hi","onclick":"x","title":"t"}`, `{"type":"text","text":"Hi"}`},
		{"leaf children go", `{"type":"field","label":"Size","value":"2 MB","children":[{"type":"divider"}]}`,
			`{"type":"field","label":"Size","value":"2 MB"}`},
		{"a card with its children", `{"type":"card","title":"Files","children":[
			{"type":"field","label":"Count","value":"3"},
			{"type":"list","children":[{"type":"link","label":"a.pdf","href":"https://files.example.com/a"}]},
			{"type":"button","label":"Refresh","action":"refresh"},
			{"type":"badge","label":"Synced","tone":"success"},
			{"type":"divider"}]}`,
			`{"type":"card","title":"Files","children":[{"type":"field","label":"Count","value":"3"},` +
				`{"type":"list","children":[{"type":"link","label":"a.pdf","href":"https://files.example.com/a"}]},` +
				`{"type":"button","label":"Refresh","action":"refresh"},{"type":"badge","label":"Synced","tone":"success"},{"type":"divider"}]}`},
		{"bad children are dropped, good ones kept", `{"type":"list","children":[
			{"type":"script","text":"x"},
			{"type":"link","label":"js","href":"javascript:alert(1)"},
			{"type":"link","label":"http","href":"http://example.com"},
			{"type":"link","label":"user","href":"https://u:p@example.com"},
			{"type":"button","label":"Go","action":"Not An Id"},
			{"type":"button","label":"Go"},
			{"type":"badge","label":"x","tone":"pink"},
			{"type":"text"},
			{"type":"field","value":"no label"},
			{"type":"card","title":"` + long + `"},
			{"type":"text","text":42},
			"not a node",
			{"type":"text","text":"kept"}]}`,
			`{"type":"list","children":[{"type":"text","text":"kept"}]}`},
		{"a dropped root is invalid", `{"type":"iframe"}`, ""},
		{"not a node is invalid", `"text"`, ""},
		{"not JSON is invalid", `{`, ""},
		{"eight levels is fine", nest(8), strings.ReplaceAll(nest(8), ` `, ``)},
		{"nine levels is invalid", nest(9), ""},
		{"too many nodes is invalid", wide(4, 50), ""},
		{"more than 50 children drops the node", `{"type":"card","children":[{"type":"list","children":[` +
			strings.Repeat(`{"type":"divider"},`, 50) + `{"type":"divider"}]}]}`, `{"type":"card"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Clean([]byte(tc.in))
			if tc.want == "" {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("Clean = %+v, %v; want ErrInvalid", got, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			out, _ := json.Marshal(got)
			if string(out) != tc.want {
				t.Fatalf("Clean =\n%s\nwant\n%s", out, tc.want)
			}
		})
	}
}

// nest is a tree of depth lists, one inside the other, with a divider at
// the bottom when there is room.
func nest(depth int) string {
	s := `{"type":"divider"}`
	for range depth - 1 {
		s = `{"type":"list","children":[` + s + `]}`
	}
	return s
}

// wide is a card with lists of 50 dividers each: 1 + lists*51 nodes.
func wide(lists, each int) string {
	list := `{"type":"list","children":[` + strings.TrimSuffix(strings.Repeat(`{"type":"divider"},`, each), ",") + `]}`
	return `{"type":"card","children":[` + strings.TrimSuffix(strings.Repeat(list+",", lists), ",") + `]}`
}
