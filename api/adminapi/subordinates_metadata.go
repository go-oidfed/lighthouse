package adminapi

import (
	"encoding/json"
	"errors"
	"maps"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// registerSubordinateMetadata registers metadata endpoints for subordinates.
func registerSubordinateMetadata(
	r fiber.Router,
	storages model.Backends,
) {
	g := r.Group("/subordinates/:subordinateID/metadata")
	withCacheWipe := g.Use(subordinateStatementsCacheInvalidationMiddleware(storages.Subordinates))

	// GET / - Get full subordinate-specific metadata
	g.Get("/", handleGetSubordinateMetadata(storages.Subordinates))

	// PUT / - Replace full subordinate-specific metadata (transactional)
	withCacheWipe.Put("/", handlePutSubordinateMetadata(storages))

	// PATCH / - Partially update subordinate-specific metadata (merge-patch)
	withCacheWipe.Patch("/", handlePatchSubordinateMetadata(storages))

	// Entity type endpoints
	g.Get("/:entityType", handleGetSubordinateMetadataEntityType(storages.Subordinates))
	withCacheWipe.Put("/:entityType", handlePutSubordinateMetadataEntityType(storages))
	withCacheWipe.Post("/:entityType", handlePostSubordinateMetadataEntityType(storages))
	withCacheWipe.Delete("/:entityType", handleDeleteSubordinateMetadataEntityType(storages))

	// Claim endpoints
	g.Get("/:entityType/:claim", handleGetSubordinateMetadataClaim(storages.Subordinates))
	withCacheWipe.Put("/:entityType/:claim", handlePutSubordinateMetadataClaim(storages))
	withCacheWipe.Delete("/:entityType/:claim", handleDeleteSubordinateMetadataClaim(storages))
}

func handleGetSubordinateMetadata(subordinates model.SubordinateStorageBackend) fiber.Handler {
	return func(c fiber.Ctx) error {
		info, ok := handleSubordinateLookup(c, subordinates)
		if !ok {
			return nil
		}
		if info.Metadata == nil {
			return writeNotFound(c, "metadata not found")
		}
		return c.JSON(info.Metadata)
	}
}

func handlePutSubordinateMetadata(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		var body oidfed.Metadata
		if err := c.Bind().Body(&body); err != nil {
			return writeBadBody(c)
		}

		var result *oidfed.Metadata
		var before, after *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				info, err := getSubordinateByDBIDForUpdate(tx.Subordinates, id)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}

				before = cloneSubordinateInfo(info)
				info.Metadata = &body
				if err := tx.Subordinates.Update(info.EntityID, *info); err != nil {
					return err
				}
				after = info
				// Record metadata update event within transaction
				if err := RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeMetadataUpdated, WithActor(GetActor(c)),
				); err != nil {
					return err
				}
				result = &body
				return nil
			},
		)

		if err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return writeNotFound(c, err.Error())
			}
			return writeServerError(c, err)
		}
		SetAuditDataBefore(c, before)
		SetAuditDataAfter(c, after)
		return c.JSON(result)
	}
}

// handlePatchSubordinateMetadata partially updates the subordinate-specific
// metadata (merge-patch): only entity types in the body change and null
// removes an entity type's metadata.
func handlePatchSubordinateMetadata(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		patch, err := validMergePatchBody(c.Body())
		if err != nil {
			return writeBadBody(c)
		}

		var result *oidfed.Metadata
		var before, after *model.ExtendedSubordinateInfo
		err = storages.InTransaction(
			func(tx *model.Backends) error {
				info, err := getSubordinateByDBIDForUpdate(tx.Subordinates, id)
				if err != nil {
					return err
				}
				before = cloneSubordinateInfo(info)
				merged, err := mergePatchObject(info.Metadata, patch)
				if err != nil {
					return err
				}
				info.Metadata = merged
				if err := tx.Subordinates.Update(info.EntityID, *info); err != nil {
					return err
				}
				after = info
				result = merged
				return RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeMetadataUpdated, WithActor(GetActor(c)),
				)
			},
		)

		if err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return writeNotFound(c, err.Error())
			}
			return writeServerError(c, err)
		}
		SetAuditDataBefore(c, before)
		SetAuditDataAfter(c, after)
		return c.JSON(result)
	}
}

func handleGetSubordinateMetadataEntityType(subordinates model.SubordinateStorageBackend) fiber.Handler {
	return func(c fiber.Ctx) error {
		et := pathParam(c, "entityType")
		info, ok := handleSubordinateLookup(c, subordinates)
		if !ok {
			return nil
		}
		m := getEntityMetadata(info.Metadata, et)
		if m == nil {
			return writeNotFound(c, "metadata not found")
		}
		return c.JSON(m)
	}
}

func handlePutSubordinateMetadataEntityType(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		et := pathParam(c, "entityType")
		var body map[string]any
		if err := json.Unmarshal(c.Body(), &body); err != nil {
			return writeBadBody(c)
		}

		var result map[string]any
		var before, after *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				info, err := getSubordinateByDBIDForUpdate(tx.Subordinates, id)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}

				before = cloneSubordinateInfo(info)
				if info.Metadata == nil {
					info.Metadata = &oidfed.Metadata{}
				}
				setEntityMetadata(info.Metadata, et, body)
				if err := tx.Subordinates.Update(info.EntityID, *info); err != nil {
					return err
				}
				after = info
				// Record metadata update event within transaction
				if err := RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeMetadataUpdated, WithMessage("entity type: "+et),
					WithActor(GetActor(c)),
				); err != nil {
					return err
				}
				result = body
				return nil
			},
		)

		if err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return writeNotFound(c, err.Error())
			}
			return writeServerError(c, err)
		}
		SetAuditDataBefore(c, before)
		SetAuditDataAfter(c, after)
		return c.JSON(result)
	}
}

func handlePostSubordinateMetadataEntityType(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		et := pathParam(c, "entityType")
		var body map[string]any
		if err := json.Unmarshal(c.Body(), &body); err != nil {
			return writeBadBody(c)
		}

		var result map[string]any
		var before, after *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				info, err := getSubordinateByDBIDForUpdate(tx.Subordinates, id)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}

				before = cloneSubordinateInfo(info)
				if info.Metadata == nil {
					info.Metadata = &oidfed.Metadata{}
				}
				existing := getEntityMetadata(info.Metadata, et)
				if existing == nil {
					existing = map[string]any{}
				}
				maps.Copy(existing, body)
				setEntityMetadata(info.Metadata, et, existing)
				if err := tx.Subordinates.Update(info.EntityID, *info); err != nil {
					return err
				}
				after = info
				// Record metadata update event within transaction
				if err := RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeMetadataUpdated, WithMessage("entity type: "+et),
					WithActor(GetActor(c)),
				); err != nil {
					return err
				}
				result = existing
				return nil
			},
		)

		if err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return writeNotFound(c, err.Error())
			}
			return writeServerError(c, err)
		}
		SetAuditDataBefore(c, before)
		SetAuditDataAfter(c, after)
		return c.JSON(result)
	}
}

func handleDeleteSubordinateMetadataEntityType(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		et := pathParam(c, "entityType")

		var before *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				info, err := getSubordinateByDBIDForUpdate(tx.Subordinates, id)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}

				before = cloneSubordinateInfo(info)
				if getEntityMetadata(info.Metadata, et) == nil {
					return model.NotFoundError("metadata not found")
				}
				if info.Metadata == nil {
					info.Metadata = &oidfed.Metadata{}
				}
				deleteEntityMetadata(info.Metadata, et)
				if err := tx.Subordinates.Update(info.EntityID, *info); err != nil {
					return err
				}
				// Record metadata deleted event within transaction
				return RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeMetadataDeleted, WithMessage("entity type: "+et),
					WithActor(GetActor(c)),
				)
			},
		)

		if err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return writeNotFound(c, err.Error())
			}
			return writeServerError(c, err)
		}
		SetAuditDataBefore(c, before)
		return c.SendStatus(fiber.StatusNoContent)
	}
}

func handleGetSubordinateMetadataClaim(subordinates model.SubordinateStorageBackend) fiber.Handler {
	return func(c fiber.Ctx) error {
		et := pathParam(c, "entityType")
		claim := pathParam(c, "claim")
		info, ok := handleSubordinateLookup(c, subordinates)
		if !ok {
			return nil
		}
		m := getEntityMetadata(info.Metadata, et)
		if m == nil {
			return writeNotFound(c, "metadata not found")
		}
		v, found := m[claim]
		if !found {
			return writeNotFound(c, "metadata not found")
		}
		return c.JSON(v)
	}
}

func handlePutSubordinateMetadataClaim(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		et := pathParam(c, "entityType")
		claim := pathParam(c, "claim")
		var body any
		if err := json.Unmarshal(c.Body(), &body); err != nil {
			return writeBadBody(c)
		}

		var result any
		var created bool
		var before, after *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				info, err := getSubordinateByDBIDForUpdate(tx.Subordinates, id)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}

				before = cloneSubordinateInfo(info)
				created = false
				if info.Metadata == nil {
					info.Metadata = &oidfed.Metadata{}
				}
				m := getEntityMetadata(info.Metadata, et)
				if m == nil {
					m = map[string]any{}
					created = true
				}
				if _, ok := m[claim]; !ok {
					created = true
				}
				m[claim] = body
				setEntityMetadata(info.Metadata, et, m)
				if err := tx.Subordinates.Update(info.EntityID, *info); err != nil {
					return err
				}
				after = info
				// Record metadata update event within transaction
				if err := RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeMetadataUpdated, WithMessage(et+"."+claim),
					WithActor(GetActor(c)),
				); err != nil {
					return err
				}
				result = body
				return nil
			},
		)

		if err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return writeNotFound(c, err.Error())
			}
			return writeServerError(c, err)
		}
		SetAuditDataBefore(c, before)
		SetAuditDataAfter(c, after)
		if created {
			return c.Status(fiber.StatusCreated).JSON(result)
		}
		return c.JSON(result)
	}
}

func handleDeleteSubordinateMetadataClaim(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		et := pathParam(c, "entityType")
		claim := pathParam(c, "claim")

		var before *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				info, err := getSubordinateByDBIDForUpdate(tx.Subordinates, id)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}

				before = cloneSubordinateInfo(info)
				m := getEntityMetadata(info.Metadata, et)
				if m == nil {
					return model.NotFoundError("metadata not found")
				}
				if _, ok := m[claim]; !ok {
					return model.NotFoundError("metadata not found")
				}
				delete(m, claim)
				if info.Metadata == nil {
					info.Metadata = &oidfed.Metadata{}
				}
				setEntityMetadata(info.Metadata, et, m)
				if err := tx.Subordinates.Update(info.EntityID, *info); err != nil {
					return err
				}
				// Record metadata deleted event within transaction
				return RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeMetadataDeleted, WithMessage(et+"."+claim),
					WithActor(GetActor(c)),
				)
			},
		)

		if err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return writeNotFound(c, err.Error())
			}
			return writeServerError(c, err)
		}
		SetAuditDataBefore(c, before)
		return c.SendStatus(fiber.StatusNoContent)
	}
}

// cloneSubordinateInfo returns a deep copy of info so a pre-mutation snapshot
// of a subordinate can be captured before an in-place mutation (data_before).
// On a marshal failure it falls back to a shallow copy rather than losing the
// snapshot entirely.
func cloneSubordinateInfo(info *model.ExtendedSubordinateInfo) *model.ExtendedSubordinateInfo {
	if info == nil {
		return nil
	}
	clone := *info
	if b, err := json.Marshal(info); err == nil {
		if err := json.Unmarshal(b, &clone); err == nil {
			return &clone
		}
	}
	return &clone
}
