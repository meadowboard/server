package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// Email codes (specs/auth.md, Email codes).
const (
	// EmailCodeValidity is how long a sign-in code works.
	EmailCodeValidity = 10 * time.Minute
)

// crockford is the alphabet of sign-in codes.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewEmailCode returns 8 random Crockford base32 characters.
func NewEmailCode() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = crockford[b[i]&31]
	}
	return string(b)
}

// FormatEmailCode shows a code as two groups of four characters.
func FormatEmailCode(code string) string {
	if len(code) != 8 {
		return code
	}
	return code[:4] + "-" + code[4:]
}

// NormalizeEmailCode reads a code as typed: case, spaces and hyphens are
// ignored, I and L read as 1 and O as 0.
func NormalizeEmailCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		switch r {
		case ' ', '-':
		case 'I', 'L':
			b.WriteByte('1')
		case 'O':
			b.WriteByte('0')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// EmailCodeHash binds a code to its address and workspace, so a stored
// hash can't be used for another.
func EmailCodeHash(code, email, workspaceID string) []byte {
	sum := sha256.Sum256([]byte(workspaceID + "\x00" + strings.ToLower(email) + "\x00" + code))
	return sum[:]
}

// ErrNotAMember is returned by IssueSignInCode for an address that does
// not belong to a member of the workspace.
var ErrNotAMember = errors.New("auth: not a member of the workspace")

// SignInCodeStore is what IssueSignInCode needs from the control plane.
// *store.DB implements it.
type SignInCodeStore interface {
	GetWorkspaceBySlug(ctx context.Context, slug string) (store.WorkspaceBySlug, error)
	GetAccountByEmail(ctx context.Context, email string) (store.Account, error)
	GetMemberRole(ctx context.Context, workspaceID, accountID string) (string, error)
	SaveEmailCode(ctx context.Context, c store.EmailCode) error
}

// IssuedSignInCode is a sign-in code created for an operator to hand over.
type IssuedSignInCode struct {
	Code      string // formatted, as FormatEmailCode shows it
	Email     string // the account's address, as stored
	ExpiresAt time.Time
}

// IssueSignInCode creates a sign-in code for a member of a workspace
// without sending it, for an operator to pass on when no mail server is
// configured. It works like an emailed code: once, for EmailCodeValidity,
// and only on that workspace, and it replaces the member's earlier unused
// codes. The account must be a member already; invitations are not
// accepted this way.
func IssueSignInCode(ctx context.Context, cp SignInCodeStore, slug, email, id string, now time.Time) (IssuedSignInCode, error) {
	ws, err := cp.GetWorkspaceBySlug(ctx, slug)
	if err != nil {
		return IssuedSignInCode{}, err
	}
	if ws.Status != "active" {
		return IssuedSignInCode{}, store.ErrNotFound
	}
	acc, err := cp.GetAccountByEmail(ctx, email)
	if errors.Is(err, store.ErrNotFound) {
		return IssuedSignInCode{}, ErrNotAMember
	}
	if err != nil {
		return IssuedSignInCode{}, err
	}
	if _, err := cp.GetMemberRole(ctx, ws.ID, acc.ID); errors.Is(err, store.ErrNotFound) {
		return IssuedSignInCode{}, ErrNotAMember
	} else if err != nil {
		return IssuedSignInCode{}, err
	}
	code := NewEmailCode()
	c := store.EmailCode{ID: id, Email: acc.Email, WorkspaceID: ws.ID, CodeHash: EmailCodeHash(code, acc.Email, ws.ID),
		CreatedAt: now, ExpiresAt: now.Add(EmailCodeValidity)}
	if err := cp.SaveEmailCode(ctx, c); err != nil {
		return IssuedSignInCode{}, err
	}
	return IssuedSignInCode{Code: FormatEmailCode(code), Email: acc.Email, ExpiresAt: c.ExpiresAt}, nil
}
