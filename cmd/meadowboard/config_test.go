package main

import (
	"log/slog"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/api"
	"github.com/meadowboard/server/internal/push"
	"github.com/meadowboard/server/internal/secrets"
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
			want: config{ListenAddr: ":8080", ControlPlaneURL: "postgres://cp", MigrateOnStart: true, RateLimits: api.RateLimits{Requests: 1200, Mutations: 300, Assistant: 10}, ReplayDays: 30},
		},
		{
			name: "everything set",
			env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_LISTEN_ADDR": "127.0.0.1:9000", "MB_MIGRATE_ON_START": "false",
				"MB_RATE_LIMIT_REQUESTS": "600", "MB_RATE_LIMIT_MUTATIONS": "0", "MB_RATE_LIMIT_ASSISTANT": "3", "MB_SYNC_REPLAY_DAYS": "7", "MB_METRICS_ADDR": "127.0.0.1:9090"},
			want: config{ListenAddr: "127.0.0.1:9000", ControlPlaneURL: "postgres://cp", MigrateOnStart: false, RateLimits: api.RateLimits{Requests: 600, Assistant: 3}, ReplayDays: 7, MetricsAddr: "127.0.0.1:9090"},
		},
		{
			name: "trusted proxies",
			env:  map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_TRUSTED_PROXIES": "10.0.0.0/8, 192.168.1.7,fd00::/8, 172.16.5.9/12"},
			want: config{ListenAddr: ":8080", ControlPlaneURL: "postgres://cp", MigrateOnStart: true, RateLimits: api.RateLimits{Requests: 1200, Mutations: 300, Assistant: 10}, ReplayDays: 30,
				TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("192.168.1.7/32"), netip.MustParsePrefix("fd00::/8"), netip.MustParsePrefix("172.16.0.0/12")}},
		},
		{name: "bad trusted proxy", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_TRUSTED_PROXIES": "10.0.0.0/8,proxy.local"}, wantErr: true},
		{name: "missing control plane", env: map[string]string{}, wantErr: true},
		{name: "bad rate limit", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_RATE_LIMIT_MUTATIONS": "-1"}, wantErr: true},
		{name: "replay window under a day", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_SYNC_REPLAY_DAYS": "0"}, wantErr: true},
		{name: "log level", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_LOG_LEVEL": "DEBUG"},
			want: config{ListenAddr: ":8080", ControlPlaneURL: "postgres://cp", MigrateOnStart: true, RateLimits: api.RateLimits{Requests: 1200, Mutations: 300, Assistant: 10}, ReplayDays: 30, LogLevel: slog.LevelDebug}},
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

func TestLoadConfig_SecretKeyAndModelProviders(t *testing.T) {
	key := secrets.NewKey()
	env := func(set map[string]string) func(string) string {
		return func(k string) string {
			if k == "MB_CONTROL_PLANE_URL" {
				return "postgres://cp"
			}
			return set[k]
		}
	}
	cfg, err := loadConfig(env(map[string]string{"MB_SECRET_KEY": key, "MB_MODEL_PROVIDER_ALLOW_HTTP": "true",
		"MB_MODEL_PROVIDER_ALLOWED_HOSTS": "api.openai.com, ollama.internal ,", "MB_OIDC_ALLOW_HTTP": "1",
		"MB_TRUSTED_APP_HOSTS": "triage, github-app"}))
	if err != nil || cfg.SecretKey == nil || !cfg.ModelProviders.AllowHTTP || !cfg.OIDCAllowHTTP ||
		!slices.Equal(cfg.TrustedAppHosts, []string{"triage", "github-app"}) ||
		!slices.Equal(cfg.ModelProviders.AllowedHosts, []string{"api.openai.com", "ollama.internal"}) {
		t.Fatalf("config = %+v, %v", cfg, err)
	}
	if cfg, err := loadConfig(env(nil)); err != nil || cfg.SecretKey != nil || cfg.ModelProviders.AllowHTTP || cfg.ModelProviders.AllowedHosts != nil || cfg.OIDCAllowHTTP || cfg.TrustedAppHosts != nil {
		t.Fatalf("defaults = %+v, %v", cfg, err)
	}
	tooShort := "c2VjcmV0"
	for name, getenv := range map[string]func(string) string{
		"bad key":       env(map[string]string{"MB_SECRET_KEY": tooShort}),
		"bad boolean":   env(map[string]string{"MB_MODEL_PROVIDER_ALLOW_HTTP": "sometimes"}),
		"bad host":      env(map[string]string{"MB_MODEL_PROVIDER_ALLOWED_HOSTS": "https://api.openai.com"}),
		"bad oidc http": env(map[string]string{"MB_OIDC_ALLOW_HTTP": "maybe"}),
		"bad app host":  env(map[string]string{"MB_TRUSTED_APP_HOSTS": "https://triage"}),
	} {
		_, err := loadConfig(getenv)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), "c2VjcmV0") {
			t.Errorf("%s: the error shows the key: %v", name, err)
		}
	}
}

func TestLoadConfig_Mail(t *testing.T) {
	env := func(set map[string]string) func(string) string {
		return func(k string) string {
			if k == "MB_CONTROL_PLANE_URL" {
				return "postgres://cp"
			}
			return set[k]
		}
	}
	password := "hunter2-" + "smtp"
	cfg, err := loadConfig(env(map[string]string{"MB_SMTP_URL": "smtp://mb:" + password + "@mail.example.org", "MB_MAIL_FROM": "no-reply@example.org"}))
	if err != nil || cfg.Mailer == nil {
		t.Fatalf("config = %+v, %v", cfg, err)
	}
	if cfg, err := loadConfig(env(nil)); err != nil || cfg.Mailer != nil {
		t.Fatalf("defaults = %+v, %v", cfg, err)
	}
	for name, getenv := range map[string]func(string) string{
		"no sender":  env(map[string]string{"MB_SMTP_URL": "smtp://mb:" + password + "@mail.example.org"}),
		"bad scheme": env(map[string]string{"MB_SMTP_URL": "http://mb:" + password + "@mail.example.org", "MB_MAIL_FROM": "no-reply@example.org"}),
	} {
		_, err := loadConfig(getenv)
		if err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), password) {
			t.Errorf("%s: the error shows the password: %v", name, err)
		}
	}
}

func TestLoadConfig_PublicURLAndWorkspaceURL(t *testing.T) {
	env := func(set map[string]string) func(string) string {
		return func(k string) string {
			if k == "MB_CONTROL_PLANE_URL" {
				return "postgres://cp"
			}
			return set[k]
		}
	}
	cfg, err := loadConfig(env(map[string]string{"MB_PUBLIC_URL": "https://tracker.example.org/", "MB_DEFAULT_WORKSPACE": "acme"}))
	if err != nil {
		t.Fatal(err)
	}
	if u := cfg.workspaceURL("acme"); u == nil || u.String() != "https://tracker.example.org/" {
		t.Fatalf("default workspace URL = %v", u)
	}
	if u := cfg.workspaceURL("other"); u != nil {
		t.Fatalf("another workspace's URL = %v", u)
	}
	cfg, err = loadConfig(env(map[string]string{"MB_BASE_DOMAIN": "example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if u := cfg.workspaceURL("acme"); u == nil || u.String() != "https://acme.example.com/" {
		t.Fatalf("workspace URL = %v", u)
	}
	if cfg, err := loadConfig(env(nil)); err != nil || cfg.PublicURL != nil || cfg.workspaceURL("acme") != nil {
		t.Fatalf("defaults = %+v, %v", cfg, err)
	}
	for _, bad := range []string{"tracker.example.org", "ftp://tracker.example.org", "https://user:pw@tracker.example.org", "https://tracker.example.org/?a=b"} {
		if _, err := loadConfig(env(map[string]string{"MB_PUBLIC_URL": bad})); err == nil {
			t.Errorf("MB_PUBLIC_URL=%s accepted", bad)
		}
	}
}

func TestLoadConfig_OIDCProviders(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			return map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_OIDC_PROVIDERS": v}[k]
		}
	}
	cfg, err := loadConfig(env(`[{"name":" Company SSO ","issuer":"https://sso.example.com/realms/a","client_id":"mb","client_secret":"s"},
		{"name":"Dev","issuer":"http://localhost:8081","client_id":"mb"}]`))
	want := []oidcProviderConfig{{Name: "Company SSO", Issuer: "https://sso.example.com/realms/a", ClientID: "mb", ClientSecret: "s"},
		{Name: "Dev", Issuer: "http://localhost:8081", ClientID: "mb"}}
	if err != nil || !reflect.DeepEqual(cfg.OIDCProviders, want) {
		t.Fatalf("providers = %+v, %v", cfg.OIDCProviders, err)
	}
	for _, bad := range []string{
		`{}`, `[{"name":"A","issuer":"https://a","client_id":"x","secret":"s"}]`, `[{"name":"","issuer":"https://a","client_id":"x"}]`,
		`[{"name":"A","issuer":"ftp://a","client_id":"x"}]`, `[{"name":"A","issuer":"https://a"}]`,
		`[{"name":"A","issuer":"https://a","client_id":"x"},{"name":"B","issuer":"https://a","client_id":"y"}]`,
	} {
		if _, err := loadConfig(env(bad)); err == nil || strings.Contains(err.Error(), `"s"`) {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}
