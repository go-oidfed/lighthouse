package adminapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// subordinatesBaseHandlers groups handlers for basic subordinate CRUD operations.
type subordinatesBaseHandlers struct {
	storages   model.Backends
	controller LighthouseController
}

type listSubordinatesRequest struct {
	Status     *model.Status `query:"-"`
	EntityType []string      `query:"entity_type"`
}

func (h *subordinatesBaseHandlers) list(c fiber.Ctx) error {
	var req listSubordinatesRequest
	if err := c.Bind().Query(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}

	if s := c.Query("status"); s != "" {
		st, err := model.ParseStatus(s)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(
				oidfed.ErrorInvalidRequest(fmt.Sprintf("invalid status: %s", err.Error())),
			)
		}
		req.Status = &st
	}

	var infos []model.BasicSubordinateInfo
	var err error

	switch {
	case req.EntityType != nil && req.Status != nil:
		infos, err = h.storages.Subordinates.GetByStatusAndAnyEntityType(*req.Status, req.EntityType)
	case req.EntityType != nil:
		infos, err = h.storages.Subordinates.GetByAnyEntityType(req.EntityType)
	case req.Status != nil:
		infos, err = h.storages.Subordinates.GetByStatus(*req.Status)
	default:
		infos, err = h.storages.Subordinates.GetAll()
	}

	if err != nil {
		return writeServerError(c, err)
	}
	return c.JSON(infos)
}

func (h *subordinatesBaseHandlers) create(c fiber.Ctx) error {
	var req model.AddSubordinate
	req.Status = DefaultSubordinateStatus
	if err := c.Bind().Body(&req); err != nil {
		return writeBadBody(c)
	}
	if req.EntityID == "" {
		return writeBadRequest(c, "missing entity_id")
	}
	if !req.Status.Valid() {
		return writeBadRequest(c, "invalid status")
	}
	record := model.ExtendedSubordinateInfo{
		BasicSubordinateInfo: model.BasicSubordinateInfo{
			EntityID:         req.EntityID,
			Status:           req.Status,
			Description:      req.Description,
			EnableJWKSUpdate: req.EnableJWKSUpdate,
			JWKSPollInterval: req.JWKSPollInterval,
		},
	}
	if req.RegisteredEntityTypes != nil {
		record.SubordinateEntityTypes = make([]model.SubordinateEntityType, len(req.RegisteredEntityTypes))
		for i, et := range req.RegisteredEntityTypes {
			record.SubordinateEntityTypes[i] = model.SubordinateEntityType{EntityType: et}
		}
	}
	if req.JWKS != nil {
		record.JWKS = *req.JWKS
	}

	if record.Status == model.StatusActive && !jwksHasKeys(&record.JWKS) {
		return writeBadRequest(c, "status cannot be active without keys")
	}

	var stored *model.ExtendedSubordinateInfo
	err := h.storages.InTransaction(
		func(tx *model.Backends) error {
			if err := tx.Subordinates.Add(record); err != nil {
				return err
			}
			var err error
			stored, err = tx.Subordinates.Get(req.EntityID)
			if err != nil {
				return err
			}
			if err := RecordEventWithAudit(c,
				tx.SubordinateEvents,
				stored.ID,
				model.EventTypeCreated,
				WithStatus(stored.Status),
				WithMessage(fmt.Sprintf("subordinate created: %s", stored.EntityID)),
				WithActor(GetActor(c)),
			); err != nil {
				return err
			}
			return nil

		},
	)
	if err != nil {
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return writeConflict(c, err.Error())
		}
		return writeServerError(c, err)
	}
	h.notifySubordinateJWKSRefresher(req.EntityID)
	SetAuditDataAfter(c, stored)
	return c.Status(fiber.StatusCreated).JSON(stored)
}

func (h *subordinatesBaseHandlers) get(c fiber.Ctx) error {
	id := pathParam(c, "subordinateID")
	// The DB id must be numeric; a non-numeric id (e.g. a removed v2 granular
	// route name that now falls through to /:subordinateID) is not found.
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return writeNotFound(c, "subordinate not found")
	}
	info, err := h.storages.Subordinates.GetByDBID(id)
	if err != nil {
		return writeServerError(c, err)
	}
	if info == nil {
		return writeNotFound(c, "subordinate not found")
	}
	return c.JSON(*info)
}

func (h *subordinatesBaseHandlers) update(c fiber.Ctx) error {
	id := pathParam(c, "subordinateID")

	var body model.UpdateSubordinate
	if err := c.Bind().Body(&body); err != nil {
		return writeBadBody(c)
	}
	// Extended fields are tri-state (absent / null / value) and are decoded
	// directly: fiber's binder ignores json.RawMessage-backed fields.
	var ext subordinateExtendedUpdate
	if err := json.Unmarshal(c.Body(), &ext); err != nil {
		return writeBadBody(c)
	}
	// Validate the new-field payloads up front (→ 400) before the transaction.
	var extJWKS model.JWKS
	if ext.JWKS.Set && !ext.JWKS.Null {
		if err := json.Unmarshal(ext.JWKS.Raw, &extJWKS); err != nil {
			return writeBadRequest(c, "invalid jwks")
		}
	}
	for label, v := range map[string]patchJSONValue{
		"additional_claims": ext.AdditionalClaims,
		"metadata":          ext.Metadata,
		"metadata_policy":   ext.MetadataPolicy,
		"constraints":       ext.Constraints,
	} {
		if !v.Set || v.Null {
			continue
		}
		var probe map[string]any
		if err := json.Unmarshal(v.Raw, &probe); err != nil {
			return writeBadRequest(c, "invalid "+label)
		}
	}
	// crit is an array of claim names, not an object.
	if ext.Crit.Set && !ext.Crit.Null {
		var probe []string
		if err := json.Unmarshal(ext.Crit.Raw, &probe); err != nil {
			return writeBadRequest(c, "invalid crit")
		}
	}

	var result *model.ExtendedSubordinateInfo
	var before *model.ExtendedSubordinateInfo
	err := h.storages.InTransaction(
		func(tx *model.Backends) error {
			existing, err := getSubordinateByDBIDForUpdate(tx.Subordinates, id)
			if err != nil {
				return err
			}
			before = existing

			if body.Description != nil {
				existing.Description = *body.Description
			}
			if body.RegisteredEntityTypes != nil {
				subordinateEntityTypes := make([]model.SubordinateEntityType, len(body.RegisteredEntityTypes))
				for i, et := range body.RegisteredEntityTypes {
					subordinateEntityTypes[i] = model.SubordinateEntityType{EntityType: et}
				}
				existing.SubordinateEntityTypes = subordinateEntityTypes
			}
			if body.EnableJWKSUpdate != nil {
				existing.EnableJWKSUpdate = *body.EnableJWKSUpdate
			}
			if body.JWKSPollInterval != nil {
				existing.JWKSPollInterval = *body.JWKSPollInterval
			}

			// Metadata: nested objects merge recursively (RFC 7386); null clears.
			if ext.Metadata.Set {
				if ext.Metadata.Null {
					existing.Metadata = nil
				} else if merged, err := mergePatchObject[oidfed.Metadata](existing.Metadata, ext.Metadata.Raw); err != nil {
					return err
				} else {
					existing.Metadata = merged
				}
			}
			// Metadata policies: nested objects merge recursively; null clears.
			if ext.MetadataPolicy.Set {
				if ext.MetadataPolicy.Null {
					existing.MetadataPolicy = nil
				} else if merged, err := mergePatchObject[oidfed.MetadataPolicies](existing.MetadataPolicy, ext.MetadataPolicy.Raw); err != nil {
					return err
				} else {
					existing.MetadataPolicy = merged
				}
			}
			// Constraints: nested objects merge recursively; null clears.
			if ext.Constraints.Set {
				if ext.Constraints.Null {
					existing.Constraints = nil
				} else if merged, err := mergePatchObject[oidfed.ConstraintSpecification](existing.Constraints, ext.Constraints.Raw); err != nil {
					return err
				} else {
					existing.Constraints = merged
				}
			}
			if err = tx.Subordinates.Update(existing.EntityID, *existing); err != nil {
				return err
			}

			// Additional claims + crit: present fields replace their part of the
			// set; null clears. Bundled into one SetAdditionalClaims call.
			if ext.AdditionalClaims.Set || ext.Crit.Set {
				claimsMap := make(map[string]any)
				critSet := []string(nil)
				for _, cl := range existing.SubordinateAdditionalClaims {
					claimsMap[cl.Claim] = cl.Value
					if cl.Crit {
						critSet = append(critSet, cl.Claim)
					}
				}
				if ext.AdditionalClaims.Set {
					if ext.AdditionalClaims.Null {
						claimsMap = map[string]any{}
					} else if err := json.Unmarshal(ext.AdditionalClaims.Raw, &claimsMap); err != nil {
						return err
					}
				}
				if ext.Crit.Set {
					if ext.Crit.Null {
						critSet = nil
					} else if err := json.Unmarshal(ext.Crit.Raw, &critSet); err != nil {
						return err
					}
				}
				if _, err = tx.Subordinates.SetAdditionalClaims(id, ecClaimsFromConfig(claimsMap, critSet)); err != nil {
					return err
				}
			}

			// JWKS: object replaces the key set; null removes the association.
			if ext.JWKS.Set {
				if ext.JWKS.Null {
					if err = tx.DB.Model(&model.ExtendedSubordinateInfo{}).
						Where("id = ?", existing.ID).Update("jwks_id", nil).Error; err != nil {
						return err
					}
				} else if _, err = tx.Subordinates.UpdateJWKSByDBID(id, extJWKS); err != nil {
					return err
				}
			}

			if err = RecordEventWithAudit(c,
				tx.SubordinateEvents, existing.ID, model.EventTypeUpdated, WithStatus(existing.Status),
				WithActor(GetActor(c)),
			); err != nil {
				return err
			}

			// Re-read with general fallbacks so the response is consistent with GET.
			result, err = tx.Subordinates.GetByDBID(id)
			if err != nil {
				return err
			}
			if result == nil {
				return model.NotFoundError("subordinate not found")
			}
			return nil
		},
	)

	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return writeNotFound(c, err.Error())
		}
		return writeServerError(c, err)
	}
	h.notifySubordinateJWKSRefresher(result.EntityID)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, result)
	return c.JSON(result)
}

// replace implements the full-replacement PUT for a subordinate: all editable
// fields are taken from the body unconditionally; fields omitted from the body
// are reset to their zero/default value. PATCH (update) is the partial
// variant.
func (h *subordinatesBaseHandlers) replace(c fiber.Ctx) error {
	id := pathParam(c, "subordinateID")

	var body model.ReplaceSubordinate
	if err := c.Bind().Body(&body); err != nil {
		return writeBadBody(c)
	}

	var result *model.ExtendedSubordinateInfo
	var before *model.ExtendedSubordinateInfo
	err := h.storages.InTransaction(
		func(tx *model.Backends) error {
			existing, err := getSubordinateByDBIDForUpdate(tx.Subordinates, id)
			if err != nil {
				return err
			}
			before = existing

			existing.Description = body.Description
			subordinateEntityTypes := make([]model.SubordinateEntityType, len(body.RegisteredEntityTypes))
			for i, et := range body.RegisteredEntityTypes {
				subordinateEntityTypes[i] = model.SubordinateEntityType{EntityType: et}
			}
			existing.SubordinateEntityTypes = subordinateEntityTypes
			existing.EnableJWKSUpdate = body.EnableJWKSUpdate
			existing.JWKSPollInterval = body.JWKSPollInterval

			// Extended fields (full replacement: omitted resets to defaults).
			existing.Metadata = body.Metadata
			existing.MetadataPolicy = body.MetadataPolicy
			existing.Constraints = body.Constraints
			if err = tx.Subordinates.Update(existing.EntityID, *existing); err != nil {
				return err
			}

			// Full-replace additional claims (map + crit).
			claims := ecClaimsFromConfig(body.AdditionalClaims, body.Crit)
			if _, err = tx.Subordinates.SetAdditionalClaims(id, claims); err != nil {
				return err
			}

			// Full-replace JWKS: omitted resets to an empty key set.
			jwks := model.JWKS{}
			if body.JWKS != nil {
				jwks = *body.JWKS
			}
			if _, err = tx.Subordinates.UpdateJWKSByDBID(id, jwks); err != nil {
				return err
			}

			if err = RecordEventWithAudit(c,
				tx.SubordinateEvents, existing.ID, model.EventTypeUpdated, WithStatus(existing.Status),
				WithActor(GetActor(c)),
			); err != nil {
				return err
			}

			// Re-read with general fallbacks so the response is consistent with GET.
			result, err = tx.Subordinates.GetByDBID(id)
			if err != nil {
				return err
			}
			if result == nil {
				return model.NotFoundError("subordinate not found")
			}
			return nil
		},
	)

	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return writeNotFound(c, err.Error())
		}
		return writeServerError(c, err)
	}
	h.notifySubordinateJWKSRefresher(result.EntityID)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, result)
	return c.JSON(result)
}

func (h *subordinatesBaseHandlers) delete(c fiber.Ctx) error {
	id := pathParam(c, "subordinateID")

	var entityID string
	var before *model.ExtendedSubordinateInfo
	err := h.storages.InTransaction(
		func(tx *model.Backends) error {
			existing, err := getSubordinateByDBID(tx.Subordinates, id)
			if err != nil {
				return err
			}
			before = existing
			entityID = existing.EntityID
			if subordinateEventsEnabled(c) {
				if err := tx.SubordinateEvents.DeleteBySubordinateID(existing.ID); err != nil {
					return err
				}
			}
			return tx.Subordinates.DeleteByDBID(id)
		},
	)

	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return writeNotFound(c, err.Error())
		}
		return writeServerError(c, err)
	}
	// A deletion has no after state; the removed resource is the before state.
	SetAuditDataBefore(c, before)
	if entityID != "" && h.controller != nil {
		if r := h.controller.SubordinateJWKSRefresher(); r != nil {
			r.Remove(entityID)
		}
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// statusChangeRequest is the JSON body of PUT /subordinates/{id}/status (v2
// SubordinateStatusChange). expected_status makes the change conditional
// (compare-and-swap): a mismatch answers 409 and nothing is written.
type statusChangeRequest struct {
	Status         model.Status  `json:"status"`
	ExpectedStatus *model.Status `json:"expected_status,omitempty"`
}

// subordinateExtendedUpdate captures the tri-state (absent / null / value)
// extended subordinate PATCH fields, which plain pointers cannot represent.
type subordinateExtendedUpdate struct {
	AdditionalClaims patchJSONValue `json:"additional_claims"`
	Crit             patchJSONValue `json:"crit"`
	JWKS             patchJSONValue `json:"jwks"`
	Metadata         patchJSONValue `json:"metadata"`
	MetadataPolicy   patchJSONValue `json:"metadata_policy"`
	Constraints      patchJSONValue `json:"constraints"`
}

func (h *subordinatesBaseHandlers) updateStatus(c fiber.Ctx) error {
	id := pathParam(c, "subordinateID")

	body := strings.TrimSpace(string(c.Body()))
	status, expectedStatus, err := parseStatusChange(body)
	if err != nil {
		return writeBadRequest(c, err.Error())
	}

	var result *model.ExtendedSubordinateInfo
	// Pre-change snapshot for the audit data_before, read on a separate
	// (auto-commit) connection before the transaction so it does not hold a
	// read lock that would block the status transition's write-lock upgrade.
	before, _ := h.storages.Subordinates.GetByDBID(id)
	err = h.storages.InTransaction(
		func(tx *model.Backends) error {
			// A conditional change starts with its compare-and-swap so the
			// transaction takes the row write-lock before it reads anything:
			// two overlapping changes then serialize (one gets the 409)
			// instead of overwriting each other. When the status is to stay
			// the same the swap is still issued to take the lock (its row
			// count is ignored).
			sameStatus := expectedStatus != nil && *expectedStatus == status
			if expectedStatus != nil {
				changed, err := tx.Subordinates.TransitionStatusByDBID(id, *expectedStatus, status)
				if err != nil {
					return err
				}
				if !changed && !sameStatus {
					if _, err := getSubordinateByDBID(tx.Subordinates, id); err != nil {
						return err
					}
					return model.StatusConflictErrorFmt(
						"subordinate is not in the expected status %s", expectedStatus,
					)
				}
			}
			existing, err := getSubordinateByDBID(tx.Subordinates, id)
			if err != nil {
				return err
			}
			if sameStatus && existing.Status != *expectedStatus {
				return model.StatusConflictErrorFmt(
					"subordinate is not in the expected status %s", expectedStatus,
				)
			}

			if status == model.StatusActive && !subordinateHasKeys(existing) {
				return fmt.Errorf("status cannot be active without keys")
			}
			if expectedStatus == nil || sameStatus {
				if err := tx.Subordinates.UpdateStatusByDBID(id, status); err != nil {
					return err
				}
			}

			info, err := tx.Subordinates.GetByDBID(id)
			if err != nil {
				return err
			}
			if info == nil {
				return model.NotFoundError("subordinate not found")
			}

			oldStatus := "unknown"
			if before != nil {
				oldStatus = before.Status.String()
			}
			if err = RecordEventWithAudit(c,
				tx.SubordinateEvents,
				info.ID,
				model.EventTypeStatusUpdated,
				WithStatus(status),
				WithMessage(fmt.Sprintf("status changed from %s to %s", oldStatus, status)),
				WithActor(GetActor(c)),
			); err != nil {
				return err
			}
			result = info
			return nil
		},
	)

	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return writeNotFound(c, err.Error())
		}
		if _, ok := errors.AsType[model.StatusConflictError](err); ok {
			return writeConflict(c, err.Error())
		}
		if err.Error() == "status cannot be active without keys" {
			return writeBadRequest(c, err.Error())
		}
		return writeServerError(c, err)
	}
	h.notifySubordinateJWKSRefresher(result.EntityID)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, result)
	return c.JSON(result)
}

// parseStatusChange parses the status change body. It accepts the v2 JSON
// body ({status, expected_status?}) and, for v1 compatibility, the legacy
// plain-text status value. JSON is detected by a leading '{'.
func parseStatusChange(body string) (model.Status, *model.Status, error) {
	if body != "" && body[0] == '{' {
		var req statusChangeRequest
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			return 0, nil, fmt.Errorf("invalid status change body")
		}
		if req.Status == 0 || !req.Status.Valid() {
			return 0, nil, fmt.Errorf("status is required and must be valid")
		}
		if req.ExpectedStatus != nil && !req.ExpectedStatus.Valid() {
			return 0, nil, fmt.Errorf("invalid expected_status")
		}
		return req.Status, req.ExpectedStatus, nil
	}
	if body == "" {
		return 0, nil, fmt.Errorf("status is required")
	}
	status, err := model.ParseStatus(body)
	if err != nil {
		return 0, nil, err
	}
	return status, nil, nil
}

func (h *subordinatesBaseHandlers) notifySubordinateJWKSRefresher(entityID string) {
	if h.controller == nil {
		return
	}
	r := h.controller.SubordinateJWKSRefresher()
	if r == nil {
		return
	}
	if err := r.Update(entityID); err != nil {
		// Log only; refresher failures must not fail the admin request.
		_ = err
	}
}

// historyHandlers groups handlers for subordinate history endpoints.
type historyHandlers struct {
	subordinates model.SubordinateStorageBackend
	events       model.SubordinateEventStore
}

type eventResponse struct {
	Timestamp int64   `json:"timestamp"`
	Type      string  `json:"type"`
	Status    *string `json:"status,omitempty"`
	Message   *string `json:"message,omitempty"`
	Actor     *string `json:"actor,omitempty"`
}

func (h *historyHandlers) getHistory(c fiber.Ctx) error {
	id := pathParam(c, "subordinateID")

	info, err := h.subordinates.GetByDBID(id)
	if err != nil {
		return writeServerError(c, err)
	}
	if info == nil {
		return writeNotFound(c, "subordinate not found")
	}

	opts, ok := h.parseQueryOpts(c)
	if !ok {
		return nil
	}

	eventsList, total, err := h.events.GetBySubordinateID(info.ID, opts)
	if err != nil {
		return writeServerError(c, err)
	}

	eventsResp := make([]eventResponse, len(eventsList))
	for i, e := range eventsList {
		eventsResp[i] = eventResponse{
			Timestamp: e.Timestamp,
			Type:      e.Type,
			Status:    e.Status,
			Message:   e.Message,
			Actor:     e.Actor,
		}
	}

	limit := h.normalizeLimit(opts.Limit)

	return c.JSON(
		fiber.Map{
			"events": eventsResp,
			"pagination": fiber.Map{
				"total":  total,
				"limit":  limit,
				"offset": opts.Offset,
			},
		},
	)
}

// parseQueryOpts parses query parameters for event history requests.
// Returns (opts, true) on success, or (zero, false) if an error response was written.
func (*historyHandlers) parseQueryOpts(c fiber.Ctx) (model.EventQueryOpts, bool) {
	var opts model.EventQueryOpts

	if limitStr := c.Query("limit"); limitStr != "" {
		limit, err := strconv.Atoi(limitStr)
		if err != nil {
			_ = writeBadRequest(c, "invalid limit parameter")
			return opts, false
		}
		opts.Limit = limit
	}

	if offsetStr := c.Query("offset"); offsetStr != "" {
		offset, err := strconv.Atoi(offsetStr)
		if err != nil {
			_ = writeBadRequest(c, "invalid offset parameter")
			return opts, false
		}
		opts.Offset = offset
	}

	if eventType := c.Query("type"); eventType != "" {
		opts.EventType = &eventType
	}

	if fromStr := c.Query("from"); fromStr != "" {
		from, err := strconv.ParseInt(fromStr, 10, 64)
		if err != nil {
			_ = writeBadRequest(c, "invalid from parameter")
			return opts, false
		}
		opts.FromTime = &from
	}

	if toStr := c.Query("to"); toStr != "" {
		to, err := strconv.ParseInt(toStr, 10, 64)
		if err != nil {
			_ = writeBadRequest(c, "invalid to parameter")
			return opts, false
		}
		opts.ToTime = &to
	}

	return opts, true
}

func (*historyHandlers) normalizeLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 100 {
		return 100
	}
	return limit
}

// registerSubordinatesBase registers basic CRUD endpoints for subordinates.
// withHistory additionally mounts the v1-only /subordinates/{id}/history route
// (v2 uses the audit log instead).
func registerSubordinatesBase(r fiber.Router, storages model.Backends, ctrl LighthouseController, withHistory bool) {
	g := r.Group("/subordinates")
	withCacheWipe := g.Use(subordinateStatementsCacheInvalidationMiddleware(storages.Subordinates))

	baseH := &subordinatesBaseHandlers{
		storages:   storages,
		controller: ctrl,
	}

	historyH := &historyHandlers{
		subordinates: storages.Subordinates,
		events:       storages.SubordinateEvents,
	}

	g.Get("/", baseH.list)
	g.Post("/", baseH.create)
	g.Get("/:subordinateID", baseH.get)
	// PUT is a full replacement: every editable field is written from the
	// body; omitted fields reset to their zero/default value. Partial updates
	// (merge) use PATCH.
	withCacheWipe.Put("/:subordinateID", baseH.replace)
	withCacheWipe.Patch("/:subordinateID", baseH.update)
	withCacheWipe.Delete("/:subordinateID", baseH.delete)
	withCacheWipe.Put("/:subordinateID/status", baseH.updateStatus)
	if withHistory {
		withCacheWipe.Get("/:subordinateID/history", historyH.getHistory)
	}
}
