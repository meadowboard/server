// Package appmanifest fetches and validates app manifests
// (specs/app-manifest.md, specs/apps.md).
package appmanifest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/netguard"
	"github.com/meadowboard/server/internal/spec"
)

// Limits from specs/apps.md.
const (
	MaxBytes     = 256 << 10
	FetchTimeout = 10 * time.Second
)

// ErrUnreachable means the manifest couldn't be fetched: a URL that isn't
// https, a private address, a timeout, a status other than 200 or a body
// over MaxBytes.
var ErrUnreachable = errors.New("appmanifest: manifest unreachable")

// InvalidError means the manifest doesn't validate. Detail names the first
// problem.
type InvalidError struct {
	Detail string
}

func (e *InvalidError) Error() string { return "appmanifest: invalid manifest: " + e.Detail }

// Manifest is what the server uses of a valid manifest. Raw is the
// manifest as fetched.
type Manifest struct {
	ID            string   `json:"id"`
	Version       string   `json:"version"`
	BaseURL       string   `json:"base_url"`
	Locales       []string `json:"locales"`
	Scopes        []string `json:"scopes"`
	Events        []string `json:"events"`
	MCPToolPrefix string   `json:"mcp_tool_prefix"`
	RedirectURIs  []string `json:"redirect_uris"`
	Webhook       *struct {
		URL string `json:"url"`
	} `json:"webhook"`
	MCPTools []struct {
		Name        string         `json:"name"`
		InputSchema map[string]any `json:"input_schema"`
		Endpoint    string         `json:"endpoint"`
	} `json:"mcp_tools"`
	Raw json.RawMessage `json:"-"`
}

// WebhookURL returns the absolute webhook URL, or "" when the manifest
// declares no webhook.
func (m Manifest) WebhookURL() string {
	if m.Webhook == nil {
		return ""
	}
	u, _ := Resolve(m.BaseURL, m.Webhook.URL)
	return u
}

// AbsoluteRedirectURIs returns the manifest's redirect URIs resolved
// against base_url, keeping only https URIs on the base_url host without
// user info or a fragment, as Parse requires them.
func (m Manifest) AbsoluteRedirectURIs() []string {
	base, err := url.Parse(m.BaseURL)
	if err != nil {
		return nil
	}
	var out []string
	for _, ref := range m.RedirectURIs {
		abs, err := Resolve(m.BaseURL, ref)
		if err != nil {
			continue
		}
		u, err := url.Parse(abs)
		if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, base.Host) || u.User != nil || u.Fragment != "" || strings.Contains(ref, "#") {
			continue
		}
		out = append(out, abs)
	}
	return out
}

// Resolve resolves a manifest URL, which may be relative, against the
// manifest's base_url.
func Resolve(baseURL, ref string) (string, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	r, err := url.Parse(ref)
	if err != nil {
		return "", err
	}
	return base.ResolveReference(r).String(), nil
}

// Fetcher fetches manifests. The zero value is ready to use and connects
// only to public addresses.
type Fetcher struct {
	// Client makes the requests; nil means netguard.Client with
	// FetchTimeout and TrustedHosts.
	Client *http.Client
	// TrustedHosts may be fetched from at private addresses
	// (MB_TRUSTED_APP_HOSTS).
	TrustedHosts []string
}

// Fetch returns the body of the manifest at rawURL.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, ErrUnreachable
	}
	c := f.Client
	if c == nil {
		c = netguard.Client(FetchTimeout, f.TrustedHosts...)
	}
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, ErrUnreachable
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrUnreachable, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
	if err != nil || len(body) > MaxBytes {
		return nil, ErrUnreachable
	}
	return body, nil
}

// Parse validates a manifest fetched from manifestURL against the
// AppManifest schema and the rules of specs/app-manifest.md.
func Parse(cat *spec.Catalog, raw []byte, manifestURL string) (Manifest, error) {
	if err := cat.ValidateAppManifest(raw); err != nil {
		var ae *spec.ArgsError
		if errors.As(err, &ae) {
			return Manifest{}, &InvalidError{Detail: ae.Field}
		}
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, &InvalidError{}
	}
	m.Raw = raw
	base, err := url.Parse(m.BaseURL)
	if err != nil || base.Scheme != "https" || base.Host == "" || base.User != nil {
		return Manifest{}, &InvalidError{Detail: "/base_url"}
	}
	if mu, err := url.Parse(manifestURL); err != nil || !strings.EqualFold(mu.Host, base.Host) {
		return Manifest{}, &InvalidError{Detail: "/base_url"}
	}
	if m.Webhook != nil {
		if u, err := url.Parse(m.WebhookURL()); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
			return Manifest{}, &InvalidError{Detail: "/webhook/url"}
		}
	}
	if len(m.AbsoluteRedirectURIs()) != len(m.RedirectURIs) {
		return Manifest{}, &InvalidError{Detail: "/redirect_uris"}
	}
	for i, t := range m.MCPTools {
		if typ, _ := t.InputSchema["type"].(string); typ != "object" {
			return Manifest{}, &InvalidError{Detail: fmt.Sprintf("/mcp_tools/%d/input_schema", i)}
		}
		if u, err := Resolve(m.BaseURL, t.Endpoint); err != nil || !strings.HasPrefix(u, "https://") {
			return Manifest{}, &InvalidError{Detail: fmt.Sprintf("/mcp_tools/%d/endpoint", i)}
		}
	}
	return m, nil
}
