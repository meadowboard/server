package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/push"
	"github.com/meadowboard/server/internal/secrets"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{name: "version prints the build version", args: []string{"version"}, wantCode: 0, wantStdout: "meadowboard dev\n"},
		{name: "no command prints usage", args: nil, wantCode: 2, wantStderr: "usage: meadowboard"},
		{name: "migrate needs the control-plane URL", args: []string{"migrate"}, wantCode: 2, wantStderr: "MB_CONTROL_PLANE_URL"},
		{name: "unknown command prints usage", args: []string{"nope"}, wantCode: 2, wantStderr: "unknown command \"nope\""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if tt.wantStdout != "" && stdout.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.wantStdout)
			}
			if tt.wantStderr != "" && !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestRun_VapidKeyPrintsAUsableKey(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"vapid-key"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr.String())
	}
	if _, err := push.ParseVAPID(strings.TrimSpace(stdout.String()), "mailto:ops@example.org"); err != nil {
		t.Fatalf("printed key %q: %v", stdout.String(), err)
	}
}

func TestRun_SecretKeyPrintsAUsableKey(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"secret-key"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr %q", code, stderr.String())
	}
	if _, err := secrets.ParseKey(strings.TrimSpace(stdout.String())); err != nil {
		t.Fatalf("printed key %q: %v", stdout.String(), err)
	}
}
