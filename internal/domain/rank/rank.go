// Package rank computes item ranks: fractional-index keys that order items
// within a project when compared byte by byte (specs/data-model.md).
//
// A key is an integer part followed by an optional fraction, all in the
// base-62 digits 0-9, A-Z, a-z. The integer part's first character encodes
// its length: 'a' to 'z' start integers of 2 to 27 characters, 'A' to 'Z'
// start (smaller) integers of 27 to 2 characters. Appending after the last
// key increments the integer, so keys stay short however many items are
// appended. Inserting between two keys extends the fraction. A fraction never
// ends in '0', so there is always room for another key before any key.
package rank

import (
	"errors"
	"fmt"
	"strings"
)

const digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// First is the key of the first item in an empty project.
const First = "a0"

// smallestInteger is the lowest integer part. It is not a valid key on its
// own, because no key could come before it.
var smallestInteger = "A" + strings.Repeat("0", 26)

var (
	// ErrInvalidKey means a key is not in the rank format.
	ErrInvalidKey = errors.New("rank: invalid key")
	// ErrOrder means the lower bound is not below the upper bound.
	ErrOrder = errors.New("rank: lower bound must sort before upper bound")
	// ErrExhausted means there is no key in the requested direction.
	ErrExhausted = errors.New("rank: key space exhausted")
)

// Validate reports whether key is a valid rank key.
func Validate(key string) error {
	if key == "" || key == smallestInteger {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	for i := 0; i < len(key); i++ {
		if strings.IndexByte(digits, key[i]) < 0 {
			return fmt.Errorf("%w: %q", ErrInvalidKey, key)
		}
	}
	n, ok := integerLength(key[0])
	if !ok || len(key) < n {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	if strings.HasSuffix(key[n:], "0") {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	return nil
}

// Between returns a key that sorts after a and before b. An empty a means no
// lower bound and an empty b no upper bound, so Between("", "") is First and
// Between(last, "") appends.
func Between(a, b string) (string, error) {
	for _, k := range []string{a, b} {
		if k != "" {
			if err := Validate(k); err != nil {
				return "", err
			}
		}
	}
	if a != "" && b != "" && a >= b {
		return "", fmt.Errorf("%w: %q, %q", ErrOrder, a, b)
	}
	switch {
	case a == "" && b == "":
		return First, nil
	case a == "":
		ib := integerPart(b)
		if ib == smallestInteger {
			return ib + midpoint("", b[len(ib):], true), nil
		}
		if ib != b {
			return ib, nil
		}
		prev, err := decrement(ib)
		if err != nil {
			return "", err
		}
		if prev == smallestInteger {
			return prev + midpoint("", "", false), nil
		}
		return prev, nil
	case b == "":
		ia := integerPart(a)
		if next, err := increment(ia); err == nil {
			return next, nil
		}
		return ia + midpoint(a[len(ia):], "", false), nil
	}
	ia, ib := integerPart(a), integerPart(b)
	if ia == ib {
		return ia + midpoint(a[len(ia):], b[len(ib):], true), nil
	}
	next, err := increment(ia)
	if err != nil {
		return "", err
	}
	if next < b {
		return next, nil
	}
	return ia + midpoint(a[len(ia):], "", false), nil
}

func integerLength(head byte) (int, bool) {
	switch {
	case head >= 'a' && head <= 'z':
		return int(head-'a') + 2, true
	case head >= 'A' && head <= 'Z':
		return int('Z'-head) + 2, true
	}
	return 0, false
}

// integerPart returns the integer part of a validated key.
func integerPart(key string) string {
	n, _ := integerLength(key[0])
	return key[:n]
}

// midpoint returns a fraction between fractions a and b. When bounded is
// false, b is ignored and there is no upper bound. a < b and neither ends in
// '0'.
func midpoint(a, b string, bounded bool) string {
	if bounded {
		n := 0
		for n < len(b) && digitAt(a, n, '0') == b[n] {
			n++
		}
		if n > 0 {
			rest := ""
			if n < len(a) {
				rest = a[n:]
			}
			return b[:n] + midpoint(rest, b[n:], true)
		}
	}
	da := 0
	if a != "" {
		da = strings.IndexByte(digits, a[0])
	}
	db := len(digits)
	if bounded {
		db = strings.IndexByte(digits, b[0])
	}
	if db-da > 1 {
		return string(digits[(da+db+1)/2])
	}
	if bounded && len(b) > 1 {
		return b[:1]
	}
	rest := ""
	if len(a) > 1 {
		rest = a[1:]
	}
	return string(digits[da]) + midpoint(rest, "", false)
}

func digitAt(s string, i int, fallback byte) byte {
	if i < len(s) {
		return s[i]
	}
	return fallback
}

func increment(integer string) (string, error) {
	head, ds := integer[0], []byte(integer[1:])
	for i := len(ds) - 1; i >= 0; i-- {
		d := strings.IndexByte(digits, ds[i]) + 1
		if d < len(digits) {
			ds[i] = digits[d]
			return string(head) + string(ds), nil
		}
		ds[i] = '0'
	}
	switch head {
	case 'Z':
		return "a0", nil
	case 'z':
		return "", ErrExhausted
	}
	head++
	if head > 'a' {
		ds = append(ds, '0')
	} else {
		ds = ds[:len(ds)-1]
	}
	return string(head) + string(ds), nil
}

func decrement(integer string) (string, error) {
	head, ds := integer[0], []byte(integer[1:])
	for i := len(ds) - 1; i >= 0; i-- {
		d := strings.IndexByte(digits, ds[i]) - 1
		if d >= 0 {
			ds[i] = digits[d]
			return string(head) + string(ds), nil
		}
		ds[i] = 'z'
	}
	switch head {
	case 'a':
		return "Zz", nil
	case 'A':
		return "", ErrExhausted
	}
	head--
	if head < 'Z' {
		ds = append(ds, 'z')
	} else {
		ds = ds[:len(ds)-1]
	}
	return string(head) + string(ds), nil
}
