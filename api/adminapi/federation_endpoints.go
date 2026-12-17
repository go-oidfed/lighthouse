package adminapi

import (
	"encoding/json"
	"errors"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"
	"github.com/rs/zerolog/log"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// federationEndpointsHandlers groups handlers for federation endpoint management.
type federationEndpointsHandlers struct {
	store      model.FederationEndpointStore
	controller LighthouseController
}

func (h *federationEndpointsHandlers) list(c fiber.Ctx) error {
	list, err := h.store.List()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(list)
}

func (h *federationEndpointsHandlers) getByType(c fiber.Ctx) error {
	t := model.FederationEndpointType(pathParam(c, "type"))
	if !model.IsValidFederationEndpointType(t) {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid endpoint type"))
	}
	item, err := h.store.GetByType(t)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("federation endpoint not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(item)
}

func (h *federationEndpointsHandlers) create(c fiber.Ctx) error {
	var req model.AddFederationEndpoint
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if !model.IsValidFederationEndpointType(req.Type) {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid endpoint type"))
	}
	// Validate the config JSON blob if provided.
	if req.Config != "" {
		var raw map[string]any
		if err := json.Unmarshal([]byte(req.Config), &raw); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(
				oidfed.ErrorInvalidRequest("config must be valid JSON: " + err.Error()),
			)
		}
	}
	item, err := h.store.Create(req)
	if err != nil {
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("federation endpoint already exists"))
		}
		if _, ok := errors.AsType[model.ValidationError](err); ok {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// A creation has no before state; the new resource is the after state.
	SetAuditDataAfter(c, item)
	h.reloadEndpoints()
	return c.Status(fiber.StatusCreated).JSON(item)
}

func (h *federationEndpointsHandlers) update(c fiber.Ctx) error {
	t := model.FederationEndpointType(pathParam(c, "type"))
	if !model.IsValidFederationEndpointType(t) {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid endpoint type"))
	}
	var req model.AddFederationEndpoint
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if req.Type == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("type is required"))
	}
	if model.FederationEndpointType(req.Type) != t {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("type does not match the endpoint type in the path"))
	}
	// Validate the config JSON blob if provided.
	if req.Config != "" {
		var raw map[string]any
		if err := json.Unmarshal([]byte(req.Config), &raw); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(
				oidfed.ErrorInvalidRequest("config must be valid JSON: " + err.Error()),
			)
		}
	}
	before, _ := h.store.GetByType(t)
	item, err := h.store.Update(t, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("federation endpoint not found"))
		}
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("federation endpoint already exists"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, item)
	h.reloadEndpoints()
	return c.JSON(item)
}

func (h *federationEndpointsHandlers) delete(c fiber.Ctx) error {
	t := model.FederationEndpointType(pathParam(c, "type"))
	if !model.IsValidFederationEndpointType(t) {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid endpoint type"))
	}
	before, _ := h.store.GetByType(t)
	if err := h.store.Delete(t); err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("federation endpoint not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// A deletion has no after state; the removed resource is the before state.
	SetAuditDataBefore(c, before)
	h.reloadEndpoints()
	return c.SendStatus(fiber.StatusNoContent)
}

// patchFederationEndpointBody is the merge-patch (RFC 7386) body.
type patchFederationEndpointBody struct {
	Path             patchJSONValue `json:"path"`
	URL              patchJSONValue `json:"url"`
	AuthEnabled      *bool          `json:"auth_enabled"`
	Config           patchJSONValue `json:"config"`
	AuthTrustAnchors patchJSONValue `json:"auth_trust_anchors"`
}

// patch partially updates a federation endpoint (merge-patch): only provided
// fields change. config is merged into the existing JSON blob (nested objects
// merge, leaves are replaced, null removes a key); a null path/url clears it;
// a null auth_trust_anchors clears the list.
func (h *federationEndpointsHandlers) patch(c fiber.Ctx) error {
	t := model.FederationEndpointType(pathParam(c, "type"))
	if !model.IsValidFederationEndpointType(t) {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid endpoint type"))
	}
	var pb patchFederationEndpointBody
	if err := json.Unmarshal(c.Body(), &pb); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	existing, err := h.store.GetByType(t)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("federation endpoint not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}

	merged, err := mergeEndpointPatch(existing, pb)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}

	item, err := h.store.Update(t, merged)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("federation endpoint not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	SetAuditDataBefore(c, existing)
	SetAuditDataAfter(c, item)
	h.reloadEndpoints()
	return c.JSON(item)
}

// mergeEndpointPatch applies the provided patch fields onto the existing
// endpoint. Fields absent from the patch keep their current value; an explicit
// null clears path/url/config/auth_trust_anchors. A non-nil error is safe to
// surface verbatim as a 400 invalid_request description.
func mergeEndpointPatch(existing *model.FederationEndpoint, pb patchFederationEndpointBody) (model.AddFederationEndpoint, error) {
	merged := model.AddFederationEndpoint{
		Type:        existing.Type,
		Path:        existing.Path,
		URL:         existing.URL,
		AuthEnabled: existing.AuthEnabled,
		Config:      existing.Config,
	}
	for _, ta := range existing.AuthTrustAnchors {
		merged.AuthTrustAnchors = append(merged.AuthTrustAnchors, ta.EntityID)
	}

	if v, apply, err := patchResolveNullableString(pb.Path, "path"); err != nil {
		return model.AddFederationEndpoint{}, err
	} else if apply {
		merged.Path = v
	}
	if v, apply, err := patchResolveNullableString(pb.URL, "url"); err != nil {
		return model.AddFederationEndpoint{}, err
	} else if apply {
		merged.URL = v
	}
	if pb.AuthEnabled != nil {
		merged.AuthEnabled = *pb.AuthEnabled
	}
	if v, apply, err := patchResolveConfig(existing.Config, pb.Config); err != nil {
		return model.AddFederationEndpoint{}, err
	} else if apply {
		merged.Config = v
	}
	if v, apply, err := patchResolveStringSlice(pb.AuthTrustAnchors, "auth_trust_anchors"); err != nil {
		return model.AddFederationEndpoint{}, err
	} else if apply {
		merged.AuthTrustAnchors = v
	}
	return merged, nil
}

func (h *federationEndpointsHandlers) setAuthTrustAnchors(c fiber.Ctx) error {
	t := model.FederationEndpointType(pathParam(c, "type"))
	if !model.IsValidFederationEndpointType(t) {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid endpoint type"))
	}
	var entityIDs []string
	if err := c.Bind().Body(&entityIDs); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body: expected array of trust anchor entity IDs"))
	}
	before, _ := h.store.GetByType(t)
	tas, err := h.store.SetAuthTrustAnchors(t, entityIDs)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound(err.Error()))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// The returned value is the anchor list only; re-read the endpoint for the
	// post-write state.
	after, _ := h.store.GetByType(t)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, after)
	h.reloadEndpoints()
	return c.JSON(tas)
}

// reloadEndpoints reloads all federation endpoints from the DB into the
// in-memory registry and invalidates the entity configuration cache.
func (h *federationEndpointsHandlers) reloadEndpoints() {
	if h.controller == nil {
		return
	}
	if err := h.controller.ReloadEndpointsFromDB(); err != nil {
		log.Error().Err(err).Msg("failed to reload endpoints from DB after admin API mutation")
	}
}

// registerFederationEndpoints registers federation endpoint management endpoints.
func registerFederationEndpoints(r fiber.Router, store model.FederationEndpointStore, ctrl LighthouseController) {
	if store == nil || ctrl == nil {
		return
	}
	g := r.Group("/federation-endpoints")
	h := &federationEndpointsHandlers{
		store:      store,
		controller: ctrl,
	}

	g.Get("/", h.list)
	g.Post("/", h.create)
	g.Get("/:type", h.getByType)
	g.Put("/:type", h.update)
	g.Patch("/:type", h.patch)
	g.Delete("/:type", h.delete)
	g.Put("/:type/auth-trust-anchors", h.setAuthTrustAnchors)
}
