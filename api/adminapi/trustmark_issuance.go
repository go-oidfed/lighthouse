package adminapi

import (
	"encoding/json"
	"errors"
	"maps"
	"strings"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog/log"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// TrustMarkCacheInvalidator is implemented by types that cache trust mark
// endpoint results (eligibility check results and issued trust marks) and
// need to be invalidated when trust mark subjects or specs change.
type TrustMarkCacheInvalidator interface {
	// InvalidateTrustMark drops the cached results for one entity and trust mark type.
	InvalidateTrustMark(trustMarkType, entityID string)
	// InvalidateTrustMarkType drops the cached results for all entities of a trust mark type.
	InvalidateTrustMarkType(trustMarkType string)
}

// trustMarkSpecHandlers groups handlers for TrustMarkSpec CRUD endpoints.
type trustMarkSpecHandlers struct {
	store            model.TrustMarkSpecStore
	cacheInvalidator TrustMarkCacheInvalidator
}

func (h *trustMarkSpecHandlers) list(c fiber.Ctx) error {
	items, err := h.store.List()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(items)
}

func (h *trustMarkSpecHandlers) create(c fiber.Ctx) error {
	var spec model.AddTrustMarkSpec
	if err := c.Bind().Body(&spec); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	if spec.TrustMarkType == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("trust_mark_type is required"))
	}
	created, err := h.store.Create(&spec)
	if err != nil {
		return h.handleError(c, err)
	}
	// A creation has no before state; the new resource is the after state.
	SetAuditDataAfter(c, created)
	return c.Status(fiber.StatusCreated).JSON(created)
}

func (h *trustMarkSpecHandlers) get(c fiber.Ctx) error {
	item, err := h.store.Get(pathParam(c, "trustMarkSpecID"))
	if err != nil {
		return h.handleError(c, err)
	}
	return c.JSON(item)
}

func (h *trustMarkSpecHandlers) update(c fiber.Ctx) error {
	var spec model.AddTrustMarkSpec
	if err := c.Bind().Body(&spec); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	if spec.TrustMarkType == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("trust_mark_type is required"))
	}
	specID := pathParam(c, "trustMarkSpecID")
	oldType := h.trustMarkType(specID)
	before, _ := h.store.Get(specID)
	updated, err := h.store.Update(specID, &spec)
	if err != nil {
		return h.handleError(c, err)
	}
	h.invalidateTypes(oldType, updated.TrustMarkType)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, updated)
	return c.JSON(updated)
}

func (h *trustMarkSpecHandlers) patch(c fiber.Ctx) error {
	var updates map[string]any
	if err := c.Bind().Body(&updates); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	specID := pathParam(c, "trustMarkSpecID")
	oldType := h.trustMarkType(specID)
	before, _ := h.store.Get(specID)
	patched, err := h.store.Patch(specID, updates)
	if err != nil {
		return h.handleError(c, err)
	}
	h.invalidateTypes(oldType, patched.TrustMarkType)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, patched)
	return c.JSON(patched)
}

func (h *trustMarkSpecHandlers) delete(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	oldType := h.trustMarkType(specID)
	before, _ := h.store.Get(specID)
	if err := h.store.Delete(specID); err != nil {
		return h.handleError(c, err)
	}
	h.invalidateTypes(oldType)
	// A deletion has no after state; the removed resource is the before state.
	SetAuditDataBefore(c, before)
	return c.SendStatus(fiber.StatusNoContent)
}

// trustMarkType returns the trust mark type of the spec before it is changed,
// or "" if there is no cache to invalidate or the spec cannot be read (the
// write that follows then reports the error).
func (h *trustMarkSpecHandlers) trustMarkType(specID string) string {
	if h.cacheInvalidator == nil {
		return ""
	}
	spec, err := h.store.Get(specID)
	if err != nil || spec == nil {
		return ""
	}
	return spec.TrustMarkType
}

// invalidateTypes drops the cached trust mark endpoint results of all
// entities of the given trust mark types. A spec change can affect every
// entity of its type (e.g. a changed eligibility config or lifetime), not only
// the subjects stored in the database.
func (h *trustMarkSpecHandlers) invalidateTypes(trustMarkTypes ...string) {
	if h.cacheInvalidator == nil {
		return
	}
	for _, trustMarkType := range trustMarkTypes {
		if trustMarkType != "" {
			h.cacheInvalidator.InvalidateTrustMarkType(trustMarkType)
		}
	}
}

func (*trustMarkSpecHandlers) handleError(c fiber.Ctx, err error) error {
	if notFound, ok := errors.AsType[model.NotFoundError](err); ok {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound(string(notFound)))
	}
	if alreadyExists, ok := errors.AsType[model.AlreadyExistsError](err); ok {
		return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest(string(alreadyExists)))
	}
	if conflict, ok := errors.AsType[model.StatusConflictError](err); ok {
		return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest(string(conflict)))
	}
	return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
}

// trustMarkSubjectHandlers groups handlers for TrustMarkSubject CRUD endpoints.
type trustMarkSubjectHandlers struct {
	store            model.TrustMarkSpecStore
	cacheInvalidator TrustMarkCacheInvalidator
}

func (h *trustMarkSubjectHandlers) list(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	var statusFilter *model.Status
	if statusStr := c.Query("status"); statusStr != "" {
		s, err := model.ParseStatus(statusStr)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
		}
		statusFilter = &s
	}
	subjects, err := h.store.ListSubjects(specID, statusFilter)
	if err != nil {
		return h.handleError(c, err)
	}
	return c.JSON(subjects)
}

func (h *trustMarkSubjectHandlers) create(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	var subject model.AddTrustMarkSubject
	if err := c.Bind().Body(&subject); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	if subject.EntityID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("entity_id is required"))
	}
	if !subject.Status.Valid() {
		subject.Status = model.StatusActive
	}
	created, err := h.store.CreateSubject(specID, &subject)
	if err != nil {
		return h.handleError(c, err)
	}
	h.invalidate(specID, created.EntityID)
	// A creation has no before state; the new resource is the after state.
	SetAuditDataAfter(c, created)
	return c.Status(fiber.StatusCreated).JSON(created)
}

func (h *trustMarkSubjectHandlers) get(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	subjectID := pathParam(c, "trustMarkSubjectID")
	subject, err := h.store.GetSubject(specID, subjectID)
	if err != nil {
		return h.handleError(c, err)
	}
	return c.JSON(subject)
}

func (h *trustMarkSubjectHandlers) update(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	subjectID := pathParam(c, "trustMarkSubjectID")
	var subject model.AddTrustMarkSubject
	if err := c.Bind().Body(&subject); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	if subject.EntityID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("entity_id is required"))
	}
	oldEntityID := h.entityID(specID, subjectID)
	before, _ := h.store.GetSubject(specID, subjectID)
	updated, err := h.store.UpdateSubject(specID, subjectID, &subject)
	if err != nil {
		return h.handleError(c, err)
	}
	h.invalidate(specID, oldEntityID, updated.EntityID)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, updated)
	return c.JSON(updated)
}

func (h *trustMarkSubjectHandlers) patch(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	subjectID := pathParam(c, "trustMarkSubjectID")

	// Merge-patch (RFC 7386): only fields present are changed; null removes a
	// member (description, additional_claims). expected_status is only
	// meaningful together with a status change (compare-and-swap).
	var body struct {
		Status           *model.Status   `json:"status"`
		ExpectedStatus   *model.Status   `json:"expected_status"`
		Description      json.RawMessage `json:"description"`
		AdditionalClaims json.RawMessage `json:"additional_claims"`
	}
	if err := c.Bind().Body(&body); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if body.Status != nil && !body.Status.Valid() {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid status"))
	}
	if body.ExpectedStatus != nil {
		if body.Status == nil {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("expected_status requires status"))
		}
		if !body.ExpectedStatus.Valid() {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid expected_status"))
		}
	}

	existing, err := h.store.GetSubject(specID, subjectID)
	if err != nil {
		return h.handleError(c, err)
	}
	merged := &model.AddTrustMarkSubject{
		EntityID:         existing.EntityID,
		Status:           existing.Status,
		Description:      existing.Description,
		AdditionalClaims: existing.AdditionalClaims,
	}
	if body.Status != nil {
		merged.Status = *body.Status
		merged.ExpectedStatus = body.ExpectedStatus
	}
	if body.Description != nil {
		var desc string
		if string(body.Description) != "null" {
			if err := json.Unmarshal(body.Description, &desc); err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid description"))
			}
		}
		merged.Description = desc
	}
	if body.AdditionalClaims != nil {
		var claims map[string]any
		if string(body.AdditionalClaims) != "null" {
			if err := json.Unmarshal(body.AdditionalClaims, &claims); err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid additional_claims"))
			}
		}
		merged.AdditionalClaims = claims
	}

	updated, err := h.store.UpdateSubject(specID, subjectID, merged)
	if err != nil {
		return h.handleError(c, err)
	}
	h.invalidate(specID, updated.EntityID)
	SetAuditDataBefore(c, existing)
	SetAuditDataAfter(c, updated)
	return c.JSON(updated)
}

func (h *trustMarkSubjectHandlers) delete(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	subjectID := pathParam(c, "trustMarkSubjectID")
	oldEntityID := h.entityID(specID, subjectID)
	before, _ := h.store.GetSubject(specID, subjectID)
	if err := h.store.DeleteSubject(specID, subjectID); err != nil {
		return h.handleError(c, err)
	}
	h.invalidate(specID, oldEntityID)
	// A deletion has no after state; the removed resource is the before state.
	SetAuditDataBefore(c, before)
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *trustMarkSubjectHandlers) updateStatus(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	subjectID := pathParam(c, "trustMarkSubjectID")

	statusStr := strings.TrimSpace(string(c.Body()))
	if statusStr == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("status is required"))
	}
	status, err := model.ParseStatus(statusStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	before, _ := h.store.GetSubject(specID, subjectID)
	updated, err := h.store.ChangeSubjectStatus(specID, subjectID, status)
	if err != nil {
		return h.handleError(c, err)
	}
	h.invalidate(specID, updated.EntityID)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, updated)
	return c.JSON(updated)
}

func (h *trustMarkSubjectHandlers) getAdditionalClaims(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	subjectID := pathParam(c, "trustMarkSubjectID")
	subject, err := h.store.GetSubject(specID, subjectID)
	if err != nil {
		return h.handleError(c, err)
	}
	if subject.AdditionalClaims == nil {
		return c.JSON(map[string]any{})
	}
	return c.JSON(subject.AdditionalClaims)
}

func (h *trustMarkSubjectHandlers) putAdditionalClaims(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	subjectID := pathParam(c, "trustMarkSubjectID")
	var claims map[string]any
	if err := c.Bind().Body(&claims); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	subject, err := h.store.GetSubject(specID, subjectID)
	if err != nil {
		return h.handleError(c, err)
	}
	updatePayload := &model.AddTrustMarkSubject{
		EntityID:         subject.EntityID,
		Status:           subject.Status,
		Description:      subject.Description,
		AdditionalClaims: claims,
	}
	updated, err := h.store.UpdateSubject(specID, subjectID, updatePayload)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	h.invalidate(specID, updated.EntityID)
	SetAuditDataBefore(c, subject)
	SetAuditDataAfter(c, updated)
	return c.JSON(updated.AdditionalClaims)
}

func (h *trustMarkSubjectHandlers) copyAdditionalClaims(c fiber.Ctx) error {
	specID := pathParam(c, "trustMarkSpecID")
	subjectID := pathParam(c, "trustMarkSubjectID")

	spec, err := h.store.Get(specID)
	if err != nil {
		return h.handleError(c, err)
	}

	subject, err := h.store.GetSubject(specID, subjectID)
	if err != nil {
		return h.handleError(c, err)
	}

	// Merge spec's additional claims into subject claims
	// Start with spec claims as base, then overlay existing subject claims
	mergedClaims := make(map[string]any)
	maps.Copy(mergedClaims, spec.AdditionalClaims)
	maps.Copy(mergedClaims, subject.AdditionalClaims)

	subject.AdditionalClaims = mergedClaims
	updatePayload := &model.AddTrustMarkSubject{
		EntityID:         subject.EntityID,
		Status:           subject.Status,
		Description:      subject.Description,
		AdditionalClaims: mergedClaims,
	}
	updated, err := h.store.UpdateSubject(specID, subjectID, updatePayload)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	h.invalidate(specID, updated.EntityID)
	SetAuditDataBefore(c, subject)
	SetAuditDataAfter(c, updated)
	return c.JSON(updated.AdditionalClaims)
}

// entityID returns the entity ID of the subject before it is changed, or ""
// if there is no cache to invalidate or the subject cannot be read (the write
// that follows then reports the error).
func (h *trustMarkSubjectHandlers) entityID(specID, subjectID string) string {
	if h.cacheInvalidator == nil {
		return ""
	}
	subject, err := h.store.GetSubject(specID, subjectID)
	if err != nil || subject == nil {
		return ""
	}
	return subject.EntityID
}

// invalidate drops the cached trust mark endpoint results of the given
// entities for the spec's trust mark type. It is called after a write
// succeeded, so a failed write invalidates nothing.
func (h *trustMarkSubjectHandlers) invalidate(specID string, entityIDs ...string) {
	if h.cacheInvalidator == nil {
		return
	}
	spec, err := h.store.Get(specID)
	if err != nil || spec == nil {
		log.Warn().Err(err).Str("spec", specID).
			Msg("could not invalidate trust mark caches: failed to load trust mark spec")
		return
	}
	for _, entityID := range entityIDs {
		if entityID != "" {
			h.cacheInvalidator.InvalidateTrustMark(spec.TrustMarkType, entityID)
		}
	}
}

func (*trustMarkSubjectHandlers) handleError(c fiber.Ctx, err error) error {
	if notFound, ok := errors.AsType[model.NotFoundError](err); ok {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound(string(notFound)))
	}
	if alreadyExists, ok := errors.AsType[model.AlreadyExistsError](err); ok {
		return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest(string(alreadyExists)))
	}
	if conflict, ok := errors.AsType[model.StatusConflictError](err); ok {
		return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest(string(conflict)))
	}
	return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
}

// registerTrustMarkIssuance registers TrustMarkSpec and TrustMarkSubject endpoints.
func registerTrustMarkIssuance(r fiber.Router, store model.TrustMarkSpecStore, cacheInvalidator TrustMarkCacheInvalidator) {
	specBase := "/trust-marks/issuance-spec"
	subjectBase := specBase + "/:trustMarkSpecID/subjects"

	specH := &trustMarkSpecHandlers{store: store, cacheInvalidator: cacheInvalidator}
	subjectH := &trustMarkSubjectHandlers{store: store, cacheInvalidator: cacheInvalidator}

	// TrustMarkSpec CRUD
	r.Get(specBase, specH.list)
	r.Post(specBase, specH.create)
	r.Get(specBase+"/:trustMarkSpecID", specH.get)
	r.Put(specBase+"/:trustMarkSpecID", specH.update)
	r.Patch(specBase+"/:trustMarkSpecID", specH.patch)
	r.Delete(specBase+"/:trustMarkSpecID", specH.delete)

	// TrustMarkSubject CRUD
	r.Get(subjectBase, subjectH.list)
	r.Post(subjectBase, subjectH.create)
	r.Get(subjectBase+"/:trustMarkSubjectID", subjectH.get)
	r.Put(subjectBase+"/:trustMarkSubjectID", subjectH.update)
	r.Patch(subjectBase+"/:trustMarkSubjectID", subjectH.patch)
	r.Delete(subjectBase+"/:trustMarkSubjectID", subjectH.delete)
	r.Put(subjectBase+"/:trustMarkSubjectID/status", subjectH.updateStatus)

	// Subject additional claims
	r.Get(subjectBase+"/:trustMarkSubjectID/additional-claims", subjectH.getAdditionalClaims)
	r.Put(subjectBase+"/:trustMarkSubjectID/additional-claims", subjectH.putAdditionalClaims)
	r.Post(subjectBase+"/:trustMarkSubjectID/additional-claims", subjectH.copyAdditionalClaims)
}
