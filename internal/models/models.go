// Package models talks to the language model providers a workspace
// configures (specs/model-providers.md).
package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Roles and kinds of provider (specs/model-providers.md).
const (
	RoleChat       = "chat"
	RoleEmbeddings = "embeddings"

	KindOpenAICompatible = "openai_compatible"
	KindAnthropic        = "anthropic"
)

// Supports reports whether a kind of provider offers a role.
func Supports(kind, role string) bool {
	switch kind {
	case KindOpenAICompatible:
		return role == RoleChat || role == RoleEmbeddings
	case KindAnthropic:
		return role == RoleChat
	}
	return false
}

// Provider is a configured provider, with its API key in plain text.
type Provider struct {
	Role       string
	Kind       string
	BaseURL    string
	Model      string
	Dimensions *int
	APIKey     string // empty when the provider needs none
}

// ProbeError is a failed test request. Status is the provider's HTTP
// status, or 0 when there was no answer.
type ProbeError struct {
	Status int
	Err    error
}

func (e *ProbeError) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("models: no answer: %v", e.Err)
	}
	return fmt.Sprintf("models: the provider answered %d", e.Status)
}

func (e *ProbeError) Unwrap() error { return e.Err }

// Detail is a short description for the person who configured the
// provider. It never includes the provider's answer, which might echo the
// key.
func (e *ProbeError) Detail() string {
	switch {
	case e.Status == 0:
		return "no answer"
	case e.Status >= 200 && e.Status <= 299:
		return fmt.Sprintf("HTTP %d, unexpected answer", e.Status)
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

// probeText is the text of every test request.
const probeText = "Meadowboard connection test"

// Client makes requests to providers. It never follows redirects, so a
// key is only ever sent to the configured host.
type Client struct {
	HTTP *http.Client // NewHTTPClient() when nil
}

// NewHTTPClient returns the HTTP client for providers: a 30 second
// timeout, and no redirects.
func NewHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// Probe makes one small request to check that the provider works for its
// role: an embedding of a short text, or a one-token completion.
func (c *Client) Probe(ctx context.Context, p Provider) error {
	base := strings.TrimSuffix(p.BaseURL, "/")
	var url string
	var body any
	header := http.Header{}
	switch {
	case p.Kind == KindOpenAICompatible && p.Role == RoleEmbeddings:
		url = base + "/embeddings"
		req := map[string]any{"model": p.Model, "input": probeText}
		if p.Dimensions != nil {
			req["dimensions"] = *p.Dimensions
		}
		body = req
	case p.Kind == KindOpenAICompatible && p.Role == RoleChat:
		url = base + "/chat/completions"
		body = map[string]any{"model": p.Model, "max_tokens": 1, "messages": []map[string]string{{"role": "user", "content": probeText}}}
	case p.Kind == KindAnthropic && p.Role == RoleChat:
		url = base + "/v1/messages"
		body = map[string]any{"model": p.Model, "max_tokens": 1, "messages": []map[string]string{{"role": "user", "content": probeText}}}
		header.Set("anthropic-version", "2023-06-01")
	default:
		return fmt.Errorf("models: %s does not offer %s", p.Kind, p.Role)
	}
	if p.APIKey != "" {
		if p.Kind == KindAnthropic {
			header.Set("x-api-key", p.APIKey)
		} else {
			header.Set("Authorization", "Bearer "+p.APIKey)
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return &ProbeError{Err: err}
	}
	req.Header = header
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = NewHTTPClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		return &ProbeError{Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return &ProbeError{Status: resp.StatusCode, Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &ProbeError{Status: resp.StatusCode, Err: errors.New("unsuccessful status")}
	}
	if p.Role == RoleEmbeddings {
		var e struct {
			Data []struct {
				Embedding []float64 `json:"embedding"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &e); err != nil || len(e.Data) == 0 || len(e.Data[0].Embedding) == 0 {
			return &ProbeError{Status: resp.StatusCode, Err: errors.New("the answer has no embedding")}
		}
		if p.Dimensions != nil && len(e.Data[0].Embedding) != *p.Dimensions {
			return &ProbeError{Status: resp.StatusCode, Err: fmt.Errorf("the embedding has %d dimensions, not %d", len(e.Data[0].Embedding), *p.Dimensions)}
		}
	}
	return nil
}
