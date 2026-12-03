package events

import (
	"testing"
	"time"
)

func TestWebhookRetryDelay(t *testing.T) {
	want := []time.Duration{5 * time.Second, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour, 5 * time.Hour, 10 * time.Hour, 10 * time.Hour, 10 * time.Hour}
	for i, w := range want {
		if got := webhookRetryDelay(i+1, 0); got != w {
			t.Errorf("after attempt %d: %v, want %v", i+1, got, w)
		}
	}
	if got := webhookRetryDelay(2, -1); got != 4*time.Minute {
		t.Errorf("most jitter down = %v", got)
	}
	if got := webhookRetryDelay(2, 1); got != 6*time.Minute {
		t.Errorf("most jitter up = %v", got)
	}
	for range 1000 {
		if j := randomJitter(); j < -1 || j >= 1 {
			t.Fatalf("jitter %v out of range", j)
		}
	}
}
