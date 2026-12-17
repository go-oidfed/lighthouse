package adminapi

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage"
	smodel "github.com/go-oidfed/lighthouse/storage/model"
)

// entityConfigConfig is the v2 /entity-configuration/config aggregate: the
// statement lifetime, the additional custom claims with their critical claim
// names, the metadata, and the trust marks published in the entity
// configuration. It is a translation layer over the existing per-piece
// storage (KV lifetime/metadata keys, the additional-claims rows, and the
// published-trust-marks store), so the legacy granular routes stay the
// canonical writers and the aggregate round-trips with them.
type entityConfigConfig struct {
	Lifetime         int64                                 `json:"lifetime"`
	AdditionalClaims map[string]any                        `json:"additional_claims"`
	Crit             []string                              `json:"crit"`
	Metadata         map[string]map[string]json.RawMessage `json:"metadata"`
	TrustMarks       []smodel.PublishedTrustMark           `json:"trust_marks"`
}

// ecConfigHandlers serves the /entity-configuration/config aggregate.
type ecConfigHandlers struct {
	kv         smodel.KeyValueStore
	claims     smodel.AdditionalClaimsStore
	meta       *metadataStore
	trustMarks smodel.PublishedTrustMarksStore
}

// assemble reads all four config pieces from their canonical storage.
func (h *ecConfigHandlers) assemble() (*entityConfigConfig, error) {
	cfg := &entityConfigConfig{
		AdditionalClaims: map[string]any{},
		Metadata:         map[string]map[string]json.RawMessage{},
		TrustMarks:       []smodel.PublishedTrustMark{},
	}

	var seconds int
	if found, err := h.kv.GetAs(smodel.KeyValueScopeEntityConfiguration, smodel.KeyValueKeyLifetime, &seconds); err == nil && found && seconds > 0 {
		cfg.Lifetime = int64(seconds)
	} else {
		cfg.Lifetime = int64(storage.DefaultEntityConfigurationLifetime.Seconds())
	}

	if meta, err := h.meta.load(); err == nil {
		cfg.Metadata = meta
	}

	rows, err := h.claims.List()
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		cfg.AdditionalClaims[r.Claim] = r.Value
		if r.Crit {
			cfg.Crit = append(cfg.Crit, r.Claim)
		}
	}

	if h.trustMarks == nil {
		cfg.TrustMarks = []smodel.PublishedTrustMark{}
		return cfg, nil
	}
	tms, err := h.trustMarks.List()
	if err != nil {
		return nil, err
	}
	cfg.TrustMarks = tms
	return cfg, nil
}

func (h *ecConfigHandlers) get(c fiber.Ctx) error {
	cfg, err := h.assemble()
	if err != nil {
		return serverError(c, err.Error())
	}

	return c.JSON(cfg)
}

// write replaces the whole config from the in-memory representation, resetting
// the omitted pieces to their defaults.
func (h *ecConfigHandlers) write(cfg *entityConfigConfig) error {
	seconds := cfg.Lifetime
	if seconds <= 0 {
		seconds = int64(storage.DefaultEntityConfigurationLifetime.Seconds())
	}
	if err := h.kv.SetAny(smodel.KeyValueScopeEntityConfiguration, smodel.KeyValueKeyLifetime, int(seconds)); err != nil {
		return err
	}

	if err := h.meta.save(cfg.Metadata); err != nil {
		return err
	}

	claims := ecClaimsFromConfig(cfg.AdditionalClaims, cfg.Crit)
	if _, err := h.claims.Set(claims); err != nil {
		return err
	}

	return h.replaceTrustMarks(cfg.TrustMarks)
}

// replaceTrustMarks reconciles the published trust mark set to match tms. It
// removes entries that are no longer wanted, updates ones whose content
// changed in place (so their updated_at reflects the change), creates new
// entries, and — importantly — leaves unchanged entries untouched. Keeping
// unchanged rows stable means an unrelated entity configuration edit (e.g. a
// metadata change) does not bump every trust mark's updated_at or show phantom
// diffs in the audit log. It is a no-op when no trust marks store is
// configured.
func (h *ecConfigHandlers) replaceTrustMarks(tms []smodel.PublishedTrustMark) error {
	if h.trustMarks == nil {
		if len(tms) > 0 {
			return fmt.Errorf("trust marks store not configured")
		}
		return nil
	}
	existing, err := h.trustMarks.List()
	if err != nil {
		return err
	}
	existingByType := make(map[string]smodel.PublishedTrustMark, len(existing))
	for _, cur := range existing {
		existingByType[cur.TrustMarkType] = cur
	}
	desiredByType := make(map[string]smodel.PublishedTrustMark, len(tms))
	for _, tm := range tms {
		desiredByType[tm.TrustMarkType] = tm
	}

	// Remove entries no longer wanted (in existing order, which is stable).
	for _, cur := range existing {
		if _, ok := desiredByType[cur.TrustMarkType]; ok {
			continue
		}
		if err := h.trustMarks.Delete(strconv.FormatUint(uint64(cur.ID), 10)); err != nil {
			return err
		}
	}
	// Reconcile content of kept entries; unchanged ones are left in place.
	for _, cur := range existing {
		want, ok := desiredByType[cur.TrustMarkType]
		if !ok || sameTrustMark(cur, want) {
			continue
		}
		if _, err := h.trustMarks.Update(strconv.FormatUint(uint64(cur.ID), 10), smodel.AddTrustMark{
			TrustMarkType:      want.TrustMarkType,
			TrustMarkIssuer:    want.TrustMarkIssuer,
			TrustMark:          want.TrustMarkJWT,
			Refresh:            want.Refresh,
			MinLifetime:        want.MinLifetime,
			RefreshGracePeriod: want.RefreshGracePeriod,
			RefreshRateLimit:   want.RefreshRateLimit,
			SelfIssuanceSpec:   want.SelfIssuanceSpec,
		}); err != nil {
			return err
		}
	}
	// Create genuinely new entries, preserving the desired order.
	for _, tm := range tms {
		if _, existed := existingByType[tm.TrustMarkType]; existed {
			continue
		}
		if _, err := h.trustMarks.Create(smodel.AddTrustMark{
			TrustMarkType:      tm.TrustMarkType,
			TrustMarkIssuer:    tm.TrustMarkIssuer,
			TrustMark:          tm.TrustMarkJWT,
			Refresh:            tm.Refresh,
			MinLifetime:        tm.MinLifetime,
			RefreshGracePeriod: tm.RefreshGracePeriod,
			RefreshRateLimit:   tm.RefreshRateLimit,
			SelfIssuanceSpec:   tm.SelfIssuanceSpec,
		}); err != nil {
			return err
		}
	}
	return nil
}

// cloneECConfig deep-copies an entity config aggregate via JSON round-trip, so
// a before-snapshot taken from an assemble() pointer stays independent of later
// in-place edits to the original.
func cloneECConfig(src *entityConfigConfig) (*entityConfigConfig, error) {
	b, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	var c entityConfigConfig
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// sameTrustMark reports whether two published trust marks carry identical
// content, ignoring row metadata (id, created_at, updated_at, deleted_at).
func sameTrustMark(a, b smodel.PublishedTrustMark) bool {
	return a.TrustMarkType == b.TrustMarkType &&
		a.TrustMarkIssuer == b.TrustMarkIssuer &&
		a.TrustMarkJWT == b.TrustMarkJWT &&
		a.Refresh == b.Refresh &&
		a.MinLifetime == b.MinLifetime &&
		a.RefreshGracePeriod == b.RefreshGracePeriod &&
		a.RefreshRateLimit == b.RefreshRateLimit &&
		reflect.DeepEqual(a.SelfIssuanceSpec, b.SelfIssuanceSpec)
}

func (h *ecConfigHandlers) put(c fiber.Ctx) error {

	var req entityConfigConfig
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return badRequest(c, "invalid body")
	}
	before, err := h.assemble()
	if err != nil {
		return serverError(c, err.Error())
	}

	if err := h.write(&req); err != nil {
		return serverError(c, err.Error())
	}
	after, err := h.assemble()
	if err != nil {
		return serverError(c, err.Error())
	}
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, after)
	return c.JSON(after)
}

func (h *ecConfigHandlers) patch(c fiber.Ctx) error {
	// Distinguish absent from null: decode the body as a raw map.
	var body map[string]json.RawMessage
	if err := json.Unmarshal(c.Body(), &body); err != nil {
		return badRequest(c, "invalid body")
	}
	cur, err := h.assemble()
	if err != nil {
		return serverError(c, err.Error())
	}
	// assemble returns a pointer; copy it so the before-snapshot is not
	// mutated by the merge below (previously both before and after ended up
	// identical, hiding the change from the audit log diff).
	before, err := cloneECConfig(cur)
	if err != nil {
		return serverError(c, err.Error())
	}

	// Lifetime
	if raw, ok := body["lifetime"]; ok {
		if isJSONNull(raw) {
			cur.Lifetime = 0
		} else if v, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
			cur.Lifetime = v
		} else {
			return badRequest(c, "invalid lifetime")
		}
	}
	// Additional claims (replace whole map when present)
	if raw, ok := body["additional_claims"]; ok {
		if isJSONNull(raw) {
			cur.AdditionalClaims = map[string]any{}
		} else if err := json.Unmarshal(raw, &cur.AdditionalClaims); err != nil {
			return badRequest(c, "invalid additional_claims")
		}
	}
	// Crit (replace when present)
	if raw, ok := body["crit"]; ok {
		if isJSONNull(raw) {
			cur.Crit = nil
		} else if err := json.Unmarshal(raw, &cur.Crit); err != nil {
			return badRequest(c, "invalid crit")
		}
	}
	// Metadata: reserved objects merge recursively (RFC 7386); null clears.
	if raw, ok := body["metadata"]; ok {
		if isJSONNull(raw) {
			cur.Metadata = map[string]map[string]json.RawMessage{}
		} else {
			merged, err := mergeECMetadata(cur.Metadata, raw)
			if err != nil {
				return badRequest(c, "invalid metadata")
			}
			cur.Metadata = merged
		}
	}
	// Trust marks: replace when present; null clears.
	if raw, ok := body["trust_marks"]; ok {
		if isJSONNull(raw) {
			cur.TrustMarks = nil
		} else if err := json.Unmarshal(raw, &cur.TrustMarks); err != nil {
			return badRequest(c, "invalid trust_marks")
		}
	}

	if err := h.write(cur); err != nil {
		return serverError(c, err.Error())
	}
	after, err := h.assemble()
	if err != nil {
		return serverError(c, err.Error())
	}
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, after)
	return c.JSON(after)
}

func (h *ecConfigHandlers) reset(c fiber.Ctx) error {
	before, err := h.assemble()
	if err != nil {
		return serverError(c, err.Error())
	}
	if err := h.resetStorage(); err != nil {
		return serverError(c, err.Error())
	}
	SetAuditDataBefore(c, before)
	return c.SendStatus(fiber.StatusNoContent)
}

// resetStorage clears every config piece back to its default.
func (h *ecConfigHandlers) resetStorage() error {
	if err := h.kv.Delete(smodel.KeyValueScopeEntityConfiguration, smodel.KeyValueKeyLifetime); err != nil {
		return err
	}
	if err := h.meta.save(map[string]map[string]json.RawMessage{}); err != nil {
		return err
	}
	if _, err := h.claims.Set(nil); err != nil {
		return err
	}
	return h.replaceTrustMarks(nil)
}

func isJSONNull(raw json.RawMessage) bool {
	return string(raw) == "null"
}

// ecClaimsFromConfig maps an additional-claims object + crit list onto the
// row-based additional claims store. Claims listed in crit are marked critical.
func ecClaimsFromConfig(claims map[string]any, crit []string) []smodel.AddAdditionalClaim {
	out := make([]smodel.AddAdditionalClaim, 0, len(claims))
	for name, val := range claims {
		out = append(out, smodel.AddAdditionalClaim{
			Claim: name,
			Value: val,
			Crit:  critContains(crit, name),
		})
	}
	return out
}

func critContains(crit []string, name string) bool {
	for _, c := range crit {
		if c == name {
			return true
		}
	}
	return false
}

// mergeECMetadata merges the stored metadata with a PATCH metadata object.
// Reserved objects merge recursively per RFC 7386: present scalars/arrays
// replace; the top-level entity-type keys (federation_entity, ...) merge so a
// patch with a single entity type does not drop the others.
func mergeECMetadata(
	cur map[string]map[string]json.RawMessage, patch json.RawMessage,
) (map[string]map[string]json.RawMessage, error) {
	// Re-encode current metadata as map[string]any for the generic merge.
	curBytes, err := json.Marshal(cur)
	if err != nil {
		return nil, err
	}
	var base map[string]any
	if err := json.Unmarshal(curBytes, &base); err != nil {
		return nil, err
	}
	var p map[string]any
	if err := json.Unmarshal(patch, &p); err != nil {
		return nil, err
	}
	merged := mergeJSONMaps(base, p)
	out := map[string]map[string]json.RawMessage{}
	for k, v := range merged {
		if v == nil {
			continue
		}
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		inner := map[string]json.RawMessage{}
		if err := json.Unmarshal(b, &inner); err != nil {
			return nil, fmt.Errorf("metadata value for %q is not an object", k)
		}
		out[k] = inner
	}
	return out, nil
}
