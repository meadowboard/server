package webhooks

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

type vectors struct {
	Secrets map[string]string `json:"secrets"`
	Body    string            `json:"body"`
	Cases   []struct {
		Name    string            `json:"name"`
		Body    string            `json:"body"`
		Valid   bool              `json:"valid"`
		Headers map[string]string `json:"headers"`
	} `json:"cases"`
}

// TestSign_MatchesTheTestVectors signs every valid case with the secrets
// it was signed with and compares the signatures.
func TestSign_MatchesTheTestVectors(t *testing.T) {
	raw, err := os.ReadFile("../../specs/webhooks/test-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, c := range v.Cases {
		ts, err := strconv.ParseInt(c.Headers["webhook-timestamp"], 10, 64)
		if !c.Valid || err != nil || c.Body != "" {
			continue
		}
		var sigs []string
		for _, s := range strings.Fields(c.Headers["webhook-signature"]) {
			if strings.HasPrefix(s, "v1,") {
				sigs = append(sigs, s)
			}
		}
		// Each v1 signature is made by one of the two secrets.
		for _, want := range sigs {
			ok := false
			for _, secret := range v.Secrets {
				got, err := Sign([]string{SecretPrefix + secret}, c.Headers["webhook-id"], ts, []byte(v.Body))
				if err != nil {
					t.Fatal(err)
				}
				ok = ok || got == want
			}
			if !ok {
				t.Errorf("%s: no secret signs %s", c.Name, want)
			}
		}
		checked++
	}
	if checked < 4 {
		t.Fatalf("checked only %d cases", checked)
	}
	two, err := Sign([]string{SecretPrefix + v.Secrets["previous"], SecretPrefix + v.Secrets["current"]}, "0193c9e2-7f3a-7c11-9a3e-2b1f0c4d5e6f", 1796233800, []byte(v.Body))
	if err != nil || two != "v1,cCbPGbmjlmBwSjMMXy5Bq7U7p0VeHPxc2lTrafKwCJQ= v1,k37FgF8jKG68U4gn1DPQzFdpcvn/YM9g0JLCrqe8ibo=" {
		t.Fatalf("two secrets = %q, %v", two, err)
	}
	if _, err := Sign([]string{"whsec_!!"}, "x", 1, nil); err == nil {
		t.Fatal("a malformed secret signed")
	}
}

func TestSender(t *testing.T) {
	var got *http.Request
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		switch status {
		case http.StatusFound:
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		case http.StatusTooManyRequests:
			w.Header().Set("Retry-After", "120")
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	s := &Sender{Client: srv.Client()}
	secret := NewSecret()
	at := time.Unix(1796233800, 0)
	req := Request{URL: srv.URL + "/hook", ID: "evt", Body: []byte(`{"seq":1}`), Secrets: []string{secret}, At: at,
		Header: http.Header{"Meadowboard-Event-Seq": {"1"}}}
	resp, err := s.Send(t.Context(), req)
	if err != nil || !resp.OK() {
		t.Fatalf("send = %+v, %v", resp, err)
	}
	want, _ := Sign([]string{secret}, "evt", at.Unix(), req.Body)
	if got.Header.Get("Webhook-Id") != "evt" || got.Header.Get("Webhook-Timestamp") != "1796233800" || got.Header.Get("Webhook-Signature") != want ||
		got.Header.Get("User-Agent") != "Meadowboard-Webhooks/1" || got.Header.Get("Content-Type") != "application/json" ||
		got.Header.Get("Meadowboard-Event-Seq") != "1" {
		t.Fatalf("headers = %v", got.Header)
	}
	// A redirect is a failure and isn't followed.
	status = http.StatusFound
	if resp, err := s.Send(t.Context(), req); err != nil || resp.OK() || resp.Status != http.StatusFound {
		t.Fatalf("redirect = %+v, %v", resp, err)
	}
	status = http.StatusTooManyRequests
	if resp, _ := s.Send(t.Context(), req); resp.RetryAfter != 2*time.Minute {
		t.Fatalf("retry after = %v", resp.RetryAfter)
	}
	// The default client refuses loopback addresses.
	if _, err := (&Sender{}).Send(t.Context(), req); err == nil {
		t.Fatal("sent to a loopback address")
	}
}

func TestSender_KeepsTheAnswerUpToTheLimit(t *testing.T) {
	answer := `{"type":"text","text":"hi"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	s := &Sender{Client: srv.Client()}
	req := Request{URL: srv.URL, ID: "call", Body: []byte(`{}`), Secrets: []string{NewSecret()}, At: time.Unix(1796233800, 0)}
	for _, tc := range []struct {
		name     string
		limit    int64
		body     string
		tooLarge bool
	}{
		{"no limit keeps nothing", 0, "", false},
		{"within the limit", int64(len(answer)), answer, false},
		{"over the limit", int64(len(answer)) - 1, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req.ReadLimit = tc.limit
			resp, err := s.Send(t.Context(), req)
			if err != nil || resp.Status != http.StatusOK || string(resp.Body) != tc.body || resp.TooLarge != tc.tooLarge {
				t.Fatalf("send = %+v, %v", resp, err)
			}
		})
	}
}

func TestSender_RequestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(500 * time.Millisecond):
		}
	}))
	defer srv.Close()
	s := &Sender{Client: srv.Client()}
	start := time.Now()
	_, err := s.Send(t.Context(), Request{URL: srv.URL, ID: "call", Body: []byte(`{}`), Secrets: []string{NewSecret()}, At: start, Timeout: 50 * time.Millisecond})
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("send = %v after %v", err, time.Since(start))
	}
}
