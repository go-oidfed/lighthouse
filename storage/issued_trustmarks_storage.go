package storage

import (
	"time"

	"github.com/pkg/errors"
	"gorm.io/gorm"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// IssuedTrustMarkInstanceStorage provides GORM-based storage for issued trust mark instances.
type IssuedTrustMarkInstanceStorage struct {
	db *gorm.DB
}

// NewIssuedTrustMarkInstanceStorage creates a new IssuedTrustMarkInstanceStorage.
func NewIssuedTrustMarkInstanceStorage(db *gorm.DB) *IssuedTrustMarkInstanceStorage {
	return &IssuedTrustMarkInstanceStorage{db: db}
}

// Create records a new issued trust mark instance.
func (s *IssuedTrustMarkInstanceStorage) Create(instance *model.IssuedTrustMarkInstance) error {
	if instance.JTI == "" {
		return errors.New("JTI is required")
	}
	instance.CreatedAt = int(time.Now().Unix())
	instance.UpdatedAt = instance.CreatedAt
	if err := s.db.Create(instance).Error; err != nil {
		return errors.Wrap(err, "issued_trust_mark_instances: create failed")
	}
	return nil
}

// List returns the instances matching query, newest first (created_at DESC,
// jti), plus the total number of matches before limit/offset. The state
// filter is evaluated at query time against the revoked flag and expires_at.
func (s *IssuedTrustMarkInstanceStorage) List(
	query model.TrustMarkInstanceQuery,
) ([]model.IssuedTrustMarkInstance, int, error) {
	now := int(time.Now().Unix())
	db := s.db.Model(&model.IssuedTrustMarkInstance{})
	if query.TrustMarkType != "" {
		db = db.Where("trust_mark_type = ?", query.TrustMarkType)
	}
	if query.Subject != "" {
		db = db.Where("subject = ?", query.Subject)
	}
	switch query.State {
	case model.TrustMarkStatusActive:
		db = db.Where("revoked = ? AND (expires_at = 0 OR expires_at > ?)", false, now)
	case model.TrustMarkStatusRevoked:
		db = db.Where("revoked = ?", true)
	case model.TrustMarkStatusExpired:
		db = db.Where("revoked = ? AND expires_at != 0 AND expires_at <= ?", false, now)
	}

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, errors.Wrap(err, "issued_trust_mark_instances: count failed")
	}

	limit := query.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	if query.Offset < 0 {
		query.Offset = 0
	}

	var instances []model.IssuedTrustMarkInstance
	if err := db.Order("created_at DESC").Order("jti").
		Limit(limit).Offset(query.Offset).Find(&instances).Error; err != nil {
		return nil, 0, errors.Wrap(err, "issued_trust_mark_instances: list failed")
	}
	return instances, int(total), nil
}

// GetByJTI retrieves an instance by its JTI (JWT ID).
func (s *IssuedTrustMarkInstanceStorage) GetByJTI(jti string) (*model.IssuedTrustMarkInstance, error) {
	var instance model.IssuedTrustMarkInstance
	if err := s.db.Where("jti = ?", jti).First(&instance).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, model.NotFoundErrorFmt("trust mark instance not found: %s", jti)
		}
		return nil, errors.Wrap(err, "issued_trust_mark_instances: get by JTI failed")
	}
	return &instance, nil
}

// Revoke marks a trust mark instance as revoked.
func (s *IssuedTrustMarkInstanceStorage) Revoke(jti string) error {
	result := s.db.Model(&model.IssuedTrustMarkInstance{}).
		Where("jti = ?", jti).
		Updates(map[string]any{
			"revoked":    true,
			"updated_at": int(time.Now().Unix()),
		})
	if result.Error != nil {
		return errors.Wrap(result.Error, "issued_trust_mark_instances: revoke failed")
	}
	if result.RowsAffected == 0 {
		return model.NotFoundErrorFmt("trust mark instance not found: %s", jti)
	}
	return nil
}

// RevokeBySubjectID revokes all instances for a given TrustMarkSubjectID.
// Returns the number of revoked instances.
func (s *IssuedTrustMarkInstanceStorage) RevokeBySubjectID(subjectID uint) (int64, error) {
	result := s.db.Model(&model.IssuedTrustMarkInstance{}).
		Where("trust_mark_subject_id = ? AND revoked = ?", subjectID, false).
		Updates(map[string]any{
			"revoked":    true,
			"updated_at": int(time.Now().Unix()),
		})
	if result.Error != nil {
		return 0, errors.Wrap(result.Error, "issued_trust_mark_instances: revoke by subject ID failed")
	}
	return result.RowsAffected, nil
}

// GetStatus returns the status of a trust mark instance.
// Status is determined by: revoked flag, expiration time, and existence.
func (s *IssuedTrustMarkInstanceStorage) GetStatus(jti string) (model.TrustMarkInstanceStatus, error) {
	instance, err := s.GetByJTI(jti)
	if err != nil {
		var notFound model.NotFoundError
		if errors.As(err, &notFound) {
			// Not found means we don't know about this trust mark
			return "", err
		}
		return "", err
	}

	// Check revocation first
	if instance.Revoked {
		return model.TrustMarkStatusRevoked, nil
	}

	// Check expiration
	if instance.ExpiresAt > 0 && int(time.Now().Unix()) > instance.ExpiresAt {
		return model.TrustMarkStatusExpired, nil
	}

	return model.TrustMarkStatusActive, nil
}

// ListBySubject returns all instances for a given trust mark type and subject.
func (s *IssuedTrustMarkInstanceStorage) ListBySubject(trustMarkType, entityID string) ([]model.IssuedTrustMarkInstance, error) {
	var instances []model.IssuedTrustMarkInstance
	if err := s.db.Where("trust_mark_type = ? AND subject = ?", trustMarkType, entityID).
		Order("created_at DESC").
		Find(&instances).Error; err != nil {
		return nil, errors.Wrap(err, "issued_trust_mark_instances: list by subject failed")
	}
	return instances, nil
}

// ListActiveSubjects returns distinct entity IDs that have valid (non-revoked, non-expired)
// trust marks for the given trust mark type. Used by the trust marked entities listing endpoint.
func (s *IssuedTrustMarkInstanceStorage) ListActiveSubjects(trustMarkType string) ([]string, error) {
	var subjects []string
	now := int(time.Now().Unix())
	err := s.db.Model(&model.IssuedTrustMarkInstance{}).
		Select("DISTINCT subject").
		Where("trust_mark_type = ? AND revoked = ? AND (expires_at = 0 OR expires_at > ?)",
			trustMarkType, false, now).
		Pluck("subject", &subjects).Error
	if err != nil {
		return nil, errors.Wrap(err, "issued_trust_mark_instances: list active subjects failed")
	}
	return subjects, nil
}

// HasActiveInstance checks if an entity has a valid (non-revoked, non-expired)
// trust mark instance for the given trust mark type.
func (s *IssuedTrustMarkInstanceStorage) HasActiveInstance(trustMarkType, entityID string) (bool, error) {
	var count int64
	now := int(time.Now().Unix())
	err := s.db.Model(&model.IssuedTrustMarkInstance{}).
		Where("trust_mark_type = ? AND subject = ? AND revoked = ? AND (expires_at = 0 OR expires_at > ?)",
			trustMarkType, entityID, false, now).
		Limit(1).
		Count(&count).Error
	if err != nil {
		return false, errors.Wrap(err, "issued_trust_mark_instances: has active instance failed")
	}
	return count > 0, nil
}

// DeleteExpired removes expired instances older than the given retention period.
// Returns the number of deleted records.
func (s *IssuedTrustMarkInstanceStorage) DeleteExpired(retentionDays int) (int64, error) {
	cutoff := int(time.Now().AddDate(0, 0, -retentionDays).Unix())
	result := s.db.Where("expires_at > 0 AND expires_at < ?", cutoff).
		Delete(&model.IssuedTrustMarkInstance{})
	if result.Error != nil {
		return 0, errors.Wrap(result.Error, "issued_trust_mark_instances: delete expired failed")
	}
	return result.RowsAffected, nil
}

// FindSubjectID looks up the TrustMarkSubjectID for a given trust mark type and entity.
// This is used to link issued instances to their subject records.
func (s *IssuedTrustMarkInstanceStorage) FindSubjectID(trustMarkType, entityID string) (uint, error) {
	var subject model.TrustMarkSubject
	err := s.db.
		Joins("JOIN trust_mark_specs ON trust_mark_specs.id = trust_mark_subjects.trust_mark_spec_id").
		Where("trust_mark_specs.trust_mark_type = ? AND trust_mark_subjects.entity_id = ?", trustMarkType, entityID).
		First(&subject).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Subject not found - this is OK, the trust mark may be issued without a subject record
			return 0, nil
		}
		return 0, errors.Wrap(err, "issued_trust_mark_instances: find subject ID failed")
	}
	return subject.ID, nil
}
