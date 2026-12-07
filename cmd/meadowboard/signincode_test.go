package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/store/storetest"
)

func TestSignInCode_PrintsACodeThatSignsInOnce(t *testing.T) {
	ctx := context.Background()
	env := map[string]string{
		"MB_CONTROL_PLANE_URL": storetest.NewDatabase(t),
		"MB_WS_ACME":           storetest.NewDatabase(t),
	}
	getenv := func(k string) string { return env[k] }
	var out, errOut bytes.Buffer
	if code := runWorkspace([]string{"create", "--slug", "acme", "--db", "env:MB_WS_ACME", "--owner", "ada@example.org"},
		getenv, &out, &errOut); code != 0 {
		t.Fatalf("workspace create: exit code %d, stderr %q", code, errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := runSignInCode([]string{"--workspace", "acme", "--email", "Ada@Example.org"}, getenv, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, errOut.String())
	}
	printed := strings.TrimSpace(out.String())
	if len(printed) != 9 || printed[4] != '-' {
		t.Fatalf("stdout = %q, want a code like ABCD-EFGH", out.String())
	}
	if !strings.Contains(errOut.String(), "ada@example.org") || strings.Contains(errOut.String(), printed) {
		t.Errorf("stderr = %q: want the address and not the code", errOut.String())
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
	code := auth.NormalizeEmailCode(printed)
	now := time.Now()
	if ok, err := cp.UseEmailCode(ctx, "ada@example.org", ws.ID, auth.EmailCodeHash(code, "ada@example.org", ws.ID), now); err != nil || !ok {
		t.Fatalf("UseEmailCode = %v, %v; want the printed code to work", ok, err)
	}
	if ok, err := cp.UseEmailCode(ctx, "ada@example.org", ws.ID, auth.EmailCodeHash(code, "ada@example.org", ws.ID), now); err != nil || ok {
		t.Fatalf("second UseEmailCode = %v, %v; want the code used up", ok, err)
	}
}

func TestSignInCode_RefusesWhoIsNotAMember(t *testing.T) {
	env := map[string]string{
		"MB_CONTROL_PLANE_URL": storetest.NewDatabase(t),
		"MB_WS_ACME":           storetest.NewDatabase(t),
	}
	getenv := func(k string) string { return env[k] }
	var out, errOut bytes.Buffer
	if code := runWorkspace([]string{"create", "--slug", "acme", "--db", "env:MB_WS_ACME", "--owner", "ada@example.org"},
		getenv, &out, &errOut); code != 0 {
		t.Fatalf("workspace create: exit code %d, stderr %q", code, errOut.String())
	}
	for _, tc := range []struct {
		name, slug, email, want string
	}{
		{"unknown address", "acme", "eve@example.org", "not a member"},
		{"unknown workspace", "nope", "ada@example.org", "no active workspace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := runSignInCode([]string{"--workspace", tc.slug, "--email", tc.email}, getenv, &out, &errOut)
			if code != 1 || out.Len() != 0 || !strings.Contains(errOut.String(), tc.want) {
				t.Errorf("exit code %d, stdout %q, stderr %q; want 1, nothing, %q", code, out.String(), errOut.String(), tc.want)
			}
		})
	}
}

func TestSignInCode_RejectsBadArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"--workspace", "acme"}, {"--email", "ada@example.org"}, {"--workspace", "acme", "--email", "a@b", "x"}} {
		var out, errOut bytes.Buffer
		if code := runSignInCode(args, func(string) string { return "" }, &out, &errOut); code != 2 {
			t.Errorf("%v: exit code %d, want 2", args, code)
		}
	}
}
