package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"
)

// SessionTTL is how long a UI session stays valid after it is created.
const SessionTTL = 12 * time.Hour

// Session is one authenticated UI login. Role is resolved from the
// configured role settings at login time; changing role assignments takes
// effect on the next login. Groups are the directory (LDAP/OAuth2) group
// memberships captured at login; they stay empty for local accounts and let
// per-project role mappings resolve on later requests.
type Session struct {
	Username string
	Role     Role
	Groups   []string
	Expires  time.Time
}

// SessionStore stores UI sessions. Implementations must be safe for
// concurrent use and must never store or return the raw session token value.
// The production implementation is store.SessionStore on the sessions table.
type SessionStore interface {
	// Create stores a new session for username with the given role and group
	// memberships and returns its random token (shown once to the caller,
	// stored only as a hash).
	Create(ctx context.Context, username string, role Role, groups []string) (string, error)
	// Lookup returns the session for raw token, or ErrNotFound if the token
	// is unknown or expired.
	Lookup(ctx context.Context, raw string) (*Session, error)
	// Destroy removes the session for raw token. Unknown tokens are ignored.
	Destroy(ctx context.Context, raw string) error
	Close() error
}

// SessionKey is the stored form of a raw session token: its SHA-256 hex digest.
// Stores keep only the key, never the raw value.
func SessionKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// NewSessionToken returns a fresh raw session token.
func NewSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: generate session token: %w", err)
	}
	return hex.EncodeToString(b), nil
}
