package model

// LegacySubordinateStorageBackend is an interface to store ExtendedSubordinateInfo
type LegacySubordinateStorageBackend interface {
	Write(entityID string, info ExtendedSubordinateInfo) error
	Delete(entityID string) error
	Block(entityID string) error
	Approve(entityID string) error
	Subordinate(entityID string) (*ExtendedSubordinateInfo, error)
	Active() LegacySubordinateStorageQuery
	Blocked() LegacySubordinateStorageQuery
	Pending() LegacySubordinateStorageQuery
	Load() error
}

// LegacySubordinateStorageQuery is an interface to query ExtendedSubordinateInfo from storage
type LegacySubordinateStorageQuery interface {
	Subordinates() ([]ExtendedSubordinateInfo, error)
	EntityIDs() ([]string, error)
	AddFilter(filter LegacySubordinateStorageQueryFilter, value any) error
}

// LegacySubordinateStorageQueryFilter is a function to filter ExtendedSubordinateInfo
type LegacySubordinateStorageQueryFilter func(info ExtendedSubordinateInfo, value any) bool

// SubordinateStorageBackend is an interface to store ExtendedSubordinateInfo
type SubordinateStorageBackend interface {
	Add(info ExtendedSubordinateInfo) error
	Update(entityID string, info ExtendedSubordinateInfo) error
	// Enroll creates or updates a subordinate for the enrollment endpoints.
	// Status, JWKS, and entity types are overwritten; all other persisted
	// subordinate fields are preserved. A soft-deleted subordinate with the
	// same entity ID is reactivated.
	Enroll(entityID string, status Status, jwks JWKS, entityTypes []SubordinateEntityType) error
	Delete(entityID string) error
	DeleteByDBID(id string) error
	UpdateStatus(entityID string, status Status) error
	UpdateStatusByDBID(id string, status Status) error
	// TransitionStatusByDBID sets the status to "to" only if it is currently
	// "from", atomically, and reports whether a row changed.
	TransitionStatusByDBID(id string, from, to Status) (bool, error)
	UpdateJWKSByDBID(id string, jwks JWKS) (*JWKS, error)
	// UpdateJWKSByEntityID updates the JWKS for a subordinate by entity ID.
	UpdateJWKSByEntityID(entityID string, jwks JWKS) error
	Get(entityID string) (*ExtendedSubordinateInfo, error)
	GetByDBID(id string) (*ExtendedSubordinateInfo, error)
	// GetByDBIDRaw retrieves a subordinate by DB primary key without applying
	// general fallbacks, returning exactly what is persisted for the
	// subordinate. Write handlers must use this as the base for full-row
	// updates so that fallback-resolved general values are never silently
	// materialized into the subordinate's own row.
	GetByDBIDRaw(id string) (*ExtendedSubordinateInfo, error)
	GetAll() ([]BasicSubordinateInfo, error)
	GetByStatus(status Status) ([]BasicSubordinateInfo, error)
	GetByEntityTypes(entityTypes []string) ([]BasicSubordinateInfo, error)
	GetByAnyEntityType(entityTypes []string) ([]BasicSubordinateInfo, error)
	GetByStatusAndEntityTypes(status Status, entityTypes []string) ([]BasicSubordinateInfo, error)
	GetByStatusAndAnyEntityType(status Status, entityTypes []string) ([]BasicSubordinateInfo, error)
	// ListEnabledForJWKSRefresh returns all subordinates with
	// EnableJWKSUpdate=true, with their full ExtendedSubordinateInfo (including
	// JWKS). Used by the subordinate JWKS refresher (approach A).
	ListEnabledForJWKSRefresh() ([]ExtendedSubordinateInfo, error)
	Load() error

	// Additional claims CRUD for a specific subordinate
	ListAdditionalClaims(subordinateDBID string) ([]SubordinateAdditionalClaim, error)
	SetAdditionalClaims(subordinateDBID string, claims []AddAdditionalClaim) ([]SubordinateAdditionalClaim, error)
	CreateAdditionalClaim(subordinateDBID string, claim AddAdditionalClaim) (*SubordinateAdditionalClaim, error)
	GetAdditionalClaim(subordinateDBID string, claimID string) (*SubordinateAdditionalClaim, error)
	UpdateAdditionalClaim(subordinateDBID string, claimID string, claim AddAdditionalClaim) (*SubordinateAdditionalClaim, error)
	DeleteAdditionalClaim(subordinateDBID string, claimID string) error
}
