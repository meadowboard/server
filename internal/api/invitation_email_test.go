package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/mail"
)

// argsText shows every argument of an email, sorted.
type argsText struct{}

func (argsText) Locale(string) string { return "en" }

func (argsText) Format(lang, key string, args map[string]any) string {
	var parts []string
	for k, v := range args {
		parts = append(parts, fmt.Sprintf("%s=%v", k, v))
	}
	slices.Sort(parts)
	return lang + " " + key + " " + strings.Join(parts, " ")
}

// flakyMailer fails while failing is set.
type flakyMailer struct {
	failing bool
	sent    []mail.Message
}

func (f *flakyMailer) Send(_ context.Context, m mail.Message) error {
	if f.failing {
		return errors.New("mail server down")
	}
	f.sent = append(f.sent, m)
	return nil
}

func TestInvitationEmails(t *testing.T) {
	env := newProposalsEnv(t)
	env.api.opts.InvitationEmails = true
	env.setRole(testHumanAccount, "admin")
	mailer := &flakyMailer{failing: true}
	d := &events.InvitationMailer{Routes: oneWorkspace{env.db}, Pools: oneWorkspace{env.db}, Members: englishMembers{env.api.opts.Directory},
		Text: argsText{}, Mailer: mailer, Now: env.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		WorkspaceURL: func(slug string) *url.URL { return &url.URL{Scheme: "https", Host: slug + ".example.com", Path: "/"} }}

	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite1, "email": "Kai+test@Example.com", "role": "guest"}))
	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite2, "email": "mo@example.com", "role": "member"}))
	wantApplied(t, env.asSession(t, testHumanID, "admin", "revokeInvitation", map[string]any{"invitation_id": invite2}))

	// The mail server is down: nothing is sent, and it is tried again
	// after 30 seconds, not before.
	if err := d.Deliver(t.Context()); err != nil || len(mailer.sent) != 0 {
		t.Fatalf("Deliver = %v, sent %+v", err, mailer.sent)
	}
	mailer.failing = false
	env.clock.Advance(10 * time.Second)
	if err := d.Deliver(t.Context()); err != nil || len(mailer.sent) != 0 {
		t.Fatalf("retried too early: %v, sent %+v", err, mailer.sent)
	}
	env.clock.Advance(25 * time.Second)
	if err := d.Deliver(t.Context()); err != nil || len(mailer.sent) != 1 {
		t.Fatalf("Deliver = %v, sent %+v", err, mailer.sent)
	}
	// Only the pending invitation is emailed, once, in the inviter's
	// locale, with a link that fills in the address.
	m := mailer.sent[0]
	ada, err := env.db.GetActor(t.Context(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	link := "https://acme.example.com/sign-in?email=Kai%2Btest%40Example.com"
	if m.To != "Kai+test@Example.com" || m.Language != "en" || !strings.HasPrefix(m.Subject, "en email.invitation.subject ") ||
		!strings.Contains(m.Body, "days=14 inviter="+ada.DisplayName+" url="+link+" workspace=acme") {
		t.Fatalf("email = %+v", m)
	}
	env.clock.Advance(time.Hour)
	if err := d.Deliver(t.Context()); err != nil || len(mailer.sent) != 1 {
		t.Fatalf("sent again: %v, %+v", err, mailer.sent)
	}
}

func TestInvitationEmails_OnlyWhenEnabled(t *testing.T) {
	env := newProposalsEnv(t)
	env.setRole(testHumanAccount, "admin")
	mailer := &flakyMailer{}
	d := &events.InvitationMailer{Routes: oneWorkspace{env.db}, Pools: oneWorkspace{env.db}, Members: englishMembers{env.api.opts.Directory},
		Text: argsText{}, Mailer: mailer, Now: env.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		WorkspaceURL: func(string) *url.URL { return &url.URL{Scheme: "https", Host: "acme.example.com", Path: "/"} }}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite1, "email": "kai@example.com", "role": "guest"}))
	if err := d.Deliver(t.Context()); err != nil || len(mailer.sent) != 0 {
		t.Fatalf("Deliver = %v, sent %+v", err, mailer.sent)
	}
	// No outbox row was written for an email.
	if due, err := env.db.ClaimInvitationEmails(t.Context(), env.clock.Now().Add(time.Hour), time.Minute, 10); err != nil || len(due) != 0 {
		t.Fatalf("outbox rows = %+v, %v", due, err)
	}
}
