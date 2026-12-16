package storage

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/pkg/errors"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// SubordinateStorage implements the SubordinateStorageBackend interface
type SubordinateStorage struct {
	db *gorm.DB
}

// Add stores a model.ExtendedSubordinateInfo
func (s *SubordinateStorage) Add(info model.ExtendedSubordinateInfo) error {
	return s.db.Transaction(
		func(tx *gorm.DB) error {
			// Check if subordinate already exists (including soft-deleted)
			var existing model.ExtendedSubordinateInfo
			result := tx.Unscoped().Where("entity_id = ?", info.EntityID).First(&existing)
			if result.Error == nil {
				// Record exists
				if existing.DeletedAt.Valid {
					// Soft-deleted: reactivate it (behave as fresh creation)
					existing.DeletedAt = gorm.DeletedAt{}
					existing.Status = info.Status
					existing.Description = info.Description

					// Handle JWKS: delete old one if exists, create new if provided
					if existing.JWKSID != nil {
						if err := tx.Unscoped().Delete(&model.JWKS{}, *existing.JWKSID).Error; err != nil {
							return errors.Wrap(err, "failed to delete old JWKS")
						}
					}
					if info.JWKS.ID != 0 || (info.JWKS.Keys.Set != nil && info.JWKS.Keys.Len() > 0) {
						if err := tx.Create(&info.JWKS).Error; err != nil {
							return errors.Wrap(err, "failed to create new JWKS")
						}
						existing.JWKSID = &info.JWKS.ID
					} else {
						existing.JWKSID = nil
					}

					// Save reactivated subordinate
					if err := tx.Save(&existing).Error; err != nil {
						return errors.Wrap(err, "failed to reactivate subordinate")
					}

					// Delete old entity types and insert new ones
					if err := tx.Where(
						"subordinate_id = ?", existing.ID,
					).Delete(&model.SubordinateEntityType{}).Error; err != nil {
						return errors.Wrap(err, "failed to delete old entity types")
					}

					if len(info.SubordinateEntityTypes) > 0 {
						for i := range info.SubordinateEntityTypes {
							info.SubordinateEntityTypes[i].SubordinateID = existing.ID
						}
						if err := tx.Create(&info.SubordinateEntityTypes).Error; err != nil {
							return errors.Wrap(err, "failed to insert entity types")
						}
					}

					// Copy back the ID for the caller
					info.ID = existing.ID
					return nil
				}
				// Active record exists - return conflict
				return model.AlreadyExistsErrorFmt("subordinate with entity_id %s already exists", info.EntityID)
			}

			// No record exists - proceed with normal create

			// Save entity types separately to handle them with their own ON CONFLICT clause
			entityTypes := info.SubordinateEntityTypes
			info.SubordinateEntityTypes = nil // Prevent GORM from auto-creating associations

			// Create the subordinate info (without associations)
			if err := tx.Create(&info).Error; err != nil {
				return err
			}

			// Insert entity type rows separately
			if len(entityTypes) > 0 {
				for i := range entityTypes {
					entityTypes[i].SubordinateID = info.ID
				}
				if err := tx.Create(&entityTypes).Error; err != nil {
					return errors.Wrap(err, "failed to insert subordinate entity types")
				}
			}
			return nil
		},
	)
}

// Delete removes a subordinate
func (s *SubordinateStorage) Delete(entityID string) error {
	return s.db.Transaction(
		func(tx *gorm.DB) error {
			var info model.ExtendedSubordinateInfo
			if err := tx.Where("entity_id = ?", entityID).First(&info).Error; err != nil {
				return err
			}

			// Permanently delete associated JWKS if exists (must happen before clearing jwks_id)
			if info.JWKSID != nil {
				// First clear the foreign key reference to avoid FK constraint issues
				if err := tx.Model(&model.ExtendedSubordinateInfo{}).Where("id = ?", info.ID).Update(
					"jwks_id", nil,
				).Error; err != nil {
					return errors.Wrap(err, "failed to clear jwks_id")
				}
				// Then permanently delete the JWKS
				if err := tx.Unscoped().Delete(&model.JWKS{}, *info.JWKSID).Error; err != nil {
					return errors.Wrap(err, "failed to permanently delete JWKS")
				}
			}

			// Soft-delete subordinate
			return tx.Delete(&model.ExtendedSubordinateInfo{}, info.ID).Error
		},
	)
}

// DeleteByDBID removes a subordinate by primary key ID
func (s *SubordinateStorage) DeleteByDBID(id string) error {
	return s.db.Transaction(
		func(tx *gorm.DB) error {
			var info model.ExtendedSubordinateInfo
			if err := tx.First(&info, id).Error; err != nil {
				return err
			}

			// Permanently delete associated JWKS if exists (must happen before clearing jwks_id)
			if info.JWKSID != nil {
				// First clear the foreign key reference to avoid FK constraint issues
				if err := tx.Model(&model.ExtendedSubordinateInfo{}).Where("id = ?", info.ID).Update(
					"jwks_id", nil,
				).Error; err != nil {
					return errors.Wrap(err, "failed to clear jwks_id")
				}
				// Then permanently delete the JWKS
				if err := tx.Unscoped().Delete(&model.JWKS{}, *info.JWKSID).Error; err != nil {
					return errors.Wrap(err, "failed to permanently delete JWKS")
				}
			}

			// Soft-delete subordinate
			return tx.Delete(&model.ExtendedSubordinateInfo{}, id).Error
		},
	)
}

// UpdateStatus updates the status of a subordinate by entityID
func (s *SubordinateStorage) UpdateStatus(entityID string, status model.Status) error {
	return s.db.Transaction(
		func(tx *gorm.DB) error {
			var dbInfo model.ExtendedSubordinateInfo
			result := tx.Where("entity_id = ?", entityID).First(&dbInfo)
			if result.Error != nil {
				return model.NotFoundErrorFmt("failed to find entity: %s", result.Error)
			}

			// Update status
			dbInfo.Status = status
			return tx.Save(&dbInfo).Error
		},
	)
}

// Get retrieves a subordinate by entity ID
func (s *SubordinateStorage) Get(entityID string) (*model.ExtendedSubordinateInfo, error) {
	dbInfo, err := s.loadByEntityID(entityID)
	if err != nil {
		return nil, err
	}
	if dbInfo == nil {
		return nil, nil
	}
	if err := s.applyGeneralFallbacks(dbInfo); err != nil {
		return nil, err
	}
	return dbInfo, nil
}

// GetByDBID retrieves a subordinate by DB primary key
func (s *SubordinateStorage) GetByDBID(id string) (*model.ExtendedSubordinateInfo, error) {
	dbInfo, err := s.loadByDBID(id)
	if err != nil {
		return nil, err
	}
	if dbInfo == nil {
		return nil, nil
	}
	if err := s.applyGeneralFallbacks(dbInfo); err != nil {
		return nil, err
	}
	return dbInfo, nil
}

// GetByDBIDRaw retrieves a subordinate by DB primary key without applying
// general fallbacks. It returns exactly what is persisted for the subordinate.
// Write handlers must use this as the base for full-row updates so that
// fallback-resolved general values (metadata policy, metadata, constraints)
// are never silently materialized into the subordinate's own row.
func (s *SubordinateStorage) GetByDBIDRaw(id string) (*model.ExtendedSubordinateInfo, error) {
	return s.loadByDBID(id)
}

// loadByEntityID loads a subordinate row by entity ID with its associations,
// without applying general fallbacks. Returns nil if the record does not exist.
func (s *SubordinateStorage) loadByEntityID(entityID string) (*model.ExtendedSubordinateInfo, error) {
	var dbInfo model.ExtendedSubordinateInfo
	result := s.db.Where(
		"entity_id = ?", entityID,
	).Preload("SubordinateEntityTypes").Preload("SubordinateAdditionalClaims").Preload("JWKS").First(&dbInfo)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to find entity: %w", result.Error)
	}
	return &dbInfo, nil
}

// loadByDBID loads a subordinate row by DB primary key with its associations,
// without applying general fallbacks. Returns nil if the record does not exist.
func (s *SubordinateStorage) loadByDBID(id string) (*model.ExtendedSubordinateInfo, error) {
	var dbInfo model.ExtendedSubordinateInfo
	result := s.db.Preload("SubordinateEntityTypes").Preload("SubordinateAdditionalClaims").Preload("JWKS").First(
		&dbInfo, id,
	)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to find entity: %w", result.Error)
	}
	return &dbInfo, nil
}

// applyGeneralFallbacks fills in subordinate fields with general defaults from KV store
// when the subordinate-specific values are not set.
func (s *SubordinateStorage) applyGeneralFallbacks(info *model.ExtendedSubordinateInfo) error {
	kvStorage := KeyValueStorage{db: s.db}

	// Fallback for MetadataPolicy
	if info.MetadataPolicy == nil {
		if _, err := kvStorage.GetAs(
			model.KeyValueScopeSubordinateStatement,
			model.KeyValueKeyMetadataPolicy, &info.MetadataPolicy,
		); err != nil {
			return errors.Wrap(err, "failed to get general metadata policy")
		}
	}

	// Fallback for Metadata
	if info.Metadata == nil {
		if _, err := kvStorage.GetAs(
			model.KeyValueScopeSubordinateStatement,
			model.KeyValueKeyMetadata, &info.Metadata,
		); err != nil {
			return errors.Wrap(err, "failed to get general metadata")
		}
	}

	// Fallback for Constraints
	if info.Constraints == nil {
		if _, err := kvStorage.GetAs(
			model.KeyValueScopeSubordinateStatement,
			model.KeyValueKeyConstraints, &info.Constraints,
		); err != nil {
			return errors.Wrap(err, "failed to get general constraints")
		}
	}

	// Fallback for AdditionalClaims
	if len(info.SubordinateAdditionalClaims) == 0 {
		var generalClaims []model.SubordinateAdditionalClaim
		if _, err := kvStorage.GetAs(
			model.KeyValueScopeSubordinateStatement,
			model.KeyValueKeyAdditionalClaims, &generalClaims,
		); err != nil {
			return errors.Wrap(err, "failed to get general additional claims")
		}
		info.SubordinateAdditionalClaims = generalClaims
	}

	return nil
}

// Update updates the subordinate info by entityID
func (s *SubordinateStorage) Update(entityID string, info model.ExtendedSubordinateInfo) error {
	return s.db.Transaction(
		func(tx *gorm.DB) error {
			var dbInfo model.ExtendedSubordinateInfo
			result := tx.Unscoped().Where("entity_id = ?", entityID).First(&dbInfo)
			if result.Error != nil && !errors.Is(result.Error, gorm.ErrRecordNotFound) {
				return result.Error
			}

			// Soft-deleted: reactivate it, applying the incoming fields (mirrors Add).
			// DeleteByDBID permanently removed the old JWKS and nulled jwks_id, so a
			// fresh JWKS is created from info when provided.
			if result.Error == nil && dbInfo.DeletedAt.Valid {
				dbInfo.DeletedAt = gorm.DeletedAt{}
				dbInfo.Status = info.Status
				dbInfo.Description = info.Description
				dbInfo.Metadata = info.Metadata
				dbInfo.MetadataPolicy = info.MetadataPolicy
				dbInfo.Constraints = info.Constraints
				dbInfo.EnableJWKSUpdate = info.EnableJWKSUpdate
				dbInfo.JWKSPollInterval = info.JWKSPollInterval

				if info.JWKS.Keys.Set != nil && info.JWKS.Keys.Len() > 0 {
					if err := tx.Create(&info.JWKS).Error; err != nil {
						return errors.Wrap(err, "failed to create new JWKS")
					}
					dbInfo.JWKSID = &info.JWKS.ID
				} else {
					dbInfo.JWKSID = nil
				}

				if err := tx.Save(&dbInfo).Error; err != nil {
					return errors.Wrap(err, "failed to reactivate subordinate")
				}

				if err := tx.Where("subordinate_id = ?", dbInfo.ID).
					Delete(&model.SubordinateEntityType{}).Error; err != nil {
					return errors.Wrap(err, "failed to delete old entity types")
				}
				if len(info.SubordinateEntityTypes) > 0 {
					for i := range info.SubordinateEntityTypes {
						info.SubordinateEntityTypes[i].SubordinateID = dbInfo.ID
					}
					if err := tx.Create(&info.SubordinateEntityTypes).Error; err != nil {
						return errors.Wrap(err, "failed to insert entity types")
					}
				}

				info.ID = dbInfo.ID
				return nil
			}

			info.ID = dbInfo.ID

			// Save entity types separately to handle them with their own ON CONFLICT clause
			entityTypes := info.SubordinateEntityTypes
			info.SubordinateEntityTypes = nil // Prevent GORM from auto-creating associations

			// Upsert the subordinate info (without associations)
			if err := tx.Clauses(
				clause.OnConflict{
					Columns: []clause.Column{{Name: "entity_id"}},
					DoUpdates: clause.AssignmentColumns(
						[]string{
							"updated_at",
							"description",
							"status",
							"jwks_id",
							"metadata",
							"metadata_policy",
							"constraints",
							"enable_jwks_update",
							"jwks_poll_interval",
						},
					),
				},
			).Create(&info).Error; err != nil {
				return err
			}

			// Insert entity type rows separately
			if len(entityTypes) > 0 {
				for i := range entityTypes {
					entityTypes[i].SubordinateID = info.ID
				}
				// Use column-based conflict detection with DO NOTHING
				if err := tx.Clauses(
					clause.OnConflict{
						Columns: []clause.Column{
							{Name: "subordinate_id"},
							{Name: "entity_type"},
						},
						DoNothing: true,
					},
				).Create(&entityTypes).Error; err != nil {
					return errors.Wrap(err, "failed to insert subordinate entity types")
				}
			}
			return nil
		},
	)
}

// Enroll creates or updates a subordinate for the enrollment endpoints.
// Status, JWKS, and entity types are overwritten; all other persisted
// subordinate fields (description, metadata, metadata policy, constraints,
// refresh settings, additional claims) are preserved. A soft-deleted
// subordinate with the same entity ID is reactivated.
func (s *SubordinateStorage) Enroll(
	entityID string, status model.Status, jwks model.JWKS, entityTypes []model.SubordinateEntityType,
) error {
	return s.db.Transaction(
		func(tx *gorm.DB) error {
			var existing model.ExtendedSubordinateInfo
			result := tx.Unscoped().Where("entity_id = ?", entityID).First(&existing)
			if result.Error != nil && !errors.Is(result.Error, gorm.ErrRecordNotFound) {
				return errors.Wrap(result.Error, "failed to look up subordinate")
			}
			exists := result.Error == nil

			// Prepare replacement JWKS row. The old JWKS row is deleted after
			// the subordinate no longer references it.
			var oldJWKSID *uint
			if exists {
				oldJWKSID = existing.JWKSID
			}
			var newJWKSID *uint
			if jwks.Keys.Set != nil && jwks.Keys.Len() > 0 {
				newJWKS := jwks
				newJWKS.ID = 0
				newJWKS.CreatedAt = 0
				newJWKS.UpdatedAt = 0
				newJWKS.DeletedAt = gorm.DeletedAt{}
				if err := tx.Create(&newJWKS).Error; err != nil {
					return errors.Wrap(err, "failed to create new JWKS")
				}
				id := newJWKS.ID
				newJWKSID = &id
			}

			var subordinateID uint
			if exists {
				subordinateID = existing.ID
				// Overwrite only status, JWKS reference, and deletion state;
				// every other field stays as stored.
				updates := map[string]any{
					"deleted_at": nil,
					"status":     status,
					"jwks_id":    newJWKSID,
					"updated_at": time.Now().Unix(),
				}
				if err := tx.Unscoped().Model(&model.ExtendedSubordinateInfo{}).
					Where("id = ?", subordinateID).Updates(updates).Error; err != nil {
					return errors.Wrap(err, "failed to update subordinate for enrollment")
				}
			} else {
				record := model.ExtendedSubordinateInfo{
					BasicSubordinateInfo: model.BasicSubordinateInfo{
						EntityID: entityID,
						Status:   status,
					},
					JWKSID: newJWKSID,
				}
				if err := tx.Omit(
					"JWKS", "SubordinateEntityTypes", "SubordinateAdditionalClaims",
				).Create(&record).Error; err != nil {
					return errors.Wrap(err, "failed to create subordinate for enrollment")
				}
				subordinateID = record.ID
			}

			if oldJWKSID != nil && (newJWKSID == nil || *newJWKSID != *oldJWKSID) {
				if err := tx.Unscoped().Delete(&model.JWKS{}, *oldJWKSID).Error; err != nil {
					return errors.Wrap(err, "failed to delete old JWKS")
				}
			}

			// Replace the full entity type set.
			if err := tx.Where("subordinate_id = ?", subordinateID).
				Delete(&model.SubordinateEntityType{}).Error; err != nil {
				return errors.Wrap(err, "failed to delete old entity types")
			}
			if len(entityTypes) > 0 {
				seen := make(map[string]struct{}, len(entityTypes))
				rows := make([]model.SubordinateEntityType, 0, len(entityTypes))
				for _, et := range entityTypes {
					if et.EntityType == "" {
						continue
					}
					if _, dup := seen[et.EntityType]; dup {
						continue
					}
					seen[et.EntityType] = struct{}{}
					rows = append(rows, model.SubordinateEntityType{
						SubordinateID: subordinateID,
						EntityType:    et.EntityType,
					})
				}
				if len(rows) > 0 {
					if err := tx.Create(&rows).Error; err != nil {
						return errors.Wrap(err, "failed to insert subordinate entity types")
					}
				}
			}
			return nil
		},
	)
}

// UpdateStatusByDBID updates status by DB primary key
func (s *SubordinateStorage) UpdateStatusByDBID(id string, status model.Status) error {
	return s.db.Transaction(
		func(tx *gorm.DB) error {
			var info model.ExtendedSubordinateInfo
			if err := tx.First(&info, id).Error; err != nil {
				return errors.Wrap(err, "failed to find subordinate by id")
			}
			info.Status = status
			return tx.Save(&info).Error
		},
	)
}

// TransitionStatusByDBID sets the status of the subordinate with DB primary
// key id to "to" only if its current status is "from", in one conditional
// UPDATE, and reports whether a row changed. Concurrent transitions out of
// the same status therefore cannot both succeed.
func (s *SubordinateStorage) TransitionStatusByDBID(id string, from, to model.Status) (bool, error) {
	res := s.db.Model(&model.ExtendedSubordinateInfo{}).
		Where("id = ? AND status = ?", id, from).
		Update("status", to)
	if res.Error != nil {
		return false, errors.Wrap(res.Error, "failed to transition subordinate status")
	}
	return res.RowsAffected > 0, nil
}

// UpdateJWKSByDBID updates the JWKS for a subordinate by DB primary key.
// If the subordinate has no JWKS yet, one is created and linked.
// Returns the updated JWKS with correct ID.
func (s *SubordinateStorage) UpdateJWKSByDBID(id string, jwks model.JWKS) (*model.JWKS, error) {
	var resultJWKS *model.JWKS
	err := s.db.Transaction(
		func(tx *gorm.DB) error {
			var info model.ExtendedSubordinateInfo
			if err := tx.Preload("JWKS").First(&info, id).Error; err != nil {
				return errors.Wrap(err, "failed to find subordinate by id")
			}

			if info.JWKSID == nil {
				// No JWKS exists yet, create a new one
				if err := tx.Create(&jwks).Error; err != nil {
					return errors.Wrap(err, "failed to create JWKS")
				}
				info.JWKSID = &jwks.ID
				info.JWKS = jwks
				if err := tx.Save(&info).Error; err != nil {
					return errors.Wrap(err, "failed to link JWKS to subordinate")
				}
			} else {
				// JWKS exists, update its keys
				info.JWKS.Keys = jwks.Keys
				if err := tx.Save(&info.JWKS).Error; err != nil {
					return errors.Wrap(err, "failed to update JWKS")
				}
			}
			resultJWKS = &info.JWKS
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	return resultJWKS, nil
}

// GetAll returns all subordinates
func (s *SubordinateStorage) GetAll() ([]model.BasicSubordinateInfo, error) {
	var infos []model.ExtendedSubordinateInfo
	if err := s.db.Preload("SubordinateEntityTypes").Preload("SubordinateAdditionalClaims").Find(&infos).Error; err != nil {
		return nil, errors.Wrap(err, "failed to get all subordinates")
	}
	basics := make([]model.BasicSubordinateInfo, len(infos))
	for i := range infos {
		basics[i] = infos[i].BasicSubordinateInfo
		basics[i].SubordinateEntityTypes = infos[i].SubordinateEntityTypes
	}
	return basics, nil
}

// ListEnabledForJWKSRefresh returns all subordinates with EnableJWKSUpdate=true,
// with their JWKS preloaded. Used by the subordinate JWKS refresher.
func (s *SubordinateStorage) ListEnabledForJWKSRefresh() ([]model.ExtendedSubordinateInfo, error) {
	var infos []model.ExtendedSubordinateInfo
	if err := s.db.Where(
		"enable_jwks_update = ?", true,
	).Preload("SubordinateEntityTypes").Preload("JWKS").Find(&infos).Error; err != nil {
		return nil, errors.Wrap(err, "failed to list subordinates with jwks refresh enabled")
	}
	return infos, nil
}

// UpdateJWKSByEntityID updates the JWKS for a subordinate by entity ID. If the
// subordinate has no JWKS yet, one is created and linked.
func (s *SubordinateStorage) UpdateJWKSByEntityID(entityID string, jwks model.JWKS) error {
	var info model.ExtendedSubordinateInfo
	if err := s.db.Where("entity_id = ?", entityID).Preload("JWKS").First(&info).Error; err != nil {
		return errors.Wrap(err, "failed to find subordinate by entity_id")
	}
	_, err := s.UpdateJWKSByDBID(fmt.Sprintf("%d", info.ID), jwks)
	return err
}

// GetByStatus returns all subordinates with a specific status
func (s *SubordinateStorage) GetByStatus(status model.Status) ([]model.BasicSubordinateInfo, error) {
	var infos []model.ExtendedSubordinateInfo
	if err := s.db.Where(
		"status = ?", status,
	).Preload("SubordinateEntityTypes").Preload("SubordinateAdditionalClaims").Find(&infos).Error; err != nil {
		return nil, errors.Wrap(err, "failed to get subordinates by status")
	}
	basics := make([]model.BasicSubordinateInfo, len(infos))
	for i := range infos {
		basics[i] = infos[i].BasicSubordinateInfo
		basics[i].SubordinateEntityTypes = infos[i].SubordinateEntityTypes
	}
	return basics, nil
}
func (s *SubordinateStorage) GetByEntityTypes(entityTypes []string) ([]model.BasicSubordinateInfo, error) {
	ids, err := s.buildEntityTypeJoin(nil, entityTypes, true)
	if err != nil {
		return nil, err
	}
	return s.fetchByIDsBasic(ids)
}

func (s *SubordinateStorage) GetByAnyEntityType(entityTypes []string) ([]model.BasicSubordinateInfo, error) {
	ids, err := s.buildEntityTypeJoin(nil, entityTypes, false)
	if err != nil {
		return nil, err
	}
	return s.fetchByIDsBasic(ids)
}

// GetByStatusAndEntityTypes returns subordinates matching both the specified status and all entity types
func (s *SubordinateStorage) GetByStatusAndEntityTypes(
	status model.Status, entityTypes []string,
) ([]model.BasicSubordinateInfo, error) {
	ids, err := s.buildEntityTypeJoin(&status, entityTypes, true)
	if err != nil {
		return nil, err
	}
	if ids == nil { // means only status filtering requested
		return s.GetByStatus(status)
	}
	return s.fetchByIDsBasic(ids)
}

// GetByStatusOrEntityTypes returns subordinates matching status and any of the entity types
func (s *SubordinateStorage) GetByStatusAndAnyEntityType(
	status model.Status, entityTypes []string,
) ([]model.BasicSubordinateInfo, error) {
	ids, err := s.buildEntityTypeJoin(&status, entityTypes, false)
	if err != nil {
		return nil, err
	}
	if ids == nil { // only status filtering requested
		return s.GetByStatus(status)
	}
	return s.fetchByIDsBasic(ids)
}

// buildEntityTypeJoin returns matching subordinate IDs for a given optional status and entity types filter.
// If status is provided and entityTypes is empty, returns nil IDs to signal status-only filtering.
func (s *SubordinateStorage) buildEntityTypeJoin(status *model.Status, entityTypes []string, requireAll bool) (
	[]uint, error,
) {
	if len(entityTypes) == 0 {
		if status == nil {
			return []uint{}, nil
		}
		return nil, nil // status-only; caller can route to GetByStatus
	}
	subTable := s.db.NamingStrategy.TableName("subordinates")
	joinTable := s.db.NamingStrategy.TableName("subordinate_entity_types")
	db := s.db.Table(subTable + " as s").Joins("JOIN " + joinTable + " as setypes ON setypes.subordinate_id = s.id")
	if status != nil {
		db = db.Where("s.status = ?", *status)
	}
	db = db.Where("setypes.entity_type IN ?", entityTypes)
	if requireAll {
		db = db.Select("s.id").Group("s.id").Having("COUNT(DISTINCT setypes.entity_type) = ?", len(entityTypes))
	} else {
		db = db.Select("DISTINCT s.id")
	}
	var ids []uint
	if err := db.Pluck("s.id", &ids).Error; err != nil {
		return nil, errors.Wrap(err, "failed to query subordinate ids by entity types")
	}
	return ids, nil
}

// fetchByIDs loads ExtendedSubordinateInfo rows by primary keys with entity types preloaded.
func (s *SubordinateStorage) fetchByIDs(ids []uint) ([]model.ExtendedSubordinateInfo, error) {
	if len(ids) == 0 {
		return []model.ExtendedSubordinateInfo{}, nil
	}
	var infos []model.ExtendedSubordinateInfo
	if err := s.db.Where(
		"id IN ?", ids,
	).Preload("SubordinateEntityTypes").Preload("SubordinateAdditionalClaims").Find(&infos).Error; err != nil {
		return nil, errors.Wrap(err, "failed to load subordinates by ids")
	}
	return infos, nil
}

// fetchByIDsBasic loads rows and returns only BasicSubordinateInfo slices.
func (s *SubordinateStorage) fetchByIDsBasic(ids []uint) ([]model.BasicSubordinateInfo, error) {
	infos, err := s.fetchByIDs(ids)
	if err != nil {
		return nil, err
	}
	basics := make([]model.BasicSubordinateInfo, len(infos))
	for i := range infos {
		basics[i] = infos[i].BasicSubordinateInfo
		basics[i].SubordinateEntityTypes = infos[i].SubordinateEntityTypes
	}
	return basics, nil
}

// Load is a no-op for GORM storage
func (*SubordinateStorage) Load() error { return nil }

// ListAdditionalClaims returns all additional claims for a subordinate.
func (s *SubordinateStorage) ListAdditionalClaims(subordinateDBID string) ([]model.SubordinateAdditionalClaim, error) {
	subID, err := s.parseSubordinateID(subordinateDBID)
	if err != nil {
		return nil, err
	}
	var claims []model.SubordinateAdditionalClaim
	if err := s.db.Where("subordinate_id = ?", subID).Find(&claims).Error; err != nil {
		return nil, errors.Wrap(err, "failed to list additional claims")
	}
	return claims, nil
}

// SetAdditionalClaims replaces all additional claims for a subordinate.
func (s *SubordinateStorage) SetAdditionalClaims(
	subordinateDBID string, claims []model.AddAdditionalClaim,
) ([]model.SubordinateAdditionalClaim, error) {
	subID, err := s.parseSubordinateID(subordinateDBID)
	if err != nil {
		return nil, err
	}
	// Verify subordinate exists
	if _, err := s.verifySubordinateExists(subID); err != nil {
		return nil, err
	}

	var result []model.SubordinateAdditionalClaim
	err = s.db.Transaction(
		func(tx *gorm.DB) error {
			// Delete existing claims
			if err := tx.Unscoped().Where(
				"subordinate_id = ?", subID,
			).Delete(&model.SubordinateAdditionalClaim{}).Error; err != nil {
				return errors.Wrap(err, "failed to delete existing claims")
			}
			// Insert new claims
			if len(claims) == 0 {
				return nil
			}
			rows := make([]model.SubordinateAdditionalClaim, len(claims))
			for i, c := range claims {
				rows[i] = model.SubordinateAdditionalClaim{
					SubordinateID: subID,
					Claim:         c.Claim,
					Value:         c.Value,
					Crit:          c.Crit,
				}
			}
			if err := tx.Create(&rows).Error; err != nil {
				return errors.Wrap(err, "failed to insert claims")
			}
			result = rows
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	return result, nil
}

// CreateAdditionalClaim creates a single additional claim for a subordinate.
func (s *SubordinateStorage) CreateAdditionalClaim(
	subordinateDBID string, claim model.AddAdditionalClaim,
) (*model.SubordinateAdditionalClaim, error) {
	subID, err := s.parseSubordinateID(subordinateDBID)
	if err != nil {
		return nil, err
	}
	// Verify subordinate exists
	if _, err := s.verifySubordinateExists(subID); err != nil {
		return nil, err
	}

	row := model.SubordinateAdditionalClaim{
		SubordinateID: subID,
		Claim:         claim.Claim,
		Value:         claim.Value,
		Crit:          claim.Crit,
	}
	if err := s.db.Create(&row).Error; err != nil {
		if isUniqueConstraintErr(err) {
			return nil, model.AlreadyExistsErrorFmt("claim %q already exists for this subordinate", claim.Claim)
		}
		return nil, errors.Wrap(err, "failed to create additional claim")
	}
	return &row, nil
}

// GetAdditionalClaim retrieves a single additional claim by ID for a subordinate.
func (s *SubordinateStorage) GetAdditionalClaim(
	subordinateDBID string, claimID string,
) (*model.SubordinateAdditionalClaim, error) {
	subID, err := s.parseSubordinateID(subordinateDBID)
	if err != nil {
		return nil, err
	}
	var row model.SubordinateAdditionalClaim
	result := s.db.Where("subordinate_id = ? AND id = ?", subID, claimID).First(&row)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return nil, model.NotFoundError("additional claim not found")
		}
		return nil, errors.Wrap(result.Error, "failed to get additional claim")
	}
	return &row, nil
}

// UpdateAdditionalClaim updates an existing additional claim for a subordinate.
func (s *SubordinateStorage) UpdateAdditionalClaim(
	subordinateDBID string, claimID string, claim model.AddAdditionalClaim,
) (*model.SubordinateAdditionalClaim, error) {
	subID, err := s.parseSubordinateID(subordinateDBID)
	if err != nil {
		return nil, err
	}
	var row model.SubordinateAdditionalClaim
	err = s.db.Transaction(
		func(tx *gorm.DB) error {
			result := tx.Where("subordinate_id = ? AND id = ?", subID, claimID).First(&row)
			if result.Error != nil {
				if errors.Is(result.Error, gorm.ErrRecordNotFound) {
					return model.NotFoundError("additional claim not found")
				}
				return errors.Wrap(result.Error, "failed to find additional claim")
			}
			// Check if claim name is changing and would conflict
			if claim.Claim != "" && claim.Claim != row.Claim {
				var existing model.SubordinateAdditionalClaim
				if err := tx.Where(
					"subordinate_id = ? AND claim = ? AND id != ?", subID, claim.Claim, row.ID,
				).First(&existing).Error; err == nil {
					return model.AlreadyExistsErrorFmt("claim %q already exists for this subordinate", claim.Claim)
				}
				row.Claim = claim.Claim
			}
			row.Value = claim.Value
			row.Crit = claim.Crit
			if err := tx.Save(&row).Error; err != nil {
				return errors.Wrap(err, "failed to update additional claim")
			}
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// DeleteAdditionalClaim deletes an additional claim for a subordinate.
func (s *SubordinateStorage) DeleteAdditionalClaim(subordinateDBID string, claimID string) error {
	subID, err := s.parseSubordinateID(subordinateDBID)
	if err != nil {
		return err
	}
	result := s.db.Where("subordinate_id = ? AND id = ?", subID, claimID).Delete(&model.SubordinateAdditionalClaim{})
	if result.Error != nil {
		return errors.Wrap(result.Error, "failed to delete additional claim")
	}
	if result.RowsAffected == 0 {
		return model.NotFoundError("additional claim not found")
	}
	return nil
}

// parseSubordinateID parses the subordinate DB ID string to uint.
func (*SubordinateStorage) parseSubordinateID(subordinateDBID string) (uint, error) {
	var subID uint
	if _, err := fmt.Sscanf(subordinateDBID, "%d", &subID); err != nil {
		return 0, model.NotFoundErrorFmt("invalid subordinate ID: %s", subordinateDBID)
	}
	return subID, nil
}

// verifySubordinateExists checks if a subordinate with the given ID exists.
func (s *SubordinateStorage) verifySubordinateExists(subID uint) (*model.ExtendedSubordinateInfo, error) {
	var info model.ExtendedSubordinateInfo
	if err := s.db.First(&info, subID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, model.NotFoundError("subordinate not found")
		}
		return nil, errors.Wrap(err, "failed to verify subordinate exists")
	}
	return &info, nil
}

// isUniqueConstraintErr checks if an error is a unique constraint violation.
func isUniqueConstraintErr(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	// Check for common unique constraint error patterns across databases
	return contains(errStr, "UNIQUE constraint") || // SQLite
		contains(errStr, "duplicate key") || // PostgreSQL
		contains(errStr, "Duplicate entry") // MySQL
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || s != "" && containsHelper(s, substr))
}

func containsHelper(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
