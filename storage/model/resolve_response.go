package model

// ResolveResponse stores one precomputed resolve response (unsigned JSON or
// signed JWT) for a (subject, trust anchor, entity-type subset) triple.
type ResolveResponse struct {
	// Hash is the deterministic sha256 hex of subject, trust anchor and
	// entity types; both formats of the same triple share it (mirrors the
	// former filesystem store's structural key).
	Hash string `gorm:"primaryKey;size:64"`
	// Format distinguishes the stored representation: "json" or "jwt".
	Format string `gorm:"primaryKey;size:4"`
	// TrustAnchor the response was resolved under; equality filter for Prune.
	TrustAnchor string `gorm:"size:255;index"`
	// Payload: JSON document or compact JWS.
	Payload []byte `gorm:"not null"`
	// UpdatedAt last write time (debugging).
	UpdatedAt int64 `gorm:"autoUpdateTime"`
}
