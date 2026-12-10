package model

import (
	"encoding/json"
	"strconv"

	oidfed "github.com/go-oidfed/lib"
	"gorm.io/gorm"
)

// TrustMarkType represents a trust mark type in the database
type TrustMarkType struct {
	ID            uint              `gorm:"primarykey" json:"id"`
	CreatedAt     int               `json:"created_at"`
	UpdatedAt     int               `json:"updated_at"`
	DeletedAt     gorm.DeletedAt    `gorm:"index" json:"-"`
	TrustMarkType string            `gorm:"size:255;uniqueIndex" json:"trust_mark_type"`
	OwnerID       *uint             `json:"owner_id,omitempty"`
	Owner         *TrustMarkOwner   `json:"trust_mark_owner,omitempty"`
	Description   string            `gorm:"type:text" json:"description,omitempty"`
	Issuers       []TrustMarkIssuer `gorm:"many2many:trust_mark_type_issuers" json:"trust_mark_issuers,omitempty"`
}

// TrustMarkOwner represents the owner of a trust mark type.
// Contains the owner's Entity ID and JWKS.
type TrustMarkOwner struct {
	ID          uint           `gorm:"primarykey" json:"id"`
	CreatedAt   int            `json:"created_at"`
	UpdatedAt   int            `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `gorm:"index" json:"-"`
	EntityID    string         `gorm:"size:255;uniqueIndex" json:"entity_id"`
	JWKSID      *uint          `json:"-"`
	JWKS        JWKS           `json:"jwks"`
	Description string         `gorm:"type:text" json:"description,omitempty"`
	// Types lists the trust mark types this owner owns. It is not a gorm
	// association (the relation lives on TrustMarkType.OwnerID) and is loaded
	// explicitly by storage so Owner responses carry trust_mark_types.
	Types []TrustMarkType `gorm:"-" json:"trust_mark_types,omitempty"`
}

// AddTrustMarkOwner is the request payload to create/update a TrustMarkOwner
type AddTrustMarkOwner struct {
	OwnerID  *string `json:"owner_id,omitempty"`
	EntityID string  `json:"entity_id,omitempty"`
	JWKS     JWKS    `json:"jwks,omitzero"`
}

// PatchTrustMarkOwner is the merge-patch (RFC 7386) payload for a
// TrustMarkOwner. `entity_id` was previously not changeable via PATCH (v1);
// on v2 it renames the owner.
type PatchTrustMarkOwner struct {
	EntityID    *string `json:"entity_id,omitempty"`
	Description *string `json:"description,omitempty"`
	JWKS        *JWKS   `json:"jwks,omitempty"`
}

// UnmarshalJSON allows owner_id to be provided as either a number or a numeric string.
func (a *AddTrustMarkOwner) UnmarshalJSON(data []byte) error {
	// Wire format with flexible owner_id
	var wire struct {
		OwnerID  json.RawMessage `json:"owner_id"`
		EntityID string          `json:"entity_id,omitempty"`
		JWKS     JWKS            `json:"jwks,omitzero"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	a.EntityID = wire.EntityID
	a.JWKS = wire.JWKS
	if len(wire.OwnerID) != 0 && string(wire.OwnerID) != "null" {
		var asUint uint64
		if err := json.Unmarshal(wire.OwnerID, &asUint); err == nil {
			a.OwnerID = new(strconv.FormatUint(asUint, 10))
		} else {
			var asStr string
			if err2 := json.Unmarshal(wire.OwnerID, &asStr); err2 == nil && asStr != "" {
				a.OwnerID = &asStr
			}
		}
	}
	return nil
}

// AddTrustMarkType is the request payload to create/update a TrustMarkType
// Optional fields are used by separate endpoints; issuers and owner can be set
// during creation for convenience.
type AddTrustMarkType struct {
	TrustMarkType    string               `json:"trust_mark_type"`
	Description      string               `json:"description,omitempty"`
	TrustMarkOwner   *AddTrustMarkOwner   `json:"trust_mark_owner,omitempty"`
	TrustMarkIssuers []AddTrustMarkIssuer `json:"trust_mark_issuers,omitempty"`
}

// PatchTrustMarkType is the merge-patch (RFC 7386) payload for a TrustMarkType.
// `trust_mark_type` was previously not changeable via PATCH (v1); on v2 it
// renames the type.
type PatchTrustMarkType struct {
	TrustMarkType    *string               `json:"trust_mark_type,omitempty"`
	Description      *string               `json:"description,omitempty"`
	TrustMarkIssuers *[]AddTrustMarkIssuer `json:"trust_mark_issuers,omitempty"`
	TrustMarkOwner   *AddTrustMarkOwner    `json:"trust_mark_owner,omitempty"`
}

// TrustMarkTypesStore abstracts CRUD and relations for TrustMarkType, its owner, and issuers.
type TrustMarkTypesStore interface {
	// Types
	List() ([]TrustMarkType, error)
	Create(req AddTrustMarkType) (*TrustMarkType, error)
	Get(ident string) (*TrustMarkType, error)
	Update(ident string, req AddTrustMarkType) (*TrustMarkType, error)
	Patch(ident string, req PatchTrustMarkType) (*TrustMarkType, error)
	Delete(ident string) error
	// Aggregates
	OwnersByType() (oidfed.TrustMarkOwners, error)
	IssuersByType() (oidfed.AllowedTrustMarkIssuers, error)

	// Issuers
	ListIssuers(ident string) ([]TrustMarkIssuer, error)
	SetIssuers(ident string, issuers []AddTrustMarkIssuer) ([]TrustMarkIssuer, error)
	AddIssuer(ident string, issuer AddTrustMarkIssuer) ([]TrustMarkIssuer, error)
	DeleteIssuerByID(ident string, issuerID uint) ([]TrustMarkIssuer, error)

	// Owner
	GetOwner(ident string) (*TrustMarkOwner, error)
	CreateOwner(ident string, req AddTrustMarkOwner) (*TrustMarkOwner, error)
	UpdateOwner(ident string, req AddTrustMarkOwner) (*TrustMarkOwner, error)
	DeleteOwner(ident string) error
}

// AddTrustMarkIssuer represents the request payload to add/set a trust mark issuer
type AddTrustMarkIssuer struct {
	IssuerID    *string `json:"issuer_id,omitempty"`
	Issuer      string  `json:"issuer,omitempty"`
	Description string  `json:"description,omitempty"`
}

// PatchTrustMarkIssuer is the merge-patch (RFC 7386) payload for a
// TrustMarkIssuer. `issuer` was previously not changeable via PATCH (v1); on
// v2 it renames the issuer.
type PatchTrustMarkIssuer struct {
	Issuer      *string `json:"issuer,omitempty"`
	Description *string `json:"description,omitempty"`
}

// UnmarshalJSON allows issuer_id to be provided as either a number or a numeric string.
func (a *AddTrustMarkIssuer) UnmarshalJSON(data []byte) error {
	var wire struct {
		IssuerID    json.RawMessage `json:"issuer_id"`
		Issuer      string          `json:"issuer,omitempty"`
		Description string          `json:"description,omitempty"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	a.Issuer = wire.Issuer
	a.Description = wire.Description
	if len(wire.IssuerID) != 0 && string(wire.IssuerID) != "null" {
		var asUint uint64
		if err := json.Unmarshal(wire.IssuerID, &asUint); err == nil {
			a.IssuerID = new(strconv.FormatUint(asUint, 10))
		} else {
			var asStr string
			if err2 := json.Unmarshal(wire.IssuerID, &asStr); err2 == nil && asStr != "" {
				a.IssuerID = &asStr
			}
		}
	}
	return nil
}

// TrustMarkIssuer represents the issuer object returned by the API
type TrustMarkIssuer struct {
	ID          uint            `gorm:"primarykey" json:"id"`
	CreatedAt   int             `json:"created_at"`
	UpdatedAt   int             `json:"updated_at"`
	DeletedAt   gorm.DeletedAt  `gorm:"index" json:"-"`
	Issuer      string          `gorm:"size:255;uniqueIndex" json:"issuer"`
	Description string          `gorm:"type:text" json:"description,omitempty"`
	Types       []TrustMarkType `gorm:"many2many:trust_mark_type_issuers" json:"trust_mark_types,omitempty"`
}

// TrustMarkOwnersStore manages global owners and their relations to types.
type TrustMarkOwnersStore interface {
	List() ([]TrustMarkOwner, error)
	Create(req AddTrustMarkOwner) (*TrustMarkOwner, error)
	Get(ident string) (*TrustMarkOwner, error)
	Update(ident string, req AddTrustMarkOwner) (*TrustMarkOwner, error)
	Patch(ident string, req PatchTrustMarkOwner) (*TrustMarkOwner, error)
	Delete(ident string) error
	// Relations
	Types(ident string) ([]uint, error)
	SetTypes(ident string, typeIdents []string) ([]uint, error)
	AddType(ident string, typeID uint) ([]uint, error)
	DeleteType(ident string, typeID uint) ([]uint, error)
}

// TrustMarkIssuersStore manages global issuers and their relations to types.
type TrustMarkIssuersStore interface {
	List() ([]TrustMarkIssuer, error)
	Create(req AddTrustMarkIssuer) (*TrustMarkIssuer, error)
	Get(ident string) (*TrustMarkIssuer, error)
	Update(ident string, req AddTrustMarkIssuer) (*TrustMarkIssuer, error)
	Patch(ident string, req PatchTrustMarkIssuer) (*TrustMarkIssuer, error)
	Delete(ident string) error
	// Relations
	Types(ident string) ([]uint, error)
	SetTypes(ident string, typeIdents []string) ([]uint, error)
	AddType(ident string, typeID uint) ([]uint, error)
	DeleteType(ident string, typeID uint) ([]uint, error)
}
