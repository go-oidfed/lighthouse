package adminapi

// v2 /subordinates/config aggregate: the general subordinate statement
// settings (lifetime, additional claims with their critical claim names,
// constraints, metadata policies). Like the entity-configuration aggregate, it
// is a translation layer over the existing per-piece KV storage
// (KeyValueScopeSubordinateStatement), so the legacy granular routes stay the
// canonical writers and the aggregate round-trips with them.

import (
	"encoding/json"
	"strconv"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage"
	smodel "github.com/go-oidfed/lighthouse/storage/model"
)

// subordinateConfig is the v2 /subordinates/config aggregate: the general
// subordinate statement lifetime, the additional custom claims with their
// critical claim names, and the general constraints and metadata policies.
type subordinateConfig struct {
	Lifetime         int64                           `json:"lifetime"`
	AdditionalClaims map[string]any                  `json:"additional_claims"`
	Crit             []string                        `json:"crit"`
	Constraints      *oidfed.ConstraintSpecification `json:"constraints"`
	MetadataPolicy   oidfed.MetadataPolicies         `json:"metadata_policy"`
}

// subordinateConfigHandlers serves the /subordinates/config aggregate over KV.
// Writes go through storages.InTransaction so the four config pieces land
// atomically.
type subordinateConfigHandlers struct {
	storages *smodel.Backends
}

// cloneSubConfig deep-copies a subordinate config aggregate via JSON
// round-trip, so a before-snapshot taken from an assemble() pointer stays
// independent of later in-place edits to the original.
func cloneSubConfig(src *subordinateConfig) (*subordinateConfig, error) {
	b, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	var c subordinateConfig
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

const subCfgScope = smodel.KeyValueScopeSubordinateStatement

// assemble reads the four config pieces from their canonical KV storage.
func (h *subordinateConfigHandlers) assemble() (*subordinateConfig, error) {
	cfg := &subordinateConfig{
		AdditionalClaims: map[string]any{},
		MetadataPolicy:   oidfed.MetadataPolicies{},
	}

	var seconds int
	if found, err := h.storages.KV.GetAs(subCfgScope, smodel.KeyValueKeyLifetime, &seconds); err == nil && found && seconds > 0 {
		cfg.Lifetime = int64(seconds)
	} else {
		cfg.Lifetime = int64(storage.DefaultSubordinateStatementLifetime.Seconds())
	}

	csStore := &generalConstraintsStore{kv: h.storages.KV}
	if cs, found, err := csStore.load(); err != nil {
		return nil, err
	} else if found {
		cfg.Constraints = cs
	}

	mpStore := &generalMetadataPolicyStore{kv: h.storages.KV}
	if mp, found, err := mpStore.load(); err != nil {
		return nil, err
	} else if found {
		cfg.MetadataPolicy = *mp
	}

	claims, err := loadGeneralAdditionalClaims(h.storages.KV)
	if err != nil {
		return nil, err
	}
	for _, c := range claims {
		cfg.AdditionalClaims[c.Claim] = c.Value
		if c.Crit {
			cfg.Crit = append(cfg.Crit, c.Claim)
		}
	}
	return cfg, nil
}

// write persists the config pieces to their canonical KV storage. All four
// writes run inside one transaction so a partial failure cannot leave a mixed
// configuration.
func (h *subordinateConfigHandlers) write(cfg *subordinateConfig) error {
	seconds := cfg.Lifetime
	if seconds <= 0 {
		seconds = int64(storage.DefaultSubordinateStatementLifetime.Seconds())
	}

	claims := ecClaimsFromConfig(cfg.AdditionalClaims, cfg.Crit)
	rows := make([]generalAdditionalClaim, len(claims))
	for i, c := range claims {
		rows[i] = generalAdditionalClaim{ID: i + 1, Claim: c.Claim, Value: c.Value, Crit: c.Crit}
	}

	return h.storages.InTransaction(
		func(tx *smodel.Backends) error {
			if err := tx.KV.SetAny(subCfgScope, smodel.KeyValueKeyLifetime, int(seconds)); err != nil {
				return err
			}

			csStore := &generalConstraintsStore{kv: tx.KV}
			if err := csStore.save(cfg.Constraints); err != nil {
				return err
			}

			mpStore := &generalMetadataPolicyStore{kv: tx.KV}
			if err := mpStore.save(&cfg.MetadataPolicy); err != nil {
				return err
			}

			return saveGeneralAdditionalClaims(tx.KV, rows)
		},
	)
}

func (h *subordinateConfigHandlers) get(c fiber.Ctx) error {
	cfg, err := h.assemble()
	if err != nil {
		return serverError(c, err.Error())
	}
	return c.JSON(cfg)
}

// put is a full replacement: every editable field is written from the body;
// omitted fields reset to their default/empty value.
func (h *subordinateConfigHandlers) put(c fiber.Ctx) error {
	var req subordinateConfig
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

// patch applies an RFC 7386 merge patch: only fields present change; null
// resets a field; constraints and metadata policies merge recursively.
func (h *subordinateConfigHandlers) patch(c fiber.Ctx) error {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(c.Body(), &body); err != nil {
		return badRequest(c, "invalid body")
	}
	cur, err := h.assemble()
	if err != nil {
		return serverError(c, err.Error())
	}
	// assemble returns a pointer; copy it so the before-snapshot is not
	// mutated by the field merges below (which otherwise collapse data_before
	// onto data_after and hide the change from the audit log diff).
	before, err := cloneSubConfig(cur)
	if err != nil {
		return serverError(c, err.Error())
	}

	if raw, ok := body["lifetime"]; ok {
		if isJSONNull(raw) {
			cur.Lifetime = 0
		} else if v, err := strconv.ParseInt(string(raw), 10, 64); err == nil {
			cur.Lifetime = v
		} else {
			return badRequest(c, "invalid lifetime")
		}
	}
	if raw, ok := body["additional_claims"]; ok {
		if isJSONNull(raw) {
			cur.AdditionalClaims = map[string]any{}
		} else if err := json.Unmarshal(raw, &cur.AdditionalClaims); err != nil {
			return badRequest(c, "invalid additional_claims")
		}
	}
	if raw, ok := body["crit"]; ok {
		if isJSONNull(raw) {
			cur.Crit = nil
		} else if err := json.Unmarshal(raw, &cur.Crit); err != nil {
			return badRequest(c, "invalid crit")
		}
	}
	if raw, ok := body["constraints"]; ok {
		if isJSONNull(raw) {
			cur.Constraints = nil
		} else {
			merged, err := mergePatchObject[oidfed.ConstraintSpecification](cur.Constraints, raw)
			if err != nil {
				return badRequest(c, "invalid constraints")
			}
			cur.Constraints = merged
		}
	}
	if raw, ok := body["metadata_policy"]; ok {
		if isJSONNull(raw) {
			cur.MetadataPolicy = oidfed.MetadataPolicies{}
		} else {
			merged, err := mergePatchObject[oidfed.MetadataPolicies](&cur.MetadataPolicy, raw)
			if err != nil {
				return badRequest(c, "invalid metadata_policy")
			}
			cur.MetadataPolicy = *merged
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

func (h *subordinateConfigHandlers) reset(c fiber.Ctx) error {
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

// resetStorage removes every config piece, restoring defaults. All four
// deletes run inside one transaction so a partial failure cannot leave a mixed
// configuration.
func (h *subordinateConfigHandlers) resetStorage() error {
	return h.storages.InTransaction(
		func(tx *smodel.Backends) error {
			for _, key := range []string{
				smodel.KeyValueKeyLifetime,
				smodel.KeyValueKeyConstraints,
				smodel.KeyValueKeyMetadataPolicy,
				smodel.KeyValueKeyAdditionalClaims,
			} {
				if err := tx.KV.Delete(subCfgScope, key); err != nil {
					return err
				}
			}
			return nil
		},
	)
}

// registerSubordinateConfig mounts the /subordinates/config aggregate on g.
func registerSubordinateConfig(r fiber.Router, storages *smodel.Backends) {
	g := r.Group("/subordinates/config")
	withCacheWipe := g.Use(subordinateStatementsCacheInvalidationMiddleware(nil))

	h := &subordinateConfigHandlers{storages: storages}
	withCacheWipe.Get("/", h.get)
	withCacheWipe.Put("/", h.put)
	withCacheWipe.Patch("/", h.patch)
	withCacheWipe.Delete("/", h.reset)
}
