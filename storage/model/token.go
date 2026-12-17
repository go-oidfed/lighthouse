package model

import "time"

// TokenKind names the two kinds of admin bearer tokens.
const (
	// TokenKindSession is a token issued by POST /login to a registered user,
	// with a limited lifetime.
	TokenKindSession = "session"
	// TokenKindService is a token created through the admin API for
	// automation, with a lifetime set at creation (possibly unlimited).
	TokenKindService = "service"
)

// Token is an admin bearer token. Only the SHA-256 hash of the token value is
// stored; the raw value is returned exactly once, at creation.
type Token struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	CreatedAt time.Time `json:"created_at"`

	// Kind is TokenKindSession or TokenKindService.
	Kind string `gorm:"size:16;index" json:"kind"`
	// Name is the credential label (e.g. "operator-console" for a service
	// token) and the audit principal.
	Name string `gorm:"size:255" json:"name"`
	// Actor is the default audit identity for requests made with the token.
	// For session tokens it is the user's username.
	Actor string `gorm:"size:255;index" json:"actor"`
	// AllowActorOverride lets a service token honour the X-Actor request
	// header (recording it unvalidated) instead of Actor. Always false for
	// session tokens.
	AllowActorOverride bool `gorm:"default:false" json:"allow_actor_override"`
	// OwnerUsername is the user who created the token (for a session token,
	// the user it belongs to).
	OwnerUsername string `gorm:"size:255" json:"owner_username"`
	// UserID references the users row for session tokens; 0 for service
	// tokens.
	UserID uint `gorm:"index" json:"user_id,omitempty"`
	// Privileges is the serialized privilege list ("name[:ro|rw],...") the
	// token holds. Session tokens inherit their user's privileges at check
	// time instead; empty means full admin (legacy).
	Privileges string `gorm:"type:text" json:"privileges"`

	// TokenHash is the SHA-256 of the raw token value; never exposed.
	TokenHash []byte `gorm:"size:32;uniqueIndex" json:"-"`
	// ExpiresAt is nil for unlimited service tokens.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// RevokedAt is set on logout / admin revocation.
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

// Expired reports whether the token has passed its expiration time, or has
// been revoked.
func (t *Token) Expired(now time.Time) bool {
	return t.Revoked() || (t.ExpiresAt != nil && now.After(*t.ExpiresAt))
}

// Revoked reports whether the token has been explicitly revoked.
func (t *Token) Revoked() bool {
	return t.RevokedAt != nil
}

// TokenStore abstracts persistent storage of admin tokens.
type TokenStore interface {
	// Create stores a token and returns it.
	Create(t *Token) error
	// GetByHash returns the token with the given SHA-256 hash, or
	// NotFoundError.
	GetByHash(hash []byte) (*Token, error)
	// Get returns a token by id, or NotFoundError.
	Get(id uint) (*Token, error)
	// List returns tokens matching the kind filter ("" = all kinds) without
	// hashes, newest first.
	List(kind string) ([]Token, error)
	// Revoke marks a token revoked by id. NotFound when absent.
	Revoke(id uint) error
	// DeleteExpired removes revoked and expired tokens; returns the number
	// removed.
	DeleteExpired() (int64, error)
}
