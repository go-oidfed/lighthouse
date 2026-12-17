package adminapi

import (
	"errors"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// TrustMarkConfigInvalidator is implemented by types that cache trust mark configurations
// and need to be invalidated when trust marks change.
type TrustMarkConfigInvalidator interface {
	Invalidate()
}

// handleStoreError handles common store errors and returns appropriate HTTP responses.
// Returns nil if err is nil, otherwise returns an error response.
func handleStoreError(c fiber.Ctx, err error, notFoundMsg string) error {
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[model.NotFoundError](err); ok {
		return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound(notFoundMsg))
	}
	if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
		return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	if _, ok := errors.AsType[model.ValidationError](err); ok {
		return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
	}
	return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
}

// registerEntityTrustMarks wires handlers for managing trust marks in the entity configuration.
// The configInvalidator is called after successful mutations to invalidate cached configs.
func registerEntityTrustMarks(
	r fiber.Router,
	basePath string,
	store model.PublishedTrustMarksStore,
	configInvalidator TrustMarkConfigInvalidator,
	legacy bool, // true = v1 admin API: PATCH predates trust_mark_type rename
) {
	g := r.Group(basePath)
	withCacheWipe := g.Use(entityConfigurationCacheInvalidationMiddleware)

	// Helper to invalidate config cache after successful mutations
	invalidateConfigs := func() {
		if configInvalidator != nil {
			configInvalidator.Invalidate()
		}
	}

	// GET / - List all trust marks
	g.Get(
		"/", func(c fiber.Ctx) error {
			items, err := store.List()
			if err != nil {
				return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
			}
			return c.JSON(items)
		},
	)

	// POST / - Create a trust mark
	withCacheWipe.Post(
		"/", func(c fiber.Ctx) error {
			var req model.AddTrustMark
			if err := c.Bind().Body(&req); err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
			}
			item, err := store.Create(req)
			if err != nil {
				return handleStoreError(c, err, "trust mark not found")
			}
			SetAuditDataAfter(c, item)
			invalidateConfigs()
			return c.Status(fiber.StatusCreated).JSON(item)
		},
	)

	// GET /:trustMarkID - Get a single trust mark
	g.Get(
		"/:trustMarkID", func(c fiber.Ctx) error {
			item, err := store.Get(pathParam(c, "trustMarkID"))
			if err != nil {
				return handleStoreError(c, err, "trust mark not found")
			}
			return c.JSON(item)
		},
	)

	// PUT /:trustMarkID - Replace a trust mark entirely
	withCacheWipe.Put(
		"/:trustMarkID", func(c fiber.Ctx) error {
			var req model.AddTrustMark
			if err := c.Bind().Body(&req); err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
			}
			id := pathParam(c, "trustMarkID")
			before, _ := store.Get(id)
			item, err := store.Update(id, req)
			if err != nil {
				return handleStoreError(c, err, "trust mark not found")
			}
			SetAuditDataBefore(c, before)
			SetAuditDataAfter(c, item)
			invalidateConfigs()
			return c.JSON(item)
		},
	)

	// PATCH /:trustMarkID - Partially update a trust mark
	withCacheWipe.Patch(
		"/:trustMarkID", func(c fiber.Ctx) error {
			var req model.UpdateTrustMark
			if err := c.Bind().Body(&req); err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
			}
			if legacy {
				// trust_mark_type rename is a v2-only extension; on v1 ignore
				// the field to keep the legacy contract unchanged (it was
				// previously silently dropped by the binder).
				req.TrustMarkType = nil
			}
			id := pathParam(c, "trustMarkID")
			before, _ := store.Get(id)
			item, err := store.Patch(id, req)
			if err != nil {
				return handleStoreError(c, err, "trust mark not found")
			}
			SetAuditDataBefore(c, before)
			SetAuditDataAfter(c, item)
			invalidateConfigs()
			return c.JSON(item)
		},
	)

	// DELETE /:trustMarkID - Delete a trust mark
	withCacheWipe.Delete(
		"/:trustMarkID", func(c fiber.Ctx) error {
			id := pathParam(c, "trustMarkID")
			before, _ := store.Get(id)
			if err := store.Delete(id); err != nil {
				return handleStoreError(c, err, "trust mark not found")
			}
			SetAuditDataBefore(c, before)
			invalidateConfigs()
			return c.SendStatus(fiber.StatusNoContent)
		},
	)
}
