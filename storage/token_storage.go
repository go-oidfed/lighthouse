package storage

import (
	"time"

	"gorm.io/gorm"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// TokenStorage implements model.TokenStore using GORM.
type TokenStorage struct {
	db *gorm.DB
}

// TokenStorage returns a TokenStorage backed by the storage's database.
func (s *Storage) TokenStorage() *TokenStorage {
	return &TokenStorage{db: s.db}
}

// Create stores the token.
func (s *TokenStorage) Create(t *model.Token) error {
	return s.db.Create(t).Error
}

// GetByHash returns the token with the given SHA-256 hash.
func (s *TokenStorage) GetByHash(hash []byte) (*model.Token, error) {
	var t model.Token
	if err := s.db.Where("token_hash = ?", hash).First(&t).Error; err != nil {
		return nil, model.NotFoundError("token not found")
	}
	return &t, nil
}

// Get returns the token with the given id.
func (s *TokenStorage) Get(id uint) (*model.Token, error) {
	var t model.Token
	if err := s.db.First(&t, id).Error; err != nil {
		return nil, model.NotFoundError("token not found")
	}
	return &t, nil
}

// List returns tokens matching the kind filter, without token hashes, newest
// first. A zero kind returns tokens of all kinds.
func (s *TokenStorage) List(kind string) ([]model.Token, error) {
	q := s.db.Model(&model.Token{}).Order("created_at DESC")
	if kind != "" {
		q = q.Where("kind = ?", kind)
	}
	var tokens []model.Token
	if err := q.Find(&tokens).Error; err != nil {
		return nil, err
	}
	for i := range tokens {
		tokens[i].TokenHash = nil
	}
	return tokens, nil
}

// Revoke marks the token revoked. It is a no-op when already revoked.
func (s *TokenStorage) Revoke(id uint) error {
	now := time.Now()
	res := s.db.Model(&model.Token{}).
		Where("id = ? AND revoked_at IS NULL", id).
		Update("revoked_at", now)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		// Either absent, or already revoked (idempotent).
		if _, err := s.Get(id); err != nil {
			return err
		}
	}
	return nil
}

// DeleteExpired removes revoked and expired tokens and returns the number
// removed.
func (s *TokenStorage) DeleteExpired() (int64, error) {
	res := s.db.Where(
		"revoked_at IS NOT NULL OR (expires_at IS NOT NULL AND expires_at < ?)",
		time.Now(),
	).Delete(&model.Token{})
	return res.RowsAffected, res.Error
}
