package mail

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

func TestNewSMTP(t *testing.T) {
	for _, tt := range []struct {
		url, from string
		ok        bool
		addr      string
	}{
		{"smtp://user:secret@mail.example.org", "Meadowboard <no-reply@example.org>", true, "mail.example.org:587"},
		{"smtps://mail.example.org:2465", "no-reply@example.org", true, "mail.example.org:2465"},
		{"http://mail.example.org", "no-reply@example.org", false, ""},
		{"smtp://", "no-reply@example.org", false, ""},
		{"smtp://mail.example.org", "not an address", false, ""},
	} {
		s, err := NewSMTP(tt.url, tt.from)
		if (err == nil) != tt.ok || (err == nil && s.addr != tt.addr) {
			t.Errorf("NewSMTP(%q) = %+v, %v", tt.url, s, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("the error shows the password: %v", err)
		}
	}
}

// fakeSMTP is an SMTP server with STARTTLS that records one message.
func fakeSMTP(t *testing.T, offerTLS bool) (addr string, cfg *tls.Config, got chan string) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"}, DNSNames: []string{"localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	pool := x509.NewCertPool()
	parsed, _ := x509.ParseCertificate(der)
	pool.AddCert(parsed)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got = make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
		say := func(s string) { _, _ = rw.WriteString(s + "\r\n"); _ = rw.Flush() }
		say("220 localhost ready")
		var data strings.Builder
		for {
			line, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			cmd := strings.ToUpper(strings.TrimSpace(line))
			switch {
			case strings.HasPrefix(cmd, "EHLO"):
				if offerTLS {
					say("250-localhost")
					say("250-STARTTLS")
				} else {
					say("250-localhost")
				}
				say("250 AUTH PLAIN")
			case cmd == "STARTTLS":
				say("220 go ahead")
				tc := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
				if tc.Handshake() != nil {
					return
				}
				rw = bufio.NewReadWriter(bufio.NewReader(tc), bufio.NewWriter(tc))
			case strings.HasPrefix(cmd, "AUTH"):
				say("235 ok")
			case cmd == "DATA":
				say("354 send it")
				for {
					l, err := rw.ReadString('\n')
					if err != nil {
						return
					}
					if l == ".\r\n" {
						break
					}
					data.WriteString(l)
				}
				say("250 queued")
				got <- data.String()
			case cmd == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return ln.Addr().String(), &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12}, got
}

func TestSMTP_SendsOverSTARTTLS(t *testing.T) {
	addr, cfg, got := fakeSMTP(t, true)
	s, err := NewSMTP("smtp://user:secret@localhost", "Meadowboard <no-reply@example.org>")
	if err != nil {
		t.Fatal(err)
	}
	s.addr, s.TLS = addr, cfg
	s.Now = func() time.Time { return time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC) }
	err = s.Send(t.Context(), Message{To: "ada@example.org", Subject: "Kód: ABCD-EFGH\r\nBcc: x@example.org", Body: "Řádek 1\nŘádek 2", Language: "cs"})
	if err != nil {
		t.Fatal(err)
	}
	msg := <-got
	for _, want := range []string{"From: \"Meadowboard\" <no-reply@example.org>\r\n", "To: <ada@example.org>\r\n", "Subject: =?utf-8?q?",
		"Content-Language: cs\r\n", "Date: Mon, 04 Jan 2027 09:00:00 +0000\r\n", "\r\n\r\nŘádek 1\r\nŘádek 2\r\n"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "\r\nBcc:") {
		t.Errorf("a header was injected:\n%s", msg)
	}
}

func TestSMTP_RefusesWithoutSTARTTLS(t *testing.T) {
	addr, cfg, _ := fakeSMTP(t, false)
	s, _ := NewSMTP("smtp://user:secret@localhost", "no-reply@example.org")
	s.addr, s.TLS = addr, cfg
	if err := s.Send(t.Context(), Message{To: "ada@example.org", Subject: "x", Body: "y"}); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("Send = %v", err)
	}
}
