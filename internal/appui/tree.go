// Package appui cleans the declarative UI trees apps answer with
// (specs/app-manifest.md, Declarative UI).
package appui

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"unicode/utf8"
)

// Limits on a tree.
const (
	MaxDepth    = 8
	MaxNodes    = 200
	maxChildren = 50
)

// ErrInvalid means the tree can't be rendered: it isn't a node, its root
// was dropped, or it is too deep or too large.
var ErrInvalid = errors.New("appui: invalid tree")

// Node is one cleaned AppUiNode. Empty properties are left out.
type Node struct {
	Type     string  `json:"type"`
	Title    string  `json:"title,omitempty"`
	Label    string  `json:"label,omitempty"`
	Value    string  `json:"value,omitempty"`
	Text     string  `json:"text,omitempty"`
	Href     string  `json:"href,omitempty"`
	Action   string  `json:"action,omitempty"`
	Tone     string  `json:"tone,omitempty"`
	Children []*Node `json:"children,omitempty"`
}

// raw is a node as the app sent it. Unknown properties are ignored by
// decoding; a property of the wrong JSON type drops the node.
type raw struct {
	Type     string            `json:"type"`
	Title    *string           `json:"title"`
	Label    *string           `json:"label"`
	Value    *string           `json:"value"`
	Text     *string           `json:"text"`
	Href     *string           `json:"href"`
	Action   *string           `json:"action"`
	Tone     *string           `json:"tone"`
	Children []json.RawMessage `json:"children"`
}

var actionID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

var tones = map[string]bool{"neutral": true, "info": true, "success": true, "warning": true, "danger": true}

// Clean parses and cleans a tree: unknown properties and the children of
// leaf types are dropped, as are nodes of unknown types, nodes missing the
// property their type needs and nodes that break AppUiNode. It returns
// ErrInvalid when the root is dropped or the tree is deeper than MaxDepth
// or has more than MaxNodes nodes.
func Clean(data []byte) (*Node, error) {
	c := cleaner{}
	n, err := c.node(data, 1)
	if err != nil {
		return nil, err
	}
	if n == nil {
		return nil, ErrInvalid
	}
	return n, nil
}

type cleaner struct{ nodes int }

func (c *cleaner) node(data []byte, depth int) (*Node, error) {
	if depth > MaxDepth {
		return nil, ErrInvalid
	}
	c.nodes++
	if c.nodes > MaxNodes {
		return nil, ErrInvalid
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		if depth == 1 {
			return nil, ErrInvalid
		}
		return nil, nil // a malformed child is dropped like an invalid one
	}
	n := &Node{Type: r.Type}
	ok := true
	text := func(dst *string, v *string, limit int) {
		if v == nil {
			return
		}
		if utf8.RuneCountInString(*v) > limit || !utf8.ValidString(*v) {
			ok = false
			return
		}
		*dst = *v
	}
	switch r.Type {
	case "card":
		text(&n.Title, r.Title, 200)
	case "field":
		text(&n.Label, r.Label, 200)
		text(&n.Value, r.Value, 2000)
		ok = ok && r.Label != nil
	case "text":
		text(&n.Text, r.Text, 4000)
		ok = ok && r.Text != nil
	case "button":
		text(&n.Label, r.Label, 200)
		ok = ok && r.Label != nil && r.Action != nil && actionID.MatchString(*r.Action)
		if ok {
			n.Action = *r.Action
		}
	case "link":
		text(&n.Label, r.Label, 200)
		ok = ok && r.Label != nil && r.Href != nil && httpsURL(*r.Href)
		if ok {
			n.Href = *r.Href
		}
	case "badge":
		text(&n.Label, r.Label, 200)
		ok = ok && r.Label != nil
		if r.Tone != nil {
			ok = ok && tones[*r.Tone]
			n.Tone = *r.Tone
		}
	case "list", "divider":
	default:
		ok = false
	}
	if !ok {
		return nil, nil
	}
	if r.Type != "card" && r.Type != "list" {
		return n, nil
	}
	if len(r.Children) > maxChildren {
		return nil, nil
	}
	for _, child := range r.Children {
		cn, err := c.node(child, depth+1)
		if err != nil {
			return nil, err
		}
		if cn != nil {
			n.Children = append(n.Children, cn)
		}
	}
	return n, nil
}

// httpsURL reports whether s is an absolute https URL with a host.
func httpsURL(s string) bool {
	if len(s) > 2048 {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}
