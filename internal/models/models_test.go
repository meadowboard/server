package models

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClient_Probe(t *testing.T) {
	four := 4
	tests := []struct {
		name       string
		provider   Provider
		answer     string
		status     int
		wantPath   string
		wantHeader [2]string
		wantBody   map[string]any
		wantStatus int // of the ProbeError; -1 for success
	}{
		{name: "embeddings", provider: Provider{Role: RoleEmbeddings, Kind: KindOpenAICompatible, Model: "embed", Dimensions: &four, APIKey: "sk-1"},
			answer: `{"data":[{"embedding":[0.1,0.2,0.3,0.4]}]}`, status: 200, wantPath: "/v1/embeddings", wantHeader: [2]string{"Authorization", "Bearer sk-1"},
			wantBody: map[string]any{"model": "embed", "input": probeText, "dimensions": float64(4)}, wantStatus: -1},
		{name: "wrong dimensions", provider: Provider{Role: RoleEmbeddings, Kind: KindOpenAICompatible, Model: "embed", Dimensions: &four},
			answer: `{"data":[{"embedding":[0.1]}]}`, status: 200, wantPath: "/v1/embeddings", wantStatus: 200},
		{name: "no embedding", provider: Provider{Role: RoleEmbeddings, Kind: KindOpenAICompatible, Model: "embed"},
			answer: `{"data":[]}`, status: 200, wantPath: "/v1/embeddings", wantStatus: 200},
		{name: "chat", provider: Provider{Role: RoleChat, Kind: KindOpenAICompatible, Model: "llama"},
			answer: `{}`, status: 200, wantPath: "/v1/chat/completions", wantHeader: [2]string{"Authorization", ""}, wantStatus: -1},
		{name: "anthropic", provider: Provider{Role: RoleChat, Kind: KindAnthropic, Model: "claude", APIKey: "ak"},
			answer: `{}`, status: 200, wantPath: "/v1/v1/messages", wantHeader: [2]string{"x-api-key", "ak"}, wantStatus: -1},
		{name: "unauthorised", provider: Provider{Role: RoleChat, Kind: KindOpenAICompatible, Model: "m", APIKey: "bad"},
			answer: `{"error":"bad key: bad"}`, status: 401, wantPath: "/v1/chat/completions", wantStatus: 401},
		{name: "redirect is not followed", provider: Provider{Role: RoleChat, Kind: KindOpenAICompatible, Model: "m", APIKey: "sk"},
			status: 307, wantPath: "/v1/chat/completions", wantStatus: 307},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path != tt.wantPath || r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("request = %s %s", r.URL.Path, r.Header)
				}
				if tt.wantHeader[0] != "" && r.Header.Get(tt.wantHeader[0]) != tt.wantHeader[1] {
					t.Errorf("%s = %q", tt.wantHeader[0], r.Header.Get(tt.wantHeader[0]))
				}
				if tt.provider.Kind == KindAnthropic && r.Header.Get("anthropic-version") == "" {
					t.Error("no anthropic-version")
				}
				if tt.wantBody != nil {
					var got map[string]any
					raw, _ := io.ReadAll(r.Body)
					if err := json.Unmarshal(raw, &got); err != nil || len(got) != len(tt.wantBody) {
						t.Errorf("body = %s", raw)
					}
					for k, v := range tt.wantBody {
						if got[k] != v {
							t.Errorf("body[%s] = %v, want %v", k, got[k], v)
						}
					}
				}
				if tt.status == 307 {
					w.Header().Set("Location", "/elsewhere")
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.answer))
			}))
			defer srv.Close()
			p := tt.provider
			p.BaseURL = srv.URL + "/v1/"
			err := (&Client{}).Probe(t.Context(), p)
			var pe *ProbeError
			switch {
			case tt.wantStatus == -1 && err != nil:
				t.Fatalf("Probe = %v", err)
			case tt.wantStatus != -1 && (!errors.As(err, &pe) || pe.Status != tt.wantStatus):
				t.Fatalf("Probe = %v, want status %d", err, tt.wantStatus)
			}
			if calls != 1 {
				t.Fatalf("%d requests", calls)
			}
			if pe != nil && (pe.Detail() == "" || len(pe.Detail()) > 40) {
				t.Fatalf("detail = %q", pe.Detail())
			}
		})
	}
}

func TestClient_ProbeWithoutAnswer(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	err := (&Client{}).Probe(t.Context(), Provider{Role: RoleChat, Kind: KindOpenAICompatible, BaseURL: url, Model: "m"})
	var pe *ProbeError
	if !errors.As(err, &pe) || pe.Status != 0 || pe.Detail() != "no answer" {
		t.Fatalf("Probe = %v", err)
	}
}

func TestSupports(t *testing.T) {
	if !Supports(KindOpenAICompatible, RoleEmbeddings) || !Supports(KindAnthropic, RoleChat) || Supports(KindAnthropic, RoleEmbeddings) || Supports("other", RoleChat) {
		t.Fatal("Supports is wrong")
	}
}

func TestClient_Embed(t *testing.T) {
	var got map[string]any
	answer := `{"data":[{"index":1,"embedding":[0,1]},{"index":0,"embedding":[3,4]}]}`
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/embeddings" || r.Header.Get("Authorization") != "Bearer sk-1" {
			t.Errorf("request %s %v", r.URL.Path, r.Header)
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := &Client{HTTP: srv.Client()}
	p := Provider{Role: RoleEmbeddings, Kind: KindOpenAICompatible, BaseURL: srv.URL + "/v1/", Model: "embed", APIKey: "sk-1"}
	long := string(make([]rune, MaxEmbedInput+10))
	vectors, err := c.Embed(t.Context(), p, []string{"a", long})
	if err != nil {
		t.Fatal(err)
	}
	// The answer is put back in the order of the texts, and long texts are
	// cut.
	if len(vectors) != 2 || vectors[0][0] != 3 || vectors[1][1] != 1 {
		t.Fatalf("vectors = %v", vectors)
	}
	if in, _ := got["input"].([]any); len(in) != 2 || len([]rune(in[1].(string))) != MaxEmbedInput || got["model"] != "embed" {
		t.Fatalf("request body = %v", got)
	}
	for name, a := range map[string]string{
		"missing":        `{"data":[{"index":0,"embedding":[1,2]}]}`,
		"index too high": `{"data":[{"index":0,"embedding":[1,2]},{"index":2,"embedding":[1,2]}]}`,
		"lengths differ": `{"data":[{"index":0,"embedding":[1,2]},{"index":1,"embedding":[1]}]}`,
		"not json":       `nope`,
	} {
		answer = a
		if _, err := c.Embed(t.Context(), p, []string{"a", "b"}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	status, answer = 429, `{}`
	var pe *ProbeError
	if _, err := c.Embed(t.Context(), p, []string{"a"}); !errors.As(err, &pe) || pe.Status != 429 {
		t.Fatalf("Embed on 429 = %v", err)
	}
	if _, err := c.Embed(t.Context(), Provider{Role: RoleChat, Kind: KindAnthropic}, []string{"a"}); err == nil {
		t.Fatal("embedding with a chat provider worked")
	}
}

func TestNormalize(t *testing.T) {
	v := []float32{3, 4}
	if !Normalize(v) || v[0] != 0.6 || v[1] != 0.8 {
		t.Fatalf("Normalize = %v", v)
	}
	if Normalize([]float32{0, 0}) {
		t.Fatal("a zero vector was normalised")
	}
}
