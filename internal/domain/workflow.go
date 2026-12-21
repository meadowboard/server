package domain

// StatusCategories are the fixed status categories, in workflow order.
var StatusCategories = []string{"backlog", "todo", "in_progress", "review", "done", "cancelled"}

// OptionalStatusCategory reports whether a project may have no status in
// category c. Only review is optional.
func OptionalStatusCategory(c string) bool {
	return c == "review"
}

// StandInCategory returns the category whose first status stands in for c
// in a project without a status of c: in_progress for review, c otherwise.
func StandInCategory(c string) string {
	if c == "review" {
		return "in_progress"
	}
	return c
}

// DefaultStatus is one status of the default set every new project gets.
type DefaultStatus struct {
	NameKey  string // message key clients translate
	Category string
	Position int
}

// DefaultStatuses returns the default statuses: one per required category,
// named by the message key status.<category>, in workflow order.
func DefaultStatuses() []DefaultStatus {
	var out []DefaultStatus
	for _, c := range StatusCategories {
		if OptionalStatusCategory(c) {
			continue
		}
		out = append(out, DefaultStatus{NameKey: "status." + c, Category: c, Position: len(out) + 1})
	}
	return out
}
