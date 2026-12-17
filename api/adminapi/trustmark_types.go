package adminapi

import (
	"encoding/json"
	"errors"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// trustMarkTypesHandlers groups handlers for trust mark type endpoints.
type trustMarkTypesHandlers struct {
	storages model.Backends
	legacy   bool
}

func (h *trustMarkTypesHandlers) store() model.TrustMarkTypesStore {
	return h.storages.TrustMarkTypes
}

func (h *trustMarkTypesHandlers) list(c fiber.Ctx) error {
	items, err := h.store().List()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(items)
}

func (h *trustMarkTypesHandlers) create(c fiber.Ctx) error {
	var req model.AddTrustMarkType
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	if req.TrustMarkType == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("trust_mark_type is required"))
	}
	if req.TrustMarkOwner != nil && req.TrustMarkOwner.OwnerID == nil {
		if req.TrustMarkOwner.EntityID == "" {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("entity_id is required"))
		}
		if req.TrustMarkOwner.JWKS.IsEmpty() {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("jwks is required"))
		}
	}
	item, err := h.store().Create(req)
	if err != nil {
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("trust mark type already exists"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// A creation has no before state; the new resource is the after state.
	SetAuditDataAfter(c, item)
	return c.Status(fiber.StatusCreated).JSON(item)
}

func (h *trustMarkTypesHandlers) get(c fiber.Ctx) error {
	item, err := h.store().Get(pathParam(c, "trustMarkTypeID"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
	}
	return c.JSON(item)
}

func (h *trustMarkTypesHandlers) update(c fiber.Ctx) error {
	trustMarkTypeID := pathParam(c, "trustMarkTypeID")
	var req model.AddTrustMarkType
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if req.TrustMarkType == "" {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("trust_mark_type is required"))
	}

	before, _ := h.store().Get(trustMarkTypeID)
	var item *model.TrustMarkType
	err := h.storages.InTransaction(
		func(tx *model.Backends) error {
			txStore := tx.TrustMarkTypes
			var err error
			item, err = txStore.Update(trustMarkTypeID, req)
			if err != nil {
				return err
			}

			if req.TrustMarkOwner != nil {
				if err := h.updateOwnerInTx(txStore, trustMarkTypeID, req); err != nil {
					return err
				}
			}

			if len(req.TrustMarkIssuers) > 0 {
				if _, err := txStore.SetIssuers(trustMarkTypeID, req.TrustMarkIssuers); err != nil {
					return err
				}
			}
			return nil
		},
	)

	if err != nil {
		return h.handleTxError(c, err)
	}
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, item)
	return c.JSON(item)
}

func (*trustMarkTypesHandlers) updateOwnerInTx(
	txStore model.TrustMarkTypesStore, trustMarkTypeID string, req model.AddTrustMarkType,
) error {
	if _, err := txStore.UpdateOwner(trustMarkTypeID, *req.TrustMarkOwner); err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			if req.TrustMarkOwner.OwnerID == nil {
				if req.TrustMarkOwner.EntityID == "" {
					return model.ValidationError("entity_id is required")
				}
				if req.TrustMarkOwner.JWKS.IsEmpty() {
					return model.ValidationError("jwks is required")
				}
				if _, err := txStore.CreateOwner(trustMarkTypeID, *req.TrustMarkOwner); err != nil {
					return err
				}
				return nil
			}
			return model.NotFoundError("trust mark owner not found")
		}
		return err
	}
	return nil
}

func (h *trustMarkTypesHandlers) delete(c fiber.Ctx) error {
	id := pathParam(c, "trustMarkTypeID")
	before, _ := h.store().Get(id)
	if err := h.store().Delete(id); err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// A deletion has no after state; the removed resource is the before state.
	SetAuditDataBefore(c, before)
	return c.SendStatus(fiber.StatusNoContent)
}

// patch partially updates a trust mark type (merge-patch): only the provided
// fields change. Identity cannot be changed via PATCH. Relations (owner,
// issuers) are managed in the same transaction as the PUT path.
func (h *trustMarkTypesHandlers) patch(c fiber.Ctx) error {
	trustMarkTypeID := pathParam(c, "trustMarkTypeID")
	before, _ := h.store().Get(trustMarkTypeID)
	var pb struct {
		TrustMarkType    *string                     `json:"trust_mark_type"`
		Description      patchJSONValue              `json:"description"`
		TrustMarkIssuers *[]model.AddTrustMarkIssuer `json:"trust_mark_issuers"`
		TrustMarkOwner   patchJSONValue              `json:"trust_mark_owner"`
	}
	if err := json.Unmarshal(c.Body(), &pb); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	desc, err := patchResolveString(pb.Description)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid description"))
	}
	p := model.PatchTrustMarkType{
		Description:      desc,
		TrustMarkIssuers: pb.TrustMarkIssuers,
	}
	if !h.legacy && pb.TrustMarkType != nil {
		// trust_mark_type rename is a v2-only extension; ignored on v1.
		p.TrustMarkType = pb.TrustMarkType
	}

	// Apply relation updates (owner, issuers) in a transaction, as PUT does.
	// On v2 PATCH may also rename the type (trust_mark_type); on v1 that field
	// is ignored, so renaming still requires PUT.
	var item *model.TrustMarkType
	err = h.storages.InTransaction(
		func(tx *model.Backends) error {
			txStore := tx.TrustMarkTypes
			switch {
			case pb.TrustMarkOwner.Null:
				// Explicit null clears the linked owner.
				if err := txStore.DeleteOwner(trustMarkTypeID); err != nil {
					return err
				}
			case pb.TrustMarkOwner.Set:
				var ao model.AddTrustMarkOwner
				if err := json.Unmarshal(pb.TrustMarkOwner.Raw, &ao); err != nil {
					return err
				}
				if err := h.updateOwnerInTx(txStore, trustMarkTypeID, model.AddTrustMarkType{TrustMarkOwner: &ao}); err != nil {
					return err
				}
			}
			if pb.TrustMarkIssuers != nil && len(*pb.TrustMarkIssuers) > 0 {
				if _, err := txStore.SetIssuers(trustMarkTypeID, *pb.TrustMarkIssuers); err != nil {
					return err
				}
			}
			return nil
		},
	)
	if err != nil {
		return h.handleTxError(c, err)
	}

	// Persist the scalar description and/or rename separately (patch runs when
	// either is present; `null` description is &"").
	if p.Description != nil || p.TrustMarkType != nil {
		if item, err = h.store().Patch(trustMarkTypeID, p); err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
			}
			if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
				return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("trust mark type already exists"))
			}
			return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
		}
	} else {
		var e error
		if item, e = h.store().Get(trustMarkTypeID); e != nil {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
		}
	}
	SetAuditDataBefore(c, before)
	SetAuditDataAfter(c, item)
	return c.JSON(item)
}

func (*trustMarkTypesHandlers) handleTxError(c fiber.Ctx, err error) error {
	if _, ok := errors.AsType[model.NotFoundError](err); ok {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound(err.Error()))
	}
	if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
		return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("trust mark type already exists"))
	}
	if _, ok := errors.AsType[model.ValidationError](err); ok {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
}

// trustMarkIssuersHandlers groups handlers for trust mark issuers endpoints.
type trustMarkIssuersHandlers struct {
	store model.TrustMarkTypesStore
}

func (h *trustMarkIssuersHandlers) list(c fiber.Ctx) error {
	issuers, err := h.store.ListIssuers(pathParam(c, "trustMarkTypeID"))
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(issuers)
}

func (h *trustMarkIssuersHandlers) set(c fiber.Ctx) error {
	var req []model.AddTrustMarkIssuer
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	trustMarkTypeID := pathParam(c, "trustMarkTypeID")
	parentBefore, _ := h.store.Get(trustMarkTypeID)
	issuers, err := h.store.SetIssuers(trustMarkTypeID, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// Parent snapshot: the parent type is the audited resource for a
	// sub-resource mutation.
	SetAuditDataBefore(c, parentBefore)
	parentAfter, err := h.store.Get(trustMarkTypeID)
	if err == nil {
		SetAuditDataAfter(c, parentAfter)
	}
	return c.JSON(issuers)
}

func (h *trustMarkIssuersHandlers) add(c fiber.Ctx) error {
	var issuer model.AddTrustMarkIssuer
	if err := c.Bind().Body(&issuer); err != nil || (issuer.Issuer == "" && issuer.IssuerID == nil) {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	trustMarkTypeID := pathParam(c, "trustMarkTypeID")
	parentBefore, _ := h.store.Get(trustMarkTypeID)
	issuers, err := h.store.AddIssuer(trustMarkTypeID, issuer)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// Parent snapshot: the parent type is the audited resource for a
	// sub-resource mutation.
	SetAuditDataBefore(c, parentBefore)
	parentAfter, err := h.store.Get(trustMarkTypeID)
	if err == nil {
		SetAuditDataAfter(c, parentAfter)
	}
	return c.Status(fiber.StatusCreated).JSON(issuers)
}

func (h *trustMarkIssuersHandlers) delete(c fiber.Ctx) error {
	trustMarkTypeID := pathParam(c, "trustMarkTypeID")
	issuerIDParam := pathParam(c, "issuerID")

	issuerID, err := h.resolveIssuerID(trustMarkTypeID, issuerIDParam)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("issuer not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	if issuerID == 0 {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("issuer not found"))
	}

	// A sub-resource deletion captures only the parent's pre-change state.
	parentBefore, _ := h.store.Get(trustMarkTypeID)
	issuers, err := h.store.DeleteIssuerByID(trustMarkTypeID, issuerID)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	SetAuditDataBefore(c, parentBefore)
	return c.JSON(issuers)
}

func (h *trustMarkIssuersHandlers) resolveIssuerID(trustMarkTypeID, issuerIDParam string) (uint, error) {
	// Try parsing as numeric ID
	var issuerID uint
	isNumeric := true
	for _, ch := range issuerIDParam {
		if ch < '0' || ch > '9' {
			isNumeric = false
			break
		}
		issuerID = issuerID*10 + uint(ch-'0')
	}
	if isNumeric && issuerID > 0 {
		return issuerID, nil
	}

	// Not numeric - resolve by issuer string
	if _, err := h.store.AddIssuer(trustMarkTypeID, model.AddTrustMarkIssuer{Issuer: issuerIDParam}); err != nil {
		return 0, err
	}

	list, err := h.store.ListIssuers(trustMarkTypeID)
	if err != nil {
		return 0, err
	}
	for _, iss := range list {
		if iss.Issuer == issuerIDParam {
			return iss.ID, nil
		}
	}
	return 0, nil
}

// trustMarkOwnerHandlers groups handlers for trust mark owner endpoints.
type trustMarkOwnerHandlers struct {
	store model.TrustMarkTypesStore
}

func (h *trustMarkOwnerHandlers) get(c fiber.Ctx) error {
	owner, err := h.store.GetOwner(pathParam(c, "trustMarkTypeID"))
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark owner not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	return c.JSON(owner)
}

func (h *trustMarkOwnerHandlers) update(c fiber.Ctx) error {
	var req model.AddTrustMarkOwner
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	if req.EntityID == "" && req.OwnerID == nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("entity_id or owner_id is required"))
	}
	trustMarkTypeID := pathParam(c, "trustMarkTypeID")
	parentBefore, _ := h.store.Get(trustMarkTypeID)
	owner, err := h.store.UpdateOwner(trustMarkTypeID, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark owner not found"))
		}
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("trust mark owner already exists"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// Parent snapshot: the parent type is the audited resource for a
	// sub-resource mutation.
	SetAuditDataBefore(c, parentBefore)
	if parentAfter, e := h.store.Get(trustMarkTypeID); e == nil {
		SetAuditDataAfter(c, parentAfter)
	}
	return c.JSON(owner)
}

func (h *trustMarkOwnerHandlers) create(c fiber.Ctx) error {
	var req model.AddTrustMarkOwner
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
	}
	// New-owner creation requires a JWKS; the owner_id branch links an
	// existing global owner and needs none (matches the AddTrustMarkOwner
	// oneOf in the OpenAPI spec).
	if req.OwnerID == nil {
		if req.EntityID == "" {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("entity_id is required"))
		}
		if req.JWKS.IsEmpty() {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("jwks is required"))
		}
	}
	trustMarkTypeID := pathParam(c, "trustMarkTypeID")
	parentBefore, _ := h.store.Get(trustMarkTypeID)
	owner, err := h.store.CreateOwner(trustMarkTypeID, req)
	if err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark type not found"))
		}
		if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
			return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("trust mark owner already exists"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	// Parent snapshot: the parent type is the audited resource for a
	// sub-resource mutation.
	SetAuditDataBefore(c, parentBefore)
	if parentAfter, e := h.store.Get(trustMarkTypeID); e == nil {
		SetAuditDataAfter(c, parentAfter)
	}
	return c.Status(fiber.StatusCreated).JSON(owner)
}

func (h *trustMarkOwnerHandlers) delete(c fiber.Ctx) error {
	trustMarkTypeID := pathParam(c, "trustMarkTypeID")
	// A sub-resource deletion captures only the parent's pre-change state.
	parentBefore, _ := h.store.Get(trustMarkTypeID)
	if err := h.store.DeleteOwner(trustMarkTypeID); err != nil {
		if _, ok := errors.AsType[model.NotFoundError](err); ok {
			return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("trust mark owner not found"))
		}
		return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	SetAuditDataBefore(c, parentBefore)
	return c.SendStatus(fiber.StatusNoContent)
}

// registerTrustMarkTypes wires handlers for trust mark types, issuers, and owners.
func registerTrustMarkTypes(r fiber.Router, storages model.Backends, legacy bool) {
	store := storages.TrustMarkTypes
	g := r.Group("/trust-marks/types")
	withCacheWipe := g.Use(entityConfigurationCacheInvalidationMiddleware)

	typesH := &trustMarkTypesHandlers{storages: storages, legacy: legacy}
	issuersH := &trustMarkIssuersHandlers{store: store}
	ownerH := &trustMarkOwnerHandlers{store: store}

	// Trust mark types
	g.Get("/", typesH.list)
	withCacheWipe.Post("/", typesH.create)
	g.Get("/:trustMarkTypeID", typesH.get)
	withCacheWipe.Put("/:trustMarkTypeID", typesH.update)
	withCacheWipe.Patch("/:trustMarkTypeID", typesH.patch)
	withCacheWipe.Delete("/:trustMarkTypeID", typesH.delete)

	// Issuers
	g.Get("/:trustMarkTypeID/issuers", issuersH.list)
	withCacheWipe.Put("/:trustMarkTypeID/issuers", issuersH.set)
	withCacheWipe.Post("/:trustMarkTypeID/issuers", issuersH.add)
	withCacheWipe.Delete("/:trustMarkTypeID/issuers/:issuerID", issuersH.delete)

	// Owner
	g.Get("/:trustMarkTypeID/owner", ownerH.get)
	withCacheWipe.Put("/:trustMarkTypeID/owner", ownerH.update)
	withCacheWipe.Post("/:trustMarkTypeID/owner", ownerH.create)
	withCacheWipe.Delete("/:trustMarkTypeID/owner", ownerH.delete)
}
