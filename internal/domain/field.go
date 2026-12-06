package domain

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// fieldKeyPattern is the form of a custom field key (specs/fields.md).
var fieldKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

// ValidFieldKey reports whether key may name a custom field.
func ValidFieldKey(key string) bool { return fieldKeyPattern.MatchString(key) }

// FieldTypeHasOptions reports whether fields of a type choose from
// options.
func FieldTypeHasOptions(fieldType string) bool {
	return fieldType == "select" || fieldType == "multi_select"
}

// WorkspaceNamespace is the custom field namespace of fields defined in
// the workspace. App ids are reverse-DNS names, so none can take it.
const WorkspaceNamespace = "workspace"

// MaxFieldsPerScope is how many fields, archived ones included, the
// workspace-wide scope and each project may have.
const MaxFieldsPerScope = 100

// InvalidFieldOption returns the index of the first option whose id or
// normalised name repeats an earlier one, or whose name is empty or
// longer than 50 characters, and -1 when all are valid. Names are
// compared case-insensitively.
func InvalidFieldOption(ids, names []string) int {
	var seenIDs, seenNames []string
	for i := range ids {
		name := strings.ToLower(NormalizeText(names[i]))
		if !TextLengthBetween(name, 1, 50) || slices.Contains(seenIDs, ids[i]) || slices.Contains(seenNames, name) {
			return i
		}
		seenIDs, seenNames = append(seenIDs, ids[i]), append(seenNames, name)
	}
	return -1
}

// uuidPattern is a UUID in its canonical lower-case form.
var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidFieldValue reports whether a non-null JSON value fits a workspace
// field of fieldType with the given option ids (specs/fields.md, Values).
// For actor fields it checks only the form of the id; whether the actor
// exists is for the caller to check.
func ValidFieldValue(fieldType string, optionIDs []string, raw json.RawMessage) bool {
	switch fieldType {
	case "text":
		return CustomField{Type: "string"}.ValidCustomFieldValue(raw)
	case "checkbox":
		return CustomField{Type: "boolean"}.ValidCustomFieldValue(raw)
	case "number", "date", "url":
		return CustomField{Type: fieldType}.ValidCustomFieldValue(raw)
	case "select":
		return CustomField{Type: "enum", Options: optionIDs}.ValidCustomFieldValue(raw)
	case "actor":
		var s string
		return json.Unmarshal(raw, &s) == nil && uuidPattern.MatchString(s)
	case "multi_select":
		var ids []string
		if err := json.Unmarshal(raw, &ids); err != nil || len(ids) == 0 {
			return false
		}
		for i, id := range ids {
			if !slices.Contains(optionIDs, id) || slices.Contains(ids[:i], id) {
				return false
			}
		}
		return true
	}
	return false
}
