package adminapi

import (
	"encoding/json"
	"errors"
	"time"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog/log"
	"github.com/zachmann/go-utils/duration"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// LighthouseController is the interface the admin API uses to interact with
// the running LightHouse instance for trust anchor and endpoint management.
// The lighthouse.LightHouse type implements this interface.
type LighthouseController interface {
	// TAJWKSRefresher returns the TA JWKS refresher (may be nil).
	TAJWKSRefresher() *oidfed.TAJWKSRefresher
	// SubordinateJWKSRefresher returns the subordinate JWKS refresher (may be nil).
	SubordinateJWKSRefresher() *oidfed.SubordinateJWKSRefresher
	// SyncTrustAnchor reloads a TA from the database and updates the in-memory
	// repository. Called after a DB mutation on a trust anchor.
	SyncTrustAnchor(entityID string)
	// RemoveTrustAnchor removes a TA from the in-memory repository.
	RemoveTrustAnchor(entityID string)
	// ReloadEndpointsFromDB reloads all federation endpoints from the database
	// into the in-memory endpoint registry.
	ReloadEndpointsFromDB() error
	// CanIssueTrustMarks reports whether the instance itself can issue trust
	// marks (the trust mark endpoint is enabled).
	CanIssueTrustMarks() bool
}

// trustAnchorsHandlers groups handlers for trust anchor endpoints.
type trustAnchorsHandlers struct {
	store      model.TrustAnchorStore
	controller LighthouseController
	legacy     bool
}

func (h *trustAnchorsHandlers) list(c fiber.Ctx) error {
	list, err := h.store.List()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(list)
}

func (h *trustAnchorsHandlers) get(c fiber.Ctx) error {
	item, err := h.store.Get(pathParam(c, "id"))
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust anchor not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(item)
}

func (h *trustAnchorsHandlers) create(c fiber.Ctx) error {
	var req model.AddTrustAnchor
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if req.EntityID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("entity_id is required"))
	}
	item, err := h.store.Create(req)
	if err != nil {
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("trust anchor already exists"))
		}
		if _, ok := errors.AsType[model.ValidationError](err); ok {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// A creation has no before state; the new resource is the after state.
	SetAuditDataAfter(c, item)
	h.syncRepo(item.EntityID)
	h.syncRefresher(item.EntityID)
	return c.Status(fiber.StatusCreated).JSON(item)
}

func (h *trustAnchorsHandlers) update(c fiber.Ctx) error {
	var req model.AddTrustAnchor
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if req.EntityID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("entity_id is required"))
	}
	id := pathParam(c, "id")
	before, _ := h.store.Get(id)
	item, err := h.store.Update(id, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust anchor not found"))
		}
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("trust anchor already exists"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, item)
	h.syncRepo(item.EntityID)
	h.syncRefresher(item.EntityID)
	return c.JSON(item)
}

func (h *trustAnchorsHandlers) patch(c fiber.Ctx) error {
	var pb struct {
		EntityID         *string        `json:"entity_id"`
		JWKS             patchJSONValue `json:"jwks"`
		EnableJWKSUpdate *bool          `json:"enable_jwks_update"`
		KeyPollInterval  *int64         `json:"key_poll_interval"`
	}
	if err := json.Unmarshal(c.Body(), &pb); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	req := model.PatchTrustAnchor{
		EnableJWKSUpdate: pb.EnableJWKSUpdate,
		KeyPollInterval:  pb.KeyPollInterval,
	}
	if !h.legacy && pb.EntityID != nil {
		// entity_id rename is a v2-only extension; ignored on v1.
		req.EntityID = pb.EntityID
	}
	jwks, err := patchResolveJWKS(pb.JWKS)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid jwks"))
	}
	req.JWKS = jwks
	id := pathParam(c, "id")
	before, _ := h.store.Get(id)
	item, err := h.store.Patch(id, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust anchor not found"))
		}
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest(err.Error()))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, item)
	h.syncRepo(item.EntityID)
	h.syncRefresher(item.EntityID)
	return c.JSON(item)
}

func (h *trustAnchorsHandlers) delete(c fiber.Ctx) error {
	id := pathParam(c, "id")
	// Resolve the row first: id may be the numeric ID, while the refresher
	// and the repository know the trust anchor by its entity ID.
	before, err := h.store.Get(id)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust anchor not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	if err = h.store.Delete(id); err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust anchor not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// Stop polling only once the delete succeeded.
	if r := h.controller.TAJWKSRefresher(); r != nil {
		r.Remove(before.EntityID)
	}
	h.controller.RemoveTrustAnchor(before.EntityID)
	// A deletion has no after state; the removed resource is the before state.
	SetAuditDataBefore(c, before)
	return c.SendStatus(fiber.StatusNoContent)
}

// syncRepo adds or updates the TA in the in-memory repo after a DB mutation.
func (h *trustAnchorsHandlers) syncRepo(entityID string) {
	h.controller.SyncTrustAnchor(entityID)
}

// syncRefresher dynamically adds/updates the TA in the refresher if it has
// EnableJWKSUpdate=true and the refresher is running.
func (h *trustAnchorsHandlers) syncRefresher(entityID string) {
	r := h.controller.TAJWKSRefresher()
	if r == nil || !r.IsStarted() {
		return
	}
	// Load the (possibly updated) TA from the store and add it to the refresher.
	ta, err := h.store.Get(entityID)
	if err != nil {
		log.Warn().Err(err).Str("entity_id", entityID).
			Msg("failed to load TA for refresher sync")
		return
	}
	if !ta.EnableJWKSUpdate {
		// If JWKS update was disabled, remove from refresher.
		r.Remove(entityID)
		return
	}
	// Build an oidfed.TrustAnchor from the DB row.
	oidfedTA := &oidfed.TrustAnchor{
		EntityID:         ta.EntityID,
		EnableJWKSUpdate: ta.EnableJWKSUpdate,
		KeyPollInterval:  duration.DurationOption(time.Duration(ta.KeyPollInterval) * time.Second),
	}
	if ta.JWKSID != nil && ta.JWKS.Keys.Set != nil {
		oidfedTA.SetJWKS(ta.JWKS.Keys)
	}
	if err := r.Update(oidfedTA); err != nil {
		log.Warn().Err(err).Str("entity_id", entityID).
			Msg("failed to add/update TA in refresher")
	}
}

// registerTrustAnchors registers trust anchor management endpoints.
func registerTrustAnchors(r fiber.Router, store model.TrustAnchorStore, ctrl LighthouseController, legacy bool) {
	if store == nil || ctrl == nil {
		return
	}
	g := r.Group("/trust-anchors")
	h := &trustAnchorsHandlers{
		store:      store,
		controller: ctrl,
		legacy:     legacy,
	}

	g.Get("/", h.list)
	g.Post("/", h.create)
	g.Get("/:id", h.get)
	g.Put("/:id", h.update)
	g.Patch("/:id", h.patch)
	g.Delete("/:id", h.delete)
}
