package domain

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// aliasPattern is what a {"$new": alias} placeholder may name.
var aliasPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,63}$`)

// ResolveAliases replaces every {"$new": "alias"} object in doc, a value
// decoded from JSON, with an id: the one aliases already holds for that
// alias, or a new one from newID, which is then added to aliases. The same
// alias always becomes the same id, so a later step can name what an
// earlier step creates (specs/change-sets.md, Ids).
//
// An object with a "$new" key that is not exactly such a placeholder is
// invalid; ResolveAliases then returns false and the JSON pointer of that
// object, relative to doc.
func ResolveAliases(doc any, aliases map[string]string, newID func() string) (any, string, bool) {
	return resolveAliases(doc, "", aliases, newID)
}

func resolveAliases(v any, at string, aliases map[string]string, newID func() string) (any, string, bool) {
	switch v := v.(type) {
	case map[string]any:
		if raw, ok := v["$new"]; ok {
			alias, isString := raw.(string)
			if len(v) != 1 || !isString || !aliasPattern.MatchString(alias) {
				return nil, at, false
			}
			id, known := aliases[alias]
			if !known {
				id = newID()
				aliases[alias] = id
			}
			return id, "", true
		}
		// Walk keys in order so ids are handed out deterministically.
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			r, bad, ok := resolveAliases(v[k], at+"/"+escapePointer(k), aliases, newID)
			if !ok {
				return nil, bad, false
			}
			v[k] = r
		}
		return v, "", true
	case []any:
		for i, e := range v {
			r, bad, ok := resolveAliases(e, at+"/"+strconv.Itoa(i), aliases, newID)
			if !ok {
				return nil, bad, false
			}
			v[i] = r
		}
		return v, "", true
	default:
		return v, "", true
	}
}

// escapePointer escapes a JSON pointer reference token (RFC 6901).
func escapePointer(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}
