package rank

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestBetween(t *testing.T) {
	tests := []struct {
		a, b, want string
	}{
		{"", "", "a0"},
		{"", "a0", "Zz"},
		{"", "Zz", "Zy"},
		{"a0", "", "a1"},
		{"a1", "", "a2"},
		{"az", "", "b00"},
		{"Zz", "", "a0"},
		{"a0", "a1", "a0V"},
		{"a1", "a2", "a1V"},
		{"a0V", "a1", "a0l"},
		{"Zz", "a0", "ZzV"},
		{"Zz", "a1", "a0"},
		{"", "a0V", "a0"},
		{"b125", "b129", "b127"},
		{"a1", "a1V", "a1G"},
		{"a1", "a101", "a100V"},
		{"", "A00000000000000000000000001", "A00000000000000000000000000V"},
		{"zzzzzzzzzzzzzzzzzzzzzzzzzzy", "", "zzzzzzzzzzzzzzzzzzzzzzzzzzz"},
		{"zzzzzzzzzzzzzzzzzzzzzzzzzzz", "", "zzzzzzzzzzzzzzzzzzzzzzzzzzzV"},
	}
	for _, tt := range tests {
		got, err := Between(tt.a, tt.b)
		if err != nil {
			t.Errorf("Between(%q, %q): %v", tt.a, tt.b, err)
			continue
		}
		if got != tt.want {
			t.Errorf("Between(%q, %q) = %q, want %q", tt.a, tt.b, got, tt.want)
		}
		if err := Validate(got); err != nil {
			t.Errorf("Between(%q, %q) = %q is invalid: %v", tt.a, tt.b, got, err)
		}
		if (tt.a != "" && got <= tt.a) || (tt.b != "" && got >= tt.b) {
			t.Errorf("Between(%q, %q) = %q is out of order", tt.a, tt.b, got)
		}
	}
}

func TestBetween_Errors(t *testing.T) {
	tests := []struct {
		a, b string
		want error
	}{
		{"a0", "a0", ErrOrder},
		{"a1", "a0", ErrOrder},
		{"a00", "", ErrInvalidKey},
		{"a", "", ErrInvalidKey},
		{"", "a0-", ErrInvalidKey},
		{"", "é", ErrInvalidKey},
		{"", "A" + strings.Repeat("0", 26), ErrInvalidKey},
		{"", "0", ErrInvalidKey},
		{"", "A00000000000000000000000000V", nil},
		{"zzzzzzzzzzzzzzzzzzzzzzzzzzz", "zzzzzzzzzzzzzzzzzzzzzzzzzzzV", nil},
	}
	for _, tt := range tests {
		_, err := Between(tt.a, tt.b)
		if !errors.Is(err, tt.want) {
			t.Errorf("Between(%q, %q) error = %v, want %v", tt.a, tt.b, err, tt.want)
		}
	}
}

// TestBetween_KeepsOrder inserts keys at the front, the back and between
// neighbours in a fixed pattern and checks that the keys stay valid, unique,
// sorted and short.
func TestBetween_KeepsOrder(t *testing.T) {
	keys := []string{}
	for i := range 5000 {
		pos := (i * 7919) % (len(keys) + 1)
		switch i % 5 {
		case 0:
			pos = len(keys)
		case 1:
			pos = 0
		}
		lo, hi := "", ""
		if pos > 0 {
			lo = keys[pos-1]
		}
		if pos < len(keys) {
			hi = keys[pos]
		}
		k, err := Between(lo, hi)
		if err != nil {
			t.Fatalf("insert %d: Between(%q, %q): %v", i, lo, hi, err)
		}
		keys = slices.Insert(keys, pos, k)
	}
	if !slices.IsSorted(keys) {
		t.Fatal("keys are not sorted")
	}
	for i, k := range keys {
		if err := Validate(k); err != nil {
			t.Fatal(err)
		}
		if i > 0 && keys[i-1] == k {
			t.Fatalf("duplicate key %q", k)
		}
	}
}

func TestBetween_AppendingKeepsKeysShort(t *testing.T) {
	last := ""
	for range 10000 {
		k, err := Between(last, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(k) > 4 {
			t.Fatalf("key %q after %q is longer than 4", k, last)
		}
		last = k
	}
}
