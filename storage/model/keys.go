package model

import (
	"encoding/json"

	"github.com/go-oidfed/lib/jwx"
	"gorm.io/gorm"
)

// JWKS represents a set of Key, i.e. a jwk.Set in the database
type JWKS struct {
	ID        uint           `gorm:"primarykey"`
	CreatedAt int            `json:"created_at"`
	UpdatedAt int            `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
	Keys      jwx.JWKS       `gorm:"serializer:json"`
}

// UnmarshalJSON implements the json.Unmarshaler interface.
func (j *JWKS) UnmarshalJSON(bytes []byte) error {
	return json.Unmarshal(bytes, &j.Keys)
}

// IsEmpty reports whether the JWKS holds no keys. A merge-patch null is
// represented as an empty JWKS to signal "clear", distinct from absent (nil).
func (j JWKS) IsEmpty() bool {
	return j.Keys.Set == nil || j.Keys.Len() == 0
}

// MarshalJSON implements the json.Marshaler interface.
func (j JWKS) MarshalJSON() ([]byte, error) {
	if j.Keys.Set == nil {
		return []byte("null"), nil
	}
	// Clone so the stored set is not mutated by marshaling. The internal DB row
	// ID (j.ID) is deliberately NOT exposed in the JSON: it is an implementation
	// detail no API consumer can address (no route references a jwks id).
	k, err := j.Keys.Clone()
	if err != nil {
		return nil, err
	}
	return json.Marshal(k)
}

func NewJWKS(jwks jwx.JWKS) JWKS {
	return JWKS{
		Keys: jwks,
	}
}

// PrivateKeyEntry represents a private key stored in the database.
type PrivateKeyEntry struct {
	KID       string  `gorm:"primaryKey;size:255;column:kid"`
	PEMData   PEMData `gorm:"column:pem_data;not null"`
	CreatedAt int64   `gorm:"autoCreateTime"`
	UpdatedAt int64   `gorm:"autoUpdateTime"`
}
