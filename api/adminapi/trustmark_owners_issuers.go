package adminapi

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// trustMarkOwnersHandlers groups handlers for trust mark owner endpoints.
type trustMarkOwnersHandlers struct {
	owners model.TrustMarkOwnersStore
	types  model.TrustMarkTypesStore
	legacy bool
}

func (h *trustMarkOwnersHandlers) list(c fiber.Ctx) error {
	list, err := h.owners.List()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(list)
}

func (h *trustMarkOwnersHandlers) create(c fiber.Ctx) error {
	var req model.AddTrustMarkOwner
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if req.OwnerID != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("owner_id not allowed when creating"))
	}
	if req.EntityID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("entity_id is required"))
	}
	if req.JWKS.IsEmpty() {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("jwks is required"))
	}
	item, err := h.owners.Create(req)
	if err != nil {
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("owner already exists"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// A creation has no before state; the new resource is the after state.
	SetAuditDataAfter(c, item)
	return c.Status(fiber.StatusCreated).JSON(item)
}

func (h *trustMarkOwnersHandlers) get(c fiber.Ctx) error {
	item, err := h.owners.Get(pathParam(c, "ownerID"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("owner not found"))
	}
	return c.JSON(item)
}

func (h *trustMarkOwnersHandlers) update(c fiber.Ctx) error {
	var req model.AddTrustMarkOwner
	if err := c.Bind().Body(&req); err != nil || req.EntityID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	ownerID := pathParam(c, "ownerID")
	before, _ := h.owners.Get(ownerID)
	item, err := h.owners.Update(ownerID, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("owner not found"))
		}
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("owner already exists"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, item)
	return c.JSON(item)
}

func (h *trustMarkOwnersHandlers) patch(c fiber.Ctx) error {
	ownerID := pathParam(c, "ownerID")
	var pb struct {
		EntityID       *string        `json:"entity_id"`
		Description    patchJSONValue `json:"description"`
		JWKS           patchJSONValue `json:"jwks"`
		TrustMarkTypes *[]string      `json:"trust_mark_types"`
	}
	if err := json.Unmarshal(c.Body(), &pb); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	desc, err := patchResolveString(pb.Description)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid description"))
	}
	jwks, err := patchResolveJWKS(pb.JWKS)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid jwks"))
	}
	before, _ := h.owners.Get(ownerID)
	var item *model.TrustMarkOwner
	req := model.PatchTrustMarkOwner{Description: desc, JWKS: jwks}
	if !h.legacy && pb.EntityID != nil {
		// entity_id rename is a v2-only extension; ignored on v1.
		req.EntityID = pb.EntityID
	}
	item, err = h.owners.Patch(ownerID, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("owner not found"))
		}
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest(err.Error()))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	if pb.TrustMarkTypes != nil {
		if _, err := h.owners.SetTypes(ownerID, *pb.TrustMarkTypes); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
		}
	}
	SetAuditDataBefore(c, before)
	after, _ := h.owners.Get(ownerID)
	SetAuditDataAfter(c, after)
	return c.JSON(item)
}

func (h *trustMarkOwnersHandlers) delete(c fiber.Ctx) error {
	ownerID := pathParam(c, "ownerID")
	before, _ := h.owners.Get(ownerID)
	if err := h.owners.Delete(ownerID); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("owner not found"))
	}
	// A deletion has no after state; the removed resource is the before state.
	SetAuditDataBefore(c, before)
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *trustMarkOwnersHandlers) listTypes(c fiber.Ctx) error {
	ids, err := h.owners.Types(pathParam(c, "ownerID"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("owner not found"))
	}
	typesOut, err := h.loadTrustMarkTypes(ids)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(typesOut)
}

func (h *trustMarkOwnersHandlers) setTypes(c fiber.Ctx) error {
	var typeIdents []string
	if err := c.Bind().Body(&typeIdents); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	ownerID := pathParam(c, "ownerID")
	before, _ := h.owners.Get(ownerID)
	ids, err := h.owners.SetTypes(ownerID, typeIdents)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	typesOut, err := h.loadTrustMarkTypes(ids)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	after, _ := h.owners.Get(ownerID)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, after)
	return c.JSON(typesOut)
}

func (h *trustMarkOwnersHandlers) addType(c fiber.Ctx) error {
	identInt, err := strconv.ParseUint(strings.TrimSpace(string(c.Body())), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body: expected integer"))
	}
	ownerID := pathParam(c, "ownerID")
	before, _ := h.owners.Get(ownerID)
	ids, err := h.owners.AddType(ownerID, uint(identInt))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	typesOut, err := h.loadTrustMarkTypes(ids)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	after, _ := h.owners.Get(ownerID)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, after)
	return c.Status(fiber.StatusCreated).JSON(typesOut)
}

func (h *trustMarkOwnersHandlers) deleteType(c fiber.Ctx) error {
	t, err := h.types.Get(pathParam(c, "typeID"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
	}
	ownerID := pathParam(c, "ownerID")
	before, _ := h.owners.Get(ownerID)
	ids, err := h.owners.DeleteType(ownerID, t.ID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// A sub-resource deletion has no after parent state; the parent pre-change is the before state.
	SetAuditDataBefore(c, before)
	return c.JSON(ids)
}

func (h *trustMarkOwnersHandlers) loadTrustMarkTypes(ids []uint) ([]model.TrustMarkType, error) {
	typesOut := make([]model.TrustMarkType, 0, len(ids))
	for _, id := range ids {
		item, err := h.types.Get(strconv.FormatUint(uint64(id), 10))
		if err != nil {
			return nil, err
		}
		typesOut = append(typesOut, *item)
	}
	return typesOut, nil
}

// globalTrustMarkIssuersHandlers groups handlers for global trust mark issuer endpoints.
type globalTrustMarkIssuersHandlers struct {
	issuers model.TrustMarkIssuersStore
	types   model.TrustMarkTypesStore
	legacy  bool
}

func (h *globalTrustMarkIssuersHandlers) list(c fiber.Ctx) error {
	list, err := h.issuers.List()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(list)
}

func (h *globalTrustMarkIssuersHandlers) create(c fiber.Ctx) error {
	var req model.AddTrustMarkIssuer
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if req.IssuerID != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("issuer_id not allowed when creating"))
	}
	if req.Issuer == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("issuer is required"))
	}
	item, err := h.issuers.Create(
		model.AddTrustMarkIssuer{
			Issuer:      req.Issuer,
			Description: req.Description,
		},
	)
	if err != nil {
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("issuer already exists"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// A creation has no before state; the new resource is the after state.
	SetAuditDataAfter(c, item)
	return c.Status(fiber.StatusCreated).JSON(item)
}

func (h *globalTrustMarkIssuersHandlers) get(c fiber.Ctx) error {
	item, err := h.issuers.Get(pathParam(c, "issuerID"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("issuer not found"))
	}
	return c.JSON(item)
}

func (h *globalTrustMarkIssuersHandlers) update(c fiber.Ctx) error {
	var req model.AddTrustMarkIssuer
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if req.Issuer == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("issuer is required"))
	}
	issuerID := pathParam(c, "issuerID")
	before, _ := h.issuers.Get(issuerID)
	item, err := h.issuers.Update(issuerID, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("issuer not found"))
		}
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("issuer already exists"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, item)
	return c.JSON(item)
}

func (h *globalTrustMarkIssuersHandlers) patch(c fiber.Ctx) error {
	issuerID := pathParam(c, "issuerID")
	var pb struct {
		Issuer         *string        `json:"issuer"`
		Description    patchJSONValue `json:"description"`
		TrustMarkTypes *[]string      `json:"trust_mark_types"`
	}
	if err := json.Unmarshal(c.Body(), &pb); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	desc, err := patchResolveString(pb.Description)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid description"))
	}
	before, _ := h.issuers.Get(issuerID)
	req := model.PatchTrustMarkIssuer{Description: desc}
	if !h.legacy && pb.Issuer != nil {
		// issuer rename is a v2-only extension; ignored on v1.
		req.Issuer = pb.Issuer
	}
	item, err := h.issuers.Patch(issuerID, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("issuer not found"))
		}
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest(err.Error()))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	if pb.TrustMarkTypes != nil {
		if _, err := h.issuers.SetTypes(issuerID, *pb.TrustMarkTypes); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
		}
	}
	SetAuditDataBefore(c, before)
	after, _ := h.issuers.Get(issuerID)
	SetAuditDataAfter(c, after)
	return c.JSON(item)
}

func (h *globalTrustMarkIssuersHandlers) delete(c fiber.Ctx) error {
	issuerID := pathParam(c, "issuerID")
	before, _ := h.issuers.Get(issuerID)
	if err := h.issuers.Delete(issuerID); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("issuer not found"))
	}
	// A deletion has no after state; the removed resource is the before state.
	SetAuditDataBefore(c, before)
	return c.SendStatus(fiber.StatusNoContent)
}

func (h *globalTrustMarkIssuersHandlers) listTypes(c fiber.Ctx) error {
	ids, err := h.issuers.Types(pathParam(c, "issuerID"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("issuer not found"))
	}
	typesOut, err := h.loadTrustMarkTypes(ids)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(typesOut)
}

func (h *globalTrustMarkIssuersHandlers) setTypes(c fiber.Ctx) error {
	var typeIdents []string
	if err := c.Bind().Body(&typeIdents); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	issuerID := pathParam(c, "issuerID")
	before, _ := h.issuers.Get(issuerID)
	ids, err := h.issuers.SetTypes(issuerID, typeIdents)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	typesOut, err := h.loadTrustMarkTypes(ids)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	after, _ := h.issuers.Get(issuerID)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, after)
	return c.JSON(typesOut)
}

func (h *globalTrustMarkIssuersHandlers) addType(c fiber.Ctx) error {
	identInt, err := strconv.ParseUint(strings.TrimSpace(string(c.Body())), 10, 64)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body: expected integer"))
	}
	issuerID := pathParam(c, "issuerID")
	before, _ := h.issuers.Get(issuerID)
	ids, err := h.issuers.AddType(issuerID, uint(identInt))
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	typesOut, err := h.loadTrustMarkTypes(ids)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	after, _ := h.issuers.Get(issuerID)
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, after)
	return c.Status(fiber.StatusCreated).JSON(typesOut)
}

func (h *globalTrustMarkIssuersHandlers) deleteType(c fiber.Ctx) error {
	t, err := h.types.Get(pathParam(c, "typeID"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
	}
	issuerID := pathParam(c, "issuerID")
	before, _ := h.issuers.Get(issuerID)
	ids, err := h.issuers.DeleteType(issuerID, t.ID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// A sub-resource deletion has no after parent state; the parent pre-change is the before state.
	SetAuditDataBefore(c, before)
	return c.JSON(ids)
}

func (h *globalTrustMarkIssuersHandlers) loadTrustMarkTypes(ids []uint) ([]model.TrustMarkType, error) {
	typesOut := make([]model.TrustMarkType, 0, len(ids))
	for _, id := range ids {
		item, err := h.types.Get(strconv.FormatUint(uint64(id), 10))
		if err != nil {
			return nil, err
		}
		typesOut = append(typesOut, *item)
	}
	return typesOut, nil
}

// registerTrustMarkOwners registers trust mark owner endpoints.
func registerTrustMarkOwners(r fiber.Router, owners model.TrustMarkOwnersStore, types model.TrustMarkTypesStore, legacy bool) {
	g := r.Group("/trust-marks/owners")
	withCacheWipe := g.Use(entityConfigurationCacheInvalidationMiddleware)

	h := &trustMarkOwnersHandlers{
		owners: owners,
		types:  types,
		legacy: legacy,
	}

	g.Get("/", h.list)
	g.Post("/", h.create)
	g.Get("/:ownerID", h.get)
	g.Put("/:ownerID", h.update)
	withCacheWipe.Patch("/:ownerID", h.patch)
	withCacheWipe.Delete("/:ownerID", h.delete)

	g.Get("/:ownerID/types", h.listTypes)
	withCacheWipe.Put("/:ownerID/types", h.setTypes)
	withCacheWipe.Post("/:ownerID/types", h.addType)
	withCacheWipe.Delete("/:ownerID/types/:typeID", h.deleteType)
}

// registerTrustMarkIssuers registers trust mark issuer endpoints.
func registerTrustMarkIssuers(r fiber.Router, issuers model.TrustMarkIssuersStore, types model.TrustMarkTypesStore, legacy bool) {
	g := r.Group("/trust-marks/issuers")
	withCacheWipe := g.Use(entityConfigurationCacheInvalidationMiddleware)

	h := &globalTrustMarkIssuersHandlers{
		issuers: issuers,
		types:   types,
		legacy:  legacy,
	}

	g.Get("/", h.list)
	g.Post("/", h.create)
	g.Get("/:issuerID", h.get)
	g.Put("/:issuerID", h.update)
	withCacheWipe.Patch("/:issuerID", h.patch)
	withCacheWipe.Delete("/:issuerID", h.delete)

	g.Get("/:issuerID/types", h.listTypes)
	withCacheWipe.Put("/:issuerID/types", h.setTypes)
	withCacheWipe.Post("/:issuerID/types", h.addType)
	withCacheWipe.Delete("/:issuerID/types/:typeID", h.deleteType)
}
