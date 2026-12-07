package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/store/storetest"
)

func TestWorkspaceCreate_CreatesTheWorkspaceAndItsOwner(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{
		"MB_CONTROL_PLANE_URL": storetest.NewDatabase(t),
		"MB_WS_ACME":           storetest.NewDatabase(t),
	}
	getenv := func(k string) string { return env[k] }
	create := func(extra ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		args := append([]string{"create", "--slug", "acme", "--name", "Acme", "--db", "env:MB_WS_ACME",
			"--owner", "Ada@example.org"}, extra...)
		code := runWorkspace(args, getenv, &stdout, &stderr)
		return code, stdout.String(), stderr.String()
	}

	code, stdout, stderr := create()
	if code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr)
	}
	if !strings.HasPrefix(stdout, "created workspace acme (") || !strings.HasSuffix(stdout, "added its owner\n") {
		t.Errorf("stdout = %q", stdout)
	}

	cp, err := store.Open(ctx, env["MB_CONTROL_PLANE_URL"])
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer cp.Close()
	ws, err := cp.GetWorkspaceBySlug(ctx, "acme")
	if err != nil {
		t.Fatalf("GetWorkspaceBySlug: %v", err)
	}
	if ws.DSNRef != "env:MB_WS_ACME" || ws.Status != "active" {
		t.Errorf("workspace = %+v", ws)
	}
	acc, err := cp.GetAccountByEmail(ctx, "ada@example.org")
	if err != nil {
		t.Fatalf("GetAccountByEmail: %v", err)
	}
	if role, err := cp.GetMemberRole(ctx, ws.ID, acc.ID); err != nil || role != "owner" {
		t.Fatalf("GetMemberRole = %q, %v; want owner", role, err)
	}
	wdb, err := store.Open(ctx, env["MB_WS_ACME"])
	if err != nil {
		t.Fatalf("Open workspace: %v", err)
	}
	defer wdb.Close()
	if err := wdb.CheckSchema(ctx, store.WorkspaceMigrations); err != nil {
		t.Fatalf("workspace not migrated: %v", err)
	}
	pending, err := wdb.PendingMemberChanges(ctx, 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("PendingMemberChanges = %v, %v; want none left", pending, err)
	}

	// Without --if-missing an existing workspace is an error.
	if code, _, stderr := create(); code != 1 || !strings.Contains(stderr, "--if-missing") {
		t.Errorf("second create: exit code %d, stderr %q", code, stderr)
	}
	// With it, nothing changes and the command succeeds.
	code, stdout, stderr = create("--if-missing")
	if code != 0 {
		t.Fatalf("create --if-missing: exit code %d, stderr %q", code, stderr)
	}
	if !strings.HasPrefix(stdout, "workspace exists acme ("+ws.ID+")") || !strings.Contains(stdout, "owner is a member already") {
		t.Errorf("stdout = %q", stdout)
	}
}

func TestWorkspaceCreate_RejectsBadArguments(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no subcommand", nil, "usage: meadowboard workspace create"},
		{"unknown subcommand", []string{"delete"}, "usage: meadowboard workspace create"},
		{"slug with capitals", []string{"create", "--slug", "Acme", "--db", "env:X", "--owner", "a@example.org"}, "slug"},
		{"slug ending in a hyphen", []string{"create", "--slug", "acme-", "--db", "env:X", "--owner", "a@example.org"}, "slug"},
		{"database not from the environment", []string{"create", "--slug", "acme", "--db", "postgres://x", "--owner", "a@example.org"}, "env:<VARIABLE>"},
		{"owner not an address", []string{"create", "--slug", "acme", "--db", "env:X", "--owner", "Ada <a@example.org>"}, "not an email address"},
		{"no control plane", []string{"create", "--slug", "acme", "--db", "env:X", "--owner", "a@example.org"}, "MB_CONTROL_PLANE_URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runWorkspace(tt.args, func(string) string { return "" }, &stdout, &stderr); code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.want)
			}
		})
	}
}
