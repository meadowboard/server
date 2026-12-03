package domain

// StatusCategories are the fixed status categories, in workflow order.
var StatusCategories = []string{"backlog", "todo", "in_progress", "done", "cancelled"}

// DefaultStatus is one status of the default set every new project gets.
type DefaultStatus struct {
	NameKey  string // message key clients translate
	Category string
	Position int
}

// DefaultStatuses returns the default statuses: one per category, named by
// the message key status.<category>, in workflow order.
func DefaultStatuses() []DefaultStatus {
	out := make([]DefaultStatus, len(StatusCategories))
	for i, c := range StatusCategories {
		out[i] = DefaultStatus{NameKey: "status." + c, Category: c, Position: i + 1}
	}
	return out
}
