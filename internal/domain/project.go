package domain

import "slices"

// ProjectStates are the states a project can be in (specs/data-model.md).
var ProjectStates = []string{"planned", "active", "paused", "completed", "cancelled"}

// IsProjectState reports whether s is one of ProjectStates.
func IsProjectState(s string) bool { return slices.Contains(ProjectStates, s) }
