package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/meadowboard/server/internal/api"
	"github.com/meadowboard/server/internal/mail"
	"github.com/meadowboard/server/internal/push"
	"github.com/meadowboard/server/internal/secrets"
)

// config holds the server settings described in specs/operations.md.
type config struct {
	ListenAddr       string
	ControlPlaneURL  string
	MigrateOnStart   bool
	BaseDomain       string
	DefaultWorkspace string
	RateLimits       api.RateLimits
	ReplayDays       int
	TrustedProxies   []netip.Prefix
	LogLevel         slog.Level
	MetricsAddr      string
	VAPID            *push.VAPID  // nil when Web Push is not configured
	SecretKey        *secrets.Key // nil when MB_SECRET_KEY is not set
	ModelProviders   api.ModelProviderPolicy
	Mailer           *mail.SMTP // nil when MB_SMTP_URL is not set
	PublicURL        *url.URL   // nil when MB_PUBLIC_URL is not set
	OIDCProviders    []oidcProviderConfig
	OIDCAllowHTTP    bool     // MB_OIDC_ALLOW_HTTP
	TrustedAppHosts  []string // MB_TRUSTED_APP_HOSTS
	// WebClient is the built web client to serve; nil serves the API
	// only. It is not read from the environment: runServe sets it to the
	// client embedded in the binary.
	WebClient fs.FS
}

// oidcProviderConfig is one entry of MB_OIDC_PROVIDERS.
type oidcProviderConfig struct {
	Name         string `json:"name"`
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// parseOIDCProviders reads MB_OIDC_PROVIDERS: a JSON array of providers.
func parseOIDCProviders(v string) ([]oidcProviderConfig, error) {
	dec := json.NewDecoder(strings.NewReader(v))
	dec.DisallowUnknownFields()
	var list []oidcProviderConfig
	if err := dec.Decode(&list); err != nil {
		return nil, errors.New("not a JSON array of providers with name, issuer, client_id and client_secret")
	}
	seen := map[string]bool{}
	for i, p := range list {
		u, err := url.Parse(p.Issuer)
		switch {
		case utf8.RuneCountInString(strings.TrimSpace(p.Name)) == 0 || utf8.RuneCountInString(p.Name) > 100:
			return nil, fmt.Errorf("provider %d: name must have 1 to 100 characters", i)
		case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "":
			return nil, fmt.Errorf("provider %d: issuer %q is not an http or https URL", i, p.Issuer)
		case p.ClientID == "":
			return nil, fmt.Errorf("provider %d: client_id is required", i)
		case seen[p.Issuer]:
			return nil, fmt.Errorf("provider %d: issuer %q is listed twice", i, p.Issuer)
		}
		seen[p.Issuer] = true
		list[i].Name = strings.TrimSpace(p.Name)
	}
	return list, nil
}

// workspaceURL returns the URL people open for a workspace, or nil when
// it isn't known: https://<slug>.<MB_BASE_DOMAIN>/, or MB_PUBLIC_URL for
// the default workspace.
func (c config) workspaceURL(slug string) *url.URL {
	switch {
	case c.BaseDomain != "":
		return &url.URL{Scheme: "https", Host: slug + "." + c.BaseDomain, Path: "/"}
	case c.PublicURL != nil && slug == c.DefaultWorkspace:
		u := *c.PublicURL
		return &u
	}
	return nil
}

func loadConfig(getenv func(string) string) (config, error) {
	cfg := config{
		ListenAddr:       getenv("MB_LISTEN_ADDR"),
		ControlPlaneURL:  getenv("MB_CONTROL_PLANE_URL"),
		MigrateOnStart:   true,
		BaseDomain:       getenv("MB_BASE_DOMAIN"),
		DefaultWorkspace: getenv("MB_DEFAULT_WORKSPACE"),
		MetricsAddr:      getenv("MB_METRICS_ADDR"),
		RateLimits:       api.RateLimits{Requests: 1200, Mutations: 300, Assistant: 10},
		ReplayDays:       30,
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8080"
	}
	if cfg.ControlPlaneURL == "" {
		return config{}, errors.New("MB_CONTROL_PLANE_URL is required")
	}
	if v := getenv("MB_MIGRATE_ON_START"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return config{}, fmt.Errorf("MB_MIGRATE_ON_START: %q is not a boolean", v)
		}
		cfg.MigrateOnStart = b
	}
	for _, l := range []struct {
		env string
		to  *int
	}{{"MB_RATE_LIMIT_REQUESTS", &cfg.RateLimits.Requests}, {"MB_RATE_LIMIT_MUTATIONS", &cfg.RateLimits.Mutations},
		{"MB_RATE_LIMIT_ASSISTANT", &cfg.RateLimits.Assistant}} {
		if v := getenv(l.env); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return config{}, fmt.Errorf("%s: %q is not a whole number of zero or more", l.env, v)
			}
			*l.to = n
		}
	}
	if v := getenv("MB_SYNC_REPLAY_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return config{}, fmt.Errorf("MB_SYNC_REPLAY_DAYS: %q is not a whole number of at least 1", v)
		}
		cfg.ReplayDays = n
	}
	if v := getenv("MB_TRUSTED_PROXIES"); v != "" {
		for _, f := range strings.Split(v, ",") {
			f = strings.TrimSpace(f)
			p, err := netip.ParsePrefix(f)
			if err != nil {
				a, aerr := netip.ParseAddr(f)
				if aerr != nil {
					return config{}, fmt.Errorf("MB_TRUSTED_PROXIES: %q is not an IP address or CIDR range", f)
				}
				p = netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen())
			}
			cfg.TrustedProxies = append(cfg.TrustedProxies, p.Masked())
		}
	}
	if v := getenv("MB_LOG_LEVEL"); v != "" {
		switch strings.ToLower(v) {
		case "debug":
			cfg.LogLevel = slog.LevelDebug
		case "info":
			cfg.LogLevel = slog.LevelInfo
		case "warn":
			cfg.LogLevel = slog.LevelWarn
		case "error":
			cfg.LogLevel = slog.LevelError
		default:
			return config{}, fmt.Errorf("MB_LOG_LEVEL: %q is not debug, info, warn or error", v)
		}
	}
	key, subject := getenv("MB_VAPID_PRIVATE_KEY"), getenv("MB_VAPID_SUBJECT")
	switch {
	case key != "" && subject == "":
		return config{}, errors.New("MB_VAPID_SUBJECT is required with MB_VAPID_PRIVATE_KEY")
	case key == "" && subject != "":
		return config{}, errors.New("MB_VAPID_SUBJECT is set without MB_VAPID_PRIVATE_KEY")
	case key != "":
		v, err := push.ParseVAPID(key, subject)
		if err != nil {
			// The error never contains the key.
			return config{}, fmt.Errorf("MB_VAPID_PRIVATE_KEY, MB_VAPID_SUBJECT: %w", err)
		}
		cfg.VAPID = v
	}
	if v := getenv("MB_SECRET_KEY"); v != "" {
		k, err := secrets.ParseKey(v)
		if err != nil {
			// The error never contains the key.
			return config{}, fmt.Errorf("MB_SECRET_KEY: %w", err)
		}
		cfg.SecretKey = k
	}
	if v := getenv("MB_MODEL_PROVIDER_ALLOW_HTTP"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return config{}, fmt.Errorf("MB_MODEL_PROVIDER_ALLOW_HTTP: %q is not a boolean", v)
		}
		cfg.ModelProviders.AllowHTTP = b
	}
	if v := getenv("MB_OIDC_ALLOW_HTTP"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return config{}, fmt.Errorf("MB_OIDC_ALLOW_HTTP: %q is not a boolean", v)
		}
		cfg.OIDCAllowHTTP = b
	}
	for h := range strings.SplitSeq(getenv("MB_MODEL_PROVIDER_ALLOWED_HOSTS"), ",") {
		if h = strings.TrimSpace(h); h != "" {
			if strings.ContainsAny(h, "/:@ ") {
				return config{}, fmt.Errorf("MB_MODEL_PROVIDER_ALLOWED_HOSTS: %q is not a host name", h)
			}
			cfg.ModelProviders.AllowedHosts = append(cfg.ModelProviders.AllowedHosts, h)
		}
	}
	for h := range strings.SplitSeq(getenv("MB_TRUSTED_APP_HOSTS"), ",") {
		if h = strings.TrimSpace(h); h != "" {
			if strings.ContainsAny(h, "/:@ ") {
				return config{}, fmt.Errorf("MB_TRUSTED_APP_HOSTS: %q is not a host name", h)
			}
			cfg.TrustedAppHosts = append(cfg.TrustedAppHosts, h)
		}
	}
	smtpURL, from := getenv("MB_SMTP_URL"), getenv("MB_MAIL_FROM")
	switch {
	case smtpURL != "" && from == "":
		return config{}, errors.New("MB_MAIL_FROM is required with MB_SMTP_URL")
	case smtpURL != "":
		m, err := mail.NewSMTP(smtpURL, from)
		if err != nil {
			// The error never contains the password.
			return config{}, fmt.Errorf("MB_SMTP_URL, MB_MAIL_FROM: %w", err)
		}
		cfg.Mailer = m
	}
	if v := getenv("MB_PUBLIC_URL"); v != "" {
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return config{}, fmt.Errorf("MB_PUBLIC_URL: %q is not an http or https URL", v)
		}
		cfg.PublicURL = u
	}
	if v := getenv("MB_OIDC_PROVIDERS"); v != "" {
		list, err := parseOIDCProviders(v)
		if err != nil {
			// The error never contains a client secret.
			return config{}, fmt.Errorf("MB_OIDC_PROVIDERS: %w", err)
		}
		cfg.OIDCProviders = list
	}
	return cfg, nil
}
