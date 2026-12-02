package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakePinger struct{ err error }

func (f fakePinger) Ping(context.Context) error { return f.err }

func TestHealthHandlers(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		pingErr    error
		wantStatus int
		wantBody   string
	}{
		{name: "liveness", path: "/healthz", wantStatus: 200, wantBody: `{"status":"ok"}`},
		{name: "liveness ignores the database", path: "/healthz", pingErr: errors.New("down"), wantStatus: 200, wantBody: `{"status":"ok"}`},
		{name: "ready", path: "/readyz", wantStatus: 200, wantBody: `{"status":"ready"}`},
		{name: "not ready", path: "/readyz", pingErr: errors.New("connection refused to 10.0.0.5"), wantStatus: 503, wantBody: `{"status":"unavailable"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			HealthHandlers(mux, fakePinger{err: tt.pingErr})
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.wantBody {
				t.Fatalf("body = %s, want %s (no error details)", got, tt.wantBody)
			}
		})
	}
}

func TestHealthHandlers_OnlyGET(t *testing.T) {
	mux := http.NewServeMux()
	HealthHandlers(mux, fakePinger{})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/healthz", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}
