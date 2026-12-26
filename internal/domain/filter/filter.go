// Package filter parses and checks item filters (specs/filters.md). It
// resolves relative values against a moment given by the caller, so it
// stays free of clocks; store compiles the result to SQL.
package filter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Limits of specs/filters.md.
const (
	MaxDepth      = 5
	MaxConditions = 50
	MaxValues     = 100
)

// Node is a parsed filter node: a group (All, Any or Not) or a condition.
type Node struct {
	All  []Node // set for {"all": …}; may be empty
	Any  []Node // set for {"any": …}; may be empty
	Not  *Node
	Kind Kind // which of the above, or a condition

	Field string
	Op    string
	// Values of in, not_in and the label operators. Ids are lower case;
	// Null records a null in the list, which is not in IDs.
	IDs  []string
	Null bool
	Ints []int // priority values
	// Value of a comparison, after resolving relative values.
	Date    time.Time // start_on, due_on: midnight UTC of the day
	Instant time.Time // created_at, updated_at, status_changed_at
	Int     int       // estimate
	Bool    bool      // confidential

	// Key is the custom field key of a field:<key> condition. Its
	// comparisons use Num (lt, lte, gt, gte), Date (before and the like)
	// or Scalar, the JSON value of eq.
	Key    string
	Num    float64
	Scalar json.RawMessage
}

// Kind tells the kinds of node apart.
type Kind int

// The kinds of node.
const (
	Condition Kind = iota
	All
	Any
	Not
)

// Moment is what relative values are resolved against.
type Moment struct {
	Today time.Time // a date, at midnight UTC
	Now   time.Time
	Me    string // the evaluating actor's id
}

// Error is an invalid filter. Pointer is the JSON pointer of the node at
// fault.
type Error struct{ Pointer string }

func (e *Error) Error() string { return fmt.Sprintf("filter: invalid node at %q", e.Pointer) }

type field struct {
	ops      []string
	kind     string // id, actor, category, priority, label, date, instant, estimate, bool
	nullable bool   // null is allowed in lists
	me       bool   // "@me" is allowed
}

var fields = map[string]field{
	"project":           {ops: []string{"in", "not_in"}, kind: "id"},
	"team":              {ops: []string{"in", "not_in"}, kind: "id", nullable: true},
	"status":            {ops: []string{"in", "not_in"}, kind: "id"},
	"status_category":   {ops: []string{"in", "not_in"}, kind: "category"},
	"priority":          {ops: []string{"in", "not_in"}, kind: "priority"},
	"assignee":          {ops: []string{"in", "not_in"}, kind: "id", nullable: true, me: true},
	"created_by":        {ops: []string{"in", "not_in"}, kind: "id", me: true},
	"label":             {ops: []string{"has_any", "has_all", "has_none"}, kind: "id"},
	"cycle":             {ops: []string{"in", "not_in"}, kind: "id", nullable: true},
	"release":           {ops: []string{"in", "not_in"}, kind: "id", nullable: true},
	"parent":            {ops: []string{"in", "not_in"}, kind: "id", nullable: true},
	"start_on":          {ops: []string{"before", "on_or_before", "after", "on_or_after", "is_set", "is_not_set"}, kind: "date"},
	"due_on":            {ops: []string{"before", "on_or_before", "after", "on_or_after", "is_set", "is_not_set"}, kind: "date"},
	"estimate":          {ops: []string{"eq", "lt", "lte", "gt", "gte", "is_set", "is_not_set"}, kind: "estimate"},
	"created_at":        {ops: []string{"before", "after"}, kind: "instant"},
	"updated_at":        {ops: []string{"before", "after"}, kind: "instant"},
	"status_changed_at": {ops: []string{"before", "after"}, kind: "instant"},
	"confidential":      {ops: []string{"eq"}, kind: "bool"},
}

// customField is a field:<key> condition. Its operators don't depend on
// the field's type: each matches values of the JSON type it compares
// (specs/filters.md, Custom fields).
var customField = field{ops: []string{"in", "not_in", "has_any", "has_all", "has_none", "eq", "lt", "lte", "gt", "gte",
	"before", "on_or_before", "after", "on_or_after", "is_set", "is_not_set"}, kind: "custom", nullable: true, me: true}

// CustomPrefix starts the name of a custom field in a filter.
const CustomPrefix = "field:"

var customKeyRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

var categories = []string{"backlog", "todo", "in_progress", "review", "done", "cancelled"}

var (
	uuidRE     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	relDateRE  = regexp.MustCompile(`^@today(?:([+-])([1-9][0-9]{0,3}))?$`)
	relNowRE   = regexp.MustCompile(`^@now-([1-9][0-9]{0,4})([dh])$`)
	absDateRE  = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	numberRE   = regexp.MustCompile(`^-?(0|[1-9][0-9]*)$`)
	maxRelDays = 3650
)

// Parse parses and checks a filter, resolving relative values against m.
func Parse(raw json.RawMessage, m Moment) (Node, error) {
	p := parser{m: m}
	return p.node(raw, "", 0)
}

type parser struct {
	m          Moment
	conditions int
}

func fail(ptr string) error { return &Error{Pointer: ptr} }

func (p *parser) node(raw json.RawMessage, ptr string, depth int) (Node, error) {
	var obj map[string]json.RawMessage
	if err := strictObject(raw, &obj); err != nil {
		return Node{}, fail(ptr)
	}
	for _, k := range []string{"all", "any", "not"} {
		v, ok := obj[k]
		if !ok {
			continue
		}
		if len(obj) != 1 || depth+1 > MaxDepth {
			return Node{}, fail(ptr)
		}
		if k == "not" {
			child, err := p.node(v, ptr+"/not", depth+1)
			if err != nil {
				return Node{}, err
			}
			return Node{Kind: Not, Not: &child}, nil
		}
		var list []json.RawMessage
		if err := json.Unmarshal(v, &list); err != nil || list == nil {
			return Node{}, fail(ptr)
		}
		children := []Node{}
		for i, c := range list {
			child, err := p.node(c, fmt.Sprintf("%s/%s/%d", ptr, k, i), depth+1)
			if err != nil {
				return Node{}, err
			}
			children = append(children, child)
		}
		if k == "all" {
			return Node{Kind: All, All: children}, nil
		}
		return Node{Kind: Any, Any: children}, nil
	}
	p.conditions++
	if p.conditions > MaxConditions {
		return Node{}, fail(ptr)
	}
	n, ok := p.condition(obj)
	if !ok {
		return Node{}, fail(ptr)
	}
	return n, nil
}

func (p *parser) condition(obj map[string]json.RawMessage) (Node, bool) {
	var name, op string
	if json.Unmarshal(obj["field"], &name) != nil || json.Unmarshal(obj["op"], &op) != nil {
		return Node{}, false
	}
	f, ok := fields[name]
	key, custom := strings.CutPrefix(name, CustomPrefix)
	if custom {
		f, ok = customField, customKeyRE.MatchString(key)
	}
	if !ok || !slices.Contains(f.ops, op) {
		return Node{}, false
	}
	raw, hasValue := obj["value"]
	keys := 2
	if hasValue {
		keys = 3
	}
	if len(obj) != keys {
		return Node{}, false
	}
	n := Node{Kind: Condition, Field: name, Op: op}
	if custom {
		n.Key = key
	}
	if op == "is_set" || op == "is_not_set" {
		return n, !hasValue
	}
	if !hasValue {
		return Node{}, false
	}
	if custom {
		return p.custom(n, f, raw)
	}
	switch f.kind {
	case "id", "category", "priority":
		return p.list(n, f, raw)
	case "date":
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return Node{}, false
		}
		d, ok := p.date(s)
		n.Date = d
		return n, ok
	case "instant":
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return Node{}, false
		}
		t, ok := p.instant(s)
		n.Instant = t
		return n, ok
	case "estimate":
		v, ok := integer(raw)
		n.Int = v
		return n, ok && v >= 0 && v <= 1000
	case "bool":
		b := bytes.TrimSpace(raw)
		if !bytes.Equal(b, []byte("true")) && !bytes.Equal(b, []byte("false")) {
			return Node{}, false
		}
		n.Bool = bytes.Equal(b, []byte("true"))
		return n, true
	}
	return Node{}, false
}

// custom parses the value of a field:<key> condition.
func (p *parser) custom(n Node, f field, raw json.RawMessage) (Node, bool) {
	switch n.Op {
	case "in", "not_in":
		return p.list(n, f, raw)
	case "has_any", "has_all", "has_none":
		f.nullable, f.me = false, false
		return p.list(n, f, raw)
	case "eq":
		var v any
		if json.Unmarshal(raw, &v) != nil {
			return Node{}, false
		}
		switch v.(type) {
		case string, float64, bool:
			n.Scalar, _ = json.Marshal(v)
			return n, true
		}
		return Node{}, false
	case "lt", "lte", "gt", "gte":
		var v float64
		if json.Unmarshal(raw, &v) != nil {
			return Node{}, false
		}
		n.Num = v
		return n, true
	}
	var s string // before, on_or_before, after, on_or_after
	if json.Unmarshal(raw, &s) != nil {
		return Node{}, false
	}
	d, ok := p.date(s)
	n.Date = d
	return n, ok
}

func (p *parser) list(n Node, f field, raw json.RawMessage) (Node, bool) {
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil || len(list) == 0 || len(list) > MaxValues {
		return Node{}, false
	}
	seen := map[string]bool{}
	for _, v := range list {
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			if !f.nullable || n.Null {
				return Node{}, false
			}
			n.Null = true
			continue
		}
		switch f.kind {
		case "priority":
			i, ok := integer(v)
			if !ok || i < 0 || i > 4 || slices.Contains(n.Ints, i) {
				return Node{}, false
			}
			n.Ints = append(n.Ints, i)
			continue
		}
		var s, key string
		if json.Unmarshal(v, &s) != nil {
			return Node{}, false
		}
		switch {
		case f.kind == "category":
			if !slices.Contains(categories, s) {
				return Node{}, false
			}
			key = s
		case s == "@me" && f.me:
			key = s
			s = p.m.Me
		case uuidRE.MatchString(s):
			key = strings.ToLower(s)
		default:
			return Node{}, false
		}
		if seen[key] {
			return Node{}, false
		}
		seen[key] = true
		n.IDs = append(n.IDs, strings.ToLower(s))
	}
	return n, true
}

func (p *parser) date(s string) (time.Time, bool) {
	if m := relDateRE.FindStringSubmatch(s); m != nil {
		days := 0
		if m[1] != "" {
			days, _ = strconv.Atoi(m[2])
			if days > maxRelDays {
				return time.Time{}, false
			}
			if m[1] == "-" {
				days = -days
			}
		}
		return p.m.Today.AddDate(0, 0, days), true
	}
	if !absDateRE.MatchString(s) {
		return time.Time{}, false
	}
	d, err := time.Parse(time.DateOnly, s)
	return d, err == nil
}

func (p *parser) instant(s string) (time.Time, bool) {
	if m := relNowRE.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		if m[2] == "d" {
			if n > maxRelDays {
				return time.Time{}, false
			}
			return p.m.Now.Add(-time.Duration(n) * 24 * time.Hour), true
		}
		if n > maxRelDays*24 {
			return time.Time{}, false
		}
		return p.m.Now.Add(-time.Duration(n) * time.Hour), true
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	return t, err == nil
}

func integer(raw json.RawMessage) (int, bool) {
	b := string(bytes.TrimSpace(raw))
	if !numberRE.MatchString(b) || len(b) > 6 {
		return 0, false
	}
	i, err := strconv.Atoi(b)
	return i, err == nil
}

// strictObject decodes a JSON object, rejecting repeated keys.
func strictObject(raw json.RawMessage, out *map[string]json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	t, err := dec.Token()
	if err != nil || t != json.Delim('{') {
		return fmt.Errorf("not an object")
	}
	m := map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		k, _ := t.(string)
		if _, dup := m[k]; dup {
			return fmt.Errorf("repeated key %q", k)
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return err
		}
		m[k] = v
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	*out = m
	return nil
}

// Order is the order of a query (specs/filters.md, Order).
type Order struct {
	// Field is a built-in field name or field:<key>.
	Field string
	Desc  bool
}

// CustomKey returns the key of a field:<key> order, and whether it is
// one.
func (o Order) CustomKey() (string, bool) {
	return strings.CutPrefix(o.Field, CustomPrefix)
}

var orderFields = []string{"rank", "priority", "due_on", "start_on", "estimate", "created_at", "updated_at", "status_changed_at", "number"}

// ParseOrder checks an order; an empty field means rank.
func ParseOrder(field, direction string) (Order, bool) {
	if field == "" {
		field = "rank"
	}
	if key, custom := strings.CutPrefix(field, CustomPrefix); custom {
		if !customKeyRE.MatchString(key) {
			return Order{}, false
		}
	} else if !slices.Contains(orderFields, field) {
		return Order{}, false
	}
	switch direction {
	case "", "asc":
		return Order{Field: field}, true
	case "desc":
		return Order{Field: field, Desc: true}, true
	}
	return Order{}, false
}
