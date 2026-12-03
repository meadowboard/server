package main

import (
	"testing"

	"github.com/meadowboard/server/internal/api"
)

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    config
		wantErr bool
	}{
		{
			name: "defaults",
			env:  map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp"},
			want: config{ListenAddr: ":8080", ControlPlaneURL: "postgres://cp", MigrateOnStart: true, RateLimits: api.RateLimits{Requests: 1200, Mutations: 300}, ReplayDays: 30},
		},
		{
			name: "everything set",
			env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_LISTEN_ADDR": "127.0.0.1:9000", "MB_MIGRATE_ON_START": "false",
				"MB_RATE_LIMIT_REQUESTS": "600", "MB_RATE_LIMIT_MUTATIONS": "0", "MB_SYNC_REPLAY_DAYS": "7"},
			want: config{ListenAddr: "127.0.0.1:9000", ControlPlaneURL: "postgres://cp", MigrateOnStart: false, RateLimits: api.RateLimits{Requests: 600}, ReplayDays: 7},
		},
		{name: "missing control plane", env: map[string]string{}, wantErr: true},
		{name: "bad rate limit", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_RATE_LIMIT_MUTATIONS": "-1"}, wantErr: true},
		{name: "replay window under a day", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_SYNC_REPLAY_DAYS": "0"}, wantErr: true},
		{name: "bad boolean", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_MIGRATE_ON_START": "maybe"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadConfig(func(k string) string { return tt.env[k] })
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("config = %+v, want %+v", got, tt.want)
			}
		})
	}
}
