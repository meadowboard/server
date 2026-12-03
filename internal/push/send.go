package push

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/meadowboard/server/internal/netguard"
)

// Message is one push to one device.
type Message struct {
	Endpoint string
	Keys     Keys
	Payload  []byte // encrypted for the device before sending
	// TTL is how long the push service keeps the message for a device that
	// is offline.
	TTL time.Duration
	// Urgency is very-low, low, normal or high (RFC 8030, section 5.3).
	Urgency string
	// Topic, when set, replaces a pending message with the same topic.
	// Use TopicFor to make one.
	Topic string
}

// TopicFor returns a Topic header value for a key such as an item id: 32
// base64url characters, as RFC 8030 allows, that don't reveal the key.
func TopicFor(key string) string {
	sum := sha256.Sum256([]byte(key))
	return b64.EncodeToString(sum[:24])
}

// Result says what the push service did with a message.
type Result int

const (
	// Sent: the push service accepted the message.
	Sent Result = iota
	// Gone: the subscription has expired or was removed (404 or 410), so
	// the device must be forgotten.
	Gone
	// Rejected: the push service refused this message for good, for example
	// because it is too large or the keys are wrong. Retrying won't help.
	Rejected
	// Retry: a temporary failure, such as a timeout, 429 or 5xx.
	Retry
)

// Sender sends Web Push messages (RFC 8030) with VAPID (RFC 8292) and
// encrypted payloads (RFC 8291).
type Sender struct {
	VAPID  *VAPID
	Client *http.Client // NewClient() when nil
	Now    func() time.Time
}

// Send encrypts and sends a message. The error explains a result other
// than Sent.
func (s *Sender) Send(ctx context.Context, m Message) (Result, error) {
	body, err := Encrypt(m.Keys, m.Payload)
	if errors.Is(err, errTooLarge) || errors.Is(err, ErrInvalidKeys) {
		return Rejected, err
	}
	if err != nil {
		return Retry, err
	}
	auth, err := s.VAPID.authorization(m.Endpoint, s.Now())
	if err != nil {
		return Rejected, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Endpoint, bytes.NewReader(body))
	if err != nil {
		return Rejected, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(m.TTL/time.Second)))
	if m.Urgency != "" {
		req.Header.Set("Urgency", m.Urgency)
	}
	if m.Topic != "" {
		req.Header.Set("Topic", m.Topic)
	}
	client := s.Client
	if client == nil {
		client = NewClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errPrivateAddress) {
			return Rejected, err
		}
		return Retry, err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	switch c := resp.StatusCode; {
	case c >= 200 && c < 300:
		return Sent, nil
	case c == http.StatusNotFound || c == http.StatusGone:
		return Gone, fmt.Errorf("push: the push service answered %d", c)
	case c == http.StatusTooManyRequests || c >= 500 || c == http.StatusRequestTimeout:
		return Retry, fmt.Errorf("push: the push service answered %d", c)
	default:
		return Rejected, fmt.Errorf("push: the push service answered %d", c)
	}
}

var errPrivateAddress = netguard.ErrPrivateAddress

// NewClient returns an HTTP client for push services. It only connects to
// public addresses, so that a device registration can't make the server
// send requests into its own network.
func NewClient() *http.Client {
	c := netguard.Client(10 * time.Second)
	c.Timeout = 30 * time.Second
	return c
}

func publicAddr(a netip.Addr) bool { return netguard.Public(a) }
