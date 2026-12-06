package domain

import (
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
