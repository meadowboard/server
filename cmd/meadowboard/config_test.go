package main

import (
	"log/slog"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/api"
	"github.com/meadowboard/server/internal/push"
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
				"MB_RATE_LIMIT_REQUESTS": "600", "MB_RATE_LIMIT_MUTATIONS": "0", "MB_SYNC_REPLAY_DAYS": "7", "MB_METRICS_ADDR": "127.0.0.1:9090"},
			want: config{ListenAddr: "127.0.0.1:9000", ControlPlaneURL: "postgres://cp", MigrateOnStart: false, RateLimits: api.RateLimits{Requests: 600}, ReplayDays: 7, MetricsAddr: "127.0.0.1:9090"},
		},
		{
			name: "trusted proxies",
			env:  map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_TRUSTED_PROXIES": "10.0.0.0/8, 192.168.1.7,fd00::/8, 172.16.5.9/12"},
			want: config{ListenAddr: ":8080", ControlPlaneURL: "postgres://cp", MigrateOnStart: true, RateLimits: api.RateLimits{Requests: 1200, Mutations: 300}, ReplayDays: 30,
				TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.168.1.7/32"), netip.MustParsePrefix("fd00::/8"), netip.MustParsePrefix("172.16.0.0/12")}},
		},
		{name: "bad trusted proxy", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_TRUSTED_PROXIES": "10.0.0.0/8,proxy.local"}, wantErr: true},
		{name: "missing control plane", env: map[string]string{}, wantErr: true},
		{name: "bad rate limit", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_RATE_LIMIT_MUTATIONS": "-1"}, wantErr: true},
		{name: "replay window under a day", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_SYNC_REPLAY_DAYS": "0"}, wantErr: true},
		{name: "log level", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_LOG_LEVEL": "DEBUG"},
			want: config{ListenAddr: ":8080", ControlPlaneURL: "postgres://cp", MigrateOnStart: true, RateLimits: api.RateLimits{Requests: 1200, Mutations: 300}, ReplayDays: 30, LogLevel: slog.LevelDebug}},
		{name: "bad log level", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_LOG_LEVEL": "loud"}, wantErr: true},
		{name: "bad boolean", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_MIGRATE_ON_START": "maybe"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadConfig(func(k string) string { return tt.env[k] })
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("config = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadConfig_VAPID(t *testing.T) {
	key, err := push.NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	env := func(set map[string]string) func(string) string {
		return func(k string) string {
			if k == "MB_CONTROL_PLANE_URL" {
				return "postgres://cp"
			}
			return set[k]
		}
	}
	cfg, err := loadConfig(env(map[string]string{"MB_VAPID_PRIVATE_KEY": key, "MB_VAPID_SUBJECT": "mailto:ops@example.org"}))
	if err != nil || cfg.VAPID == nil || cfg.VAPID.Subject != "mailto:ops@example.org" {
		t.Fatalf("config = %+v, %v", cfg, err)
	}
	for name, getenv := range map[string]func(string) string{
		"key without subject": env(map[string]string{"MB_VAPID_PRIVATE_KEY": key}),
		"subject without key": env(map[string]string{"MB_VAPID_SUBJECT": "mailto:ops@example.org"}),
		"bad key":             env(map[string]string{"MB_VAPID_PRIVATE_KEY": "c2VjcmV0", "MB_VAPID_SUBJECT": "mailto:ops@example.org"}),
	} {
		_, err := loadConfig(getenv)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "c2VjcmV0") || strings.Contains(err.Error(), key) {
			t.Errorf("%s: the error shows the key: %v", name, err)
		}
	}
}
