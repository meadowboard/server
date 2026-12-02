package store

import (
	"context"
	"strconv"
	"strings"
	"testing"
)

func TestStatusNames(t *testing.T) {
	db := workSchemaDB(t)
	tests := []struct {
		name          string
		nameKey, text any
		code          string
	}{
		{"custom name", nil, "Waiting for review", ""},
		{"default name", "status.done", nil, ""},
		{"both", "status.done", "Done", "23514"},
		{"neither", nil, nil, "23514"},
		{"empty custom name", nil, "", "23514"},
		{"custom name over 100 characters", nil, strings.Repeat("é", 101), "23514"},
		{"empty name key", "", nil, "23514"},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := db.pool.Exec(context.Background(), `INSERT INTO statuses (id, project_id, name_key, name, category, position, created_at, updated_at)
				VALUES ($1, $2, $3, $4, 'todo', 10, $5, $5)`, "0193a5e0-0000-7000-8000-0000000f06"+strconv.Itoa(10+i), projectA, tt.nameKey, tt.text, testTime)
			if got := pgCode(err); got != tt.code {
				t.Fatalf("error = %v (code %q), want code %q", err, got, tt.code)
			}
		})
	}
}

func TestLabels(t *testing.T) {
	db := workSchemaDB(t)
	insert := func(id, project, name, colour string) error {
		_, err := db.pool.Exec(context.Background(), `INSERT INTO labels (id, project_id, name, color_token, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $5)`, id, project, name, colour, testTime)
		return err
	}
	if err := insert("0193a5e0-0000-7000-8000-0000000f0701", projectA, "Bug", "red"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, project, label, colour, code string
	}{
		{"same name in another project", projectB, "Bug", "red", ""},
		{"same name in another case", projectA, "bUG", "blue", "23505"},
		{"colour outside the token set", projectA, "Docs", "magenta", "23514"},
		{"name over 50 characters", projectA, strings.Repeat("x", 51), "gray", "23514"},
		{"empty name", projectA, "", "gray", "23514"},
		{"a valid label", projectA, "Feature", "teal", ""},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := insert("0193a5e0-0000-7000-8000-0000000f07"+strconv.Itoa(10+i), tt.project, tt.label, tt.colour)
			if got := pgCode(err); got != tt.code {
				t.Fatalf("error = %v (code %q), want code %q", err, got, tt.code)
			}
		})
	}
}
