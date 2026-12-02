package tenancy

import (
	"context"
	"errors"
	"testing"
)

func TestEnvDSNResolver(t *testing.T) {
	env := map[string]string{"MB_WS_ACME": "postgres://acme"}
	r := EnvDSNResolver{Getenv: func(k string) string { return env[k] }}

	tests := []struct {
		ref     string
		want    string
		wantErr bool
		unknown bool
	}{
		{ref: "env:MB_WS_ACME", want: "postgres://acme"},
		{ref: "env:MB_WS_MISSING", wantErr: true},
		{ref: "env:", wantErr: true, unknown: true},
		{ref: "vault:secret/acme", wantErr: true, unknown: true},
		{ref: "postgres://inline", wantErr: true, unknown: true},
	}
	for _, tt := range tests {
		t.Run(tt.ref, func(t *testing.T) {
			got, err := r.Resolve(context.Background(), tt.ref)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.unknown != errors.Is(err, ErrUnknownDSNRef) {
				t.Fatalf("err = %v, want ErrUnknownDSNRef = %v", err, tt.unknown)
			}
			if got != tt.want {
				t.Fatalf("dsn = %q, want %q", got, tt.want)
			}
		})
	}
}
