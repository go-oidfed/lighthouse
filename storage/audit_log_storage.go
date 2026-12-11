package storage

import (
	"github.com/pkg/errors"
	"gorm.io/gorm"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// AuditLogStorage implements the AdminEventStore interface using GORM.
type AuditLogStorage struct {
	db *gorm.DB
}

// NewAuditLogStorage creates a new AuditLogStorage.
func NewAuditLogStorage(db *gorm.DB) *AuditLogStorage {
	return &AuditLogStorage{db: db}
}

// Add creates a new audit log entry.
func (s *AuditLogStorage) Add(event model.AdminEvent) error {
	if err := s.db.Create(&event).Error; err != nil {
		return errors.Wrap(err, "admin_events: failed to create entry")
	}
	return nil
}

// List returns audit log entries matching the query options, ordered newest
// first, along with the total count matching the filters (before pagination).
func (s *AuditLogStorage) List(opts model.AuditLogQueryOpts) ([]model.AdminEvent, int64, error) {
	limit := opts.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	offset := max(opts.Offset, 0)

	query := s.db.Model(&model.AdminEvent{})

	if opts.Since != nil {
		query = query.Where("timestamp >= ?", *opts.Since)
	}
	if opts.Until != nil {
		query = query.Where("timestamp <= ?", *opts.Until)
	}
	if opts.Type != nil && *opts.Type != "" {
		query = query.Where("type = ?", *opts.Type)
	}
	if opts.ResourceType != nil && *opts.ResourceType != "" {
		query = query.Where("resource_type = ?", *opts.ResourceType)
	}
	if opts.ResourceID != nil && *opts.ResourceID != "" {
		query = query.Where("resource_id = ?", *opts.ResourceID)
	}
	if opts.Actor != nil && *opts.Actor != "" {
		query = query.Where("actor = ?", *opts.Actor)
	}
	if opts.AuthMethod != nil && *opts.AuthMethod != "" {
		query = query.Where("auth_method = ?", *opts.AuthMethod)
	}
	if opts.Outcome != nil && *opts.Outcome != "" {
		query = query.Where("outcome = ?", *opts.Outcome)
	}
	if len(opts.Groups) > 0 {
		query = query.Where("privilege_group IN ?", opts.Groups)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, errors.Wrap(err, "admin_events: failed to count entries")
	}

	var events []model.AdminEvent
	if err := query.Order("timestamp DESC, id DESC").
		Limit(limit).
		Offset(offset).
		Find(&events).Error; err != nil {
		return nil, 0, errors.Wrap(err, "admin_events: failed to list entries")
	}

	return events, total, nil
}
