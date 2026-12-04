package domain

import "slices"

// ProjectFeatures are the optional parts of a project that clients show
// (specs/data-model.md).
var ProjectFeatures = []string{"cycles", "estimates", "releases"}

// NormalizeProjectFeatures sorts a project's features. ok is false when one
// is unknown or repeated.
func NormalizeProjectFeatures(f []string) (out []string, ok bool) {
	out = append([]string{}, f...)
	slices.Sort(out)
	for i, x := range out {
		if !slices.Contains(ProjectFeatures, x) || (i > 0 && out[i-1] == x) {
			return nil, false
		}
	}
	return out, true
}
