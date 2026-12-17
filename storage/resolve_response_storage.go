package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"

	"github.com/go-oidfed/lib"
	"github.com/pkg/errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/go-oidfed/lighthouse/storage/model"
)

const (
	resolveResponseFormatJSON = "json"
	resolveResponseFormatJWT  = "jwt"

	// resolveResponseDeleteChunk keeps per-statement placeholders well below
	// the MySQL/Postgres limits when pruning large keep sets.
	resolveResponseDeleteChunk = 500
)

// ProactiveResolveStore is a GORM-backed oidfed.ResolveResponseStorage.
type ProactiveResolveStore struct {
	db        *gorm.DB
	storeJSON bool
	storeJWT  bool
}

var _ oidfed.ResolveResponseStorage = (*ProactiveResolveStore)(nil)

func NewProactiveResolveStore(db *gorm.DB, storeJSON, storeJWT bool) *ProactiveResolveStore {
	return &ProactiveResolveStore{
		db:        db,
		storeJSON: storeJSON,
		storeJWT:  storeJWT,
	}
}

// responseHash is the deterministic key for a (subject, trust anchor, types)
// triple. Order-sensitive on types, like the former filesystem store's
// HashStruct key. Both formats of one triple share the hash.
func responseHash(subject, trustAnchor string, entityTypes []string) string {
	h := sha256.Sum256([]byte(subject + "\x00" + trustAnchor + "\x00" + strings.Join(entityTypes, "\x1f")))
	return hex.EncodeToString(h[:])
}

// WriteJSON persists the unsigned JSON response if enabled.
func (s *ProactiveResolveStore) WriteJSON(
	subject, trustAnchor string, types []string, res oidfed.ResolveResponse,
) error {
	if !s.storeJSON {
		return nil
	}
	data, err := json.Marshal(res)
	if err != nil {
		return errors.Wrap(err, "resolve_responses: marshal JSON response failed")
	}
	return s.upsert(subject, trustAnchor, types, resolveResponseFormatJSON, data)
}

// WriteJWT persists the signed JWT response if enabled.
func (s *ProactiveResolveStore) WriteJWT(
	subject, trustAnchor string, types []string, jwt func() ([]byte, error),
) error {
	if !s.storeJWT {
		return nil
	}
	data, err := jwt()
	if err != nil {
		return errors.Wrap(err, "resolve_responses: generate JWT payload failed")
	}
	return s.upsert(subject, trustAnchor, types, resolveResponseFormatJWT, data)
}

// ReadJSON reads the stored JSON response. A missing row is a cache miss and
// reports (nil, nil) so the caller resolves live.
func (s *ProactiveResolveStore) ReadJSON(subject, trustAnchor string, types []string) (*oidfed.ResolveResponse, error) {
	payload, err := s.read(subject, trustAnchor, types, resolveResponseFormatJSON)
	if err != nil || payload == nil {
		return nil, err
	}
	var res oidfed.ResolveResponse
	if err := json.Unmarshal(payload, &res); err != nil {
		return nil, errors.Wrap(err, "resolve_responses: unmarshal JSON response failed")
	}
	return &res, nil
}

// ReadJWT reads the stored JWT response. A missing row is a cache miss and
// reports (nil, nil) so the caller resolves live.
func (s *ProactiveResolveStore) ReadJWT(subject, trustAnchor string, types []string) ([]byte, error) {
	return s.read(subject, trustAnchor, types, resolveResponseFormatJWT)
}

// read returns the payload row for a (subject, trust anchor, types, format)
// key, or nil when the row does not exist.
func (s *ProactiveResolveStore) read(subject, trustAnchor string, types []string, format string) ([]byte, error) {
	var row model.ResolveResponse
	if err := s.db.Where("hash = ? AND format = ?", responseHash(subject, trustAnchor, types), format).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, errors.Wrap(err, "resolve_responses: read failed")
	}
	return row.Payload, nil
}

// Prune deletes rows for the trust anchor whose hash is not in the expected
// set, keeping both formats of every expected key (mirrors the filesystem
// store's prune). The keep set is matched against the anchor's stored hashes
// in two phases so statements never carry more than `resolveResponseDeleteChunk`
// placeholders, which per-chunk NOT IN deletes would not be able to do
// correctly (each pass would also remove keep rows of the other chunks).
func (s *ProactiveResolveStore) Prune(trustAnchor string, expected []oidfed.ResolveResponseKey) error {
	keep := make(map[string]struct{}, len(expected))
	for _, k := range expected {
		keep[responseHash(k.Subject, trustAnchor, k.Types)] = struct{}{}
	}
	var rows []model.ResolveResponse
	if err := s.db.Select("hash").Where("trust_anchor = ?", trustAnchor).Find(&rows).Error; err != nil {
		return errors.Wrap(err, "resolve_responses: prune: list failed")
	}
	stale := make([]string, 0, len(rows))
	for _, row := range rows {
		if _, ok := keep[row.Hash]; !ok {
			stale = append(stale, row.Hash)
		}
	}
	for i := 0; i < len(stale); i += resolveResponseDeleteChunk {
		end := min(i+resolveResponseDeleteChunk, len(stale))
		if err := s.db.Where("trust_anchor = ? AND hash IN ?", trustAnchor, stale[i:end]).
			Delete(&model.ResolveResponse{}).Error; err != nil {
			return errors.Wrap(err, "resolve_responses: prune: delete failed")
		}
	}
	return nil
}

// upsert writes or replaces the row for a (subject, trust anchor, types,
// format) key in one statement, so concurrent writers cannot duplicate it.
func (s *ProactiveResolveStore) upsert(
	subject, trustAnchor string, types []string, format string, payload []byte,
) error {
	row := model.ResolveResponse{
		Hash:        responseHash(subject, trustAnchor, types),
		Format:      format,
		TrustAnchor: trustAnchor,
		Payload:     payload,
	}
	return s.db.Clauses(
		clause.OnConflict{
			Columns: []clause.Column{
				{Name: "hash"},
				{Name: "format"},
			},
			DoUpdates: clause.AssignmentColumns(
				[]string{
					"payload",
					"trust_anchor",
					"updated_at",
				},
			),
		},
	).Create(&row).Error
}
