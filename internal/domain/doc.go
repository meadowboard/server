// Package domain holds Meadowboard's pure domain logic: given the current
// state, the arguments of a mutation and the acting actor, it returns the new
// state and the events to record, or a typed rejection.
//
// The package performs no I/O. It never touches SQL, HTTP, the wall clock or
// a random source; callers inject those. The lint configuration enforces this.
package domain
