package domain

import "slices"

// ProjectStates are the states a project can be in (specs/data-model.md).
var ProjectStates = []string{"planned", "active", "paused", "completed", "cancelled"}

// IsProjectState reports whether s is one of ProjectStates.
func IsProjectState(s string) bool { return slices.Contains(ProjectStates, s) }

// EstimateScales are the ways a project can size its items
// (specs/data-model.md, Estimates).
var EstimateScales = []string{"points", "fibonacci", "tshirt", "hours"}

// IsEstimateScale reports whether s is one of EstimateScales.
func IsEstimateScale(s string) bool { return slices.Contains(EstimateScales, s) }

// fibonacci are the estimates the fibonacci scale allows.
var fibonacci = []int{0, 1, 2, 3, 5, 8, 13, 21, 34, 55, 89}

// EstimateFits reports whether estimate is a value of the scale: any of
// 0–1000 for points and hours, a Fibonacci number up to 89, or 1–6 for
// T-shirt sizes (XS, S, M, L, XL and XXL).
func EstimateFits(scale string, estimate int) bool {
	switch scale {
	case "fibonacci":
		return slices.Contains(fibonacci, estimate)
	case "tshirt":
		return estimate >= 1 && estimate <= 6
	default:
		return estimate >= 0 && estimate <= 1000
	}
}
