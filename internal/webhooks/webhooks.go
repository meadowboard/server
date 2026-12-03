// Package webhooks signs and sends app webhooks (specs/webhooks.md).
package webhooks

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/netguard"
)

// SecretPrefix starts every signing secret.
const SecretPrefix = "whsec_"

// Timeout is how long a receiver has to answer.
const Timeout = 10 * time.Second

// NewSecret returns a new signing secret: whsec_ and 32 random bytes in
// standard base64.
func NewSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return SecretPrefix + base64.StdEncoding.EncodeToString(b)
}

// SecretPurpose binds a sealed signing secret to its workspace and app.
func SecretPurpose(workspaceID, appID string) string {
	return "app-signing:" + workspaceID + ":" + appID
}

// Sign returns the webhook-signature header for a request: one v1
// signature per secret, separated by spaces.
func Sign(secrets []string, id string, timestamp int64, body []byte) (string, error) {
	sigs := make([]string, 0, len(secrets))
	for _, s := range secrets {
		key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, SecretPrefix))
		if err != nil {
			return "", errors.New("webhooks: malformed signing secret")
		}
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(id + "." + strconv.FormatInt(timestamp, 10) + "."))
		mac.Write(body)
		sigs = append(sigs, "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	}
	return strings.Join(sigs, " "), nil
}

// Request is one signed POST to an app.
type Request struct {
	URL     string
	ID      string // webhook-id
	Body    []byte
	Secrets []string // the current secret, then the previous one if valid
	Header  http.Header
	At      time.Time
}

// Response is what the receiver answered. Status is 0 when there was no
// answer.
type Response struct {
	Status     int
	RetryAfter time.Duration // from Retry-After on 429 and 503, else 0
}

// OK reports whether the receiver accepted the request.
func (r Response) OK() bool { return r.Status >= 200 && r.Status < 300 }

// Sender posts signed requests. The zero value connects only to public
// addresses and doesn't follow redirects.
type Sender struct {
	// Client makes the requests; nil means netguard.Client with Timeout.
	Client *http.Client
}

// Send signs and posts the request. An error means it couldn't be sent or
// had no answer.
func (s *Sender) Send(ctx context.Context, req Request) (Response, error) {
	c := s.Client
	if c == nil {
		c = netguard.Client(Timeout)
	}
	noRedirects := *c
	noRedirects.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	sig, err := Sign(req.Secrets, req.ID, req.At.Unix(), req.Body)
	if err != nil {
		return Response{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, req.URL, bytes.NewReader(req.Body))
	if err != nil {
		return Response{}, err
	}
	for k, v := range req.Header {
		r.Header[k] = v
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "Meadowboard-Webhooks/1")
	r.Header.Set("Webhook-Id", req.ID)
	r.Header.Set("Webhook-Timestamp", strconv.FormatInt(req.At.Unix(), 10))
	r.Header.Set("Webhook-Signature", sig)
	resp, err := noRedirects.Do(r)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	out := Response{Status: resp.StatusCode}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		out.RetryAfter = retryAfter(resp.Header.Get("Retry-After"), req.At)
	}
	return out, nil
}

// retryAfter reads a Retry-After header: seconds or an HTTP date.
func retryAfter(v string, now time.Time) time.Duration {
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}
