package adminapi

import (
	"errors"
	"strconv"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// registerSubordinateAdditionalClaims adds handlers for subordinate-specific additional claims.
// All write operations are wrapped in transactions for atomicity.
func registerSubordinateAdditionalClaims(
	r fiber.Router,
	storages model.Backends,
) {
	g := r.Group("/subordinates/:subordinateID/additional-claims")
	withCacheWipe := g.Use(subordinateStatementsCacheInvalidationMiddleware(storages.Subordinates))

	// GET / - List all additional claims for a subordinate
	g.Get("/", handleListSubordinateAdditionalClaims(storages.Subordinates))

	// PUT / - Replace all additional claims for a subordinate (transactional)
	withCacheWipe.Put("/", handlePutSubordinateAdditionalClaims(storages))

	// POST / - Create a single additional claim (transactional)
	withCacheWipe.Post("/", handlePostSubordinateAdditionalClaim(storages))

	// GET /:additionalClaimsID - Get a single additional claim
	g.Get("/:additionalClaimsID", handleGetSubordinateAdditionalClaim(storages.Subordinates))

	// PUT /:additionalClaimsID - Update a single additional claim (transactional)
	withCacheWipe.Put("/:additionalClaimsID", handleUpdateSubordinateAdditionalClaim(storages))

	// DELETE /:additionalClaimsID - Delete a single additional claim (transactional)
	withCacheWipe.Delete("/:additionalClaimsID", handleDeleteSubordinateAdditionalClaim(storages))
}

func handleListSubordinateAdditionalClaims(subordinates model.SubordinateStorageBackend) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		claims, err := subordinates.ListAdditionalClaims(id)
		if err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return writeNotFound(c, err.Error())
			}
			return writeServerError(c, err)
		}
		return c.JSON(claims)
	}
}

func handlePutSubordinateAdditionalClaims(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		var req []model.AddAdditionalClaim
		if err := c.Bind().Body(&req); err != nil {
			return writeBadBody(c)
		}

		var result []model.SubordinateAdditionalClaim
		var before *model.ExtendedSubordinateInfo
		var after *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				// Verify subordinate exists and get info for event
				info, err := tx.Subordinates.GetByDBID(id)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}
				before = info

				claims, err := tx.Subordinates.SetAdditionalClaims(id, req)
				if err != nil {
					return err
				}
				result = claims

				after, err = tx.Subordinates.GetByDBID(id)
				if err != nil {
					return err
				}
				return RecordEventWithAudit(c, tx.SubordinateEvents, info.ID, model.EventTypeClaimsUpdated, WithActor(GetActor(c)))
			},
		)
		if err != nil {
			return handleTxError(c, err)
		}
		SetAuditDataBefore(c, before)
		SetAuditDataAfter(c, after)
		return c.JSON(result)
	}
}

func handlePostSubordinateAdditionalClaim(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		id := pathParam(c, "subordinateID")
		var req model.AddAdditionalClaim
		if err := c.Bind().Body(&req); err != nil {
			return writeBadBody(c)
		}

		var result *model.SubordinateAdditionalClaim
		var before *model.ExtendedSubordinateInfo
		var after *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				// Verify subordinate exists and get info for event
				info, err := tx.Subordinates.GetByDBID(id)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}
				before = info

				claim, err := tx.Subordinates.CreateAdditionalClaim(id, req)
				if err != nil {
					return err
				}
				result = claim

				after, err = tx.Subordinates.GetByDBID(id)
				if err != nil {
					return err
				}
				return RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeClaimsUpdated, WithMessage("claim: "+req.Claim),
					WithActor(GetActor(c)),
				)
			},
		)
		if err != nil {
			if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
				return writeConflict(c, err.Error())
			}
			return handleTxError(c, err)
		}
		SetAuditDataBefore(c, before)
		SetAuditDataAfter(c, after)
		return c.Status(fiber.StatusCreated).JSON(result)
	}
}

func handleGetSubordinateAdditionalClaim(subordinates model.SubordinateStorageBackend) fiber.Handler {
	return func(c fiber.Ctx) error {
		subID := pathParam(c, "subordinateID")
		claimID := pathParam(c, "additionalClaimsID")
		claim, err := subordinates.GetAdditionalClaim(subID, claimID)
		if err != nil {
			if _, ok := errors.AsType[model.NotFoundError](err); ok {
				return writeNotFound(c, err.Error())
			}
			return writeServerError(c, err)
		}
		return c.JSON(claim)
	}
}

func handleUpdateSubordinateAdditionalClaim(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		subID := pathParam(c, "subordinateID")
		claimID := pathParam(c, "additionalClaimsID")
		var req model.AddAdditionalClaim
		if err := c.Bind().Body(&req); err != nil {
			return writeBadBody(c)
		}
		if req.Claim == "" {
			return writeBadRequest(c, "claim is required")
		}

		var result *model.SubordinateAdditionalClaim
		var before *model.ExtendedSubordinateInfo
		var after *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				// Verify subordinate exists and get info for event
				info, err := tx.Subordinates.GetByDBID(subID)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}
				before = info

				claim, err := tx.Subordinates.UpdateAdditionalClaim(subID, claimID, req)
				if err != nil {
					return err
				}
				result = claim

				after, err = tx.Subordinates.GetByDBID(subID)
				if err != nil {
					return err
				}
				return RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeClaimsUpdated, WithMessage("claim: "+req.Claim),
					WithActor(GetActor(c)),
				)
			},
		)
		if err != nil {
			if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
				return writeConflict(c, err.Error())
			}
			return handleTxError(c, err)
		}
		SetAuditDataBefore(c, before)
		SetAuditDataAfter(c, after)
		return c.JSON(result)
	}
}

func handleDeleteSubordinateAdditionalClaim(storages model.Backends) fiber.Handler {
	return func(c fiber.Ctx) error {
		subID := pathParam(c, "subordinateID")
		claimID := pathParam(c, "additionalClaimsID")

		var before *model.ExtendedSubordinateInfo
		err := storages.InTransaction(
			func(tx *model.Backends) error {
				// Verify subordinate exists and get info for event
				info, err := tx.Subordinates.GetByDBID(subID)
				if err != nil {
					return err
				}
				if info == nil {
					return model.NotFoundError("subordinate not found")
				}
				before = info

				if err := tx.Subordinates.DeleteAdditionalClaim(subID, claimID); err != nil {
					return err
				}
				return RecordEventWithAudit(c,
					tx.SubordinateEvents, info.ID, model.EventTypeClaimDeleted, WithMessage("claim ID: "+claimID),
					WithActor(GetActor(c)),
				)

			},
		)
		if err != nil {
			return handleTxError(c, err)
		}
		SetAuditDataBefore(c, before)
		return c.SendStatus(fiber.StatusNoContent)
	}
}

// generalAdditionalClaim represents an additional claim stored in the KV store.
type generalAdditionalClaim struct {
	ID    int    `json:"id"`
	Claim string `json:"claim"`
	Value any    `json:"value"`
	Crit  bool   `json:"crit"`
}

// registerGeneralAdditionalClaims adds handlers for general additional claims applied to all subordinates.
func registerGeneralAdditionalClaims(r fiber.Router, kv model.KeyValueStore) {
	g := r.Group("/subordinates/additional-claims")
	withCacheWipe := g.Use(subordinateStatementsCacheInvalidationMiddleware(nil))

	// GET / - List all general additional claims
	g.Get("/", handleListGeneralAdditionalClaims(kv))

	// PUT / - Replace all general additional claims
	withCacheWipe.Put("/", handlePutGeneralAdditionalClaims(kv))

	// POST / - Add a single general additional claim
	withCacheWipe.Post("/", handlePostGeneralAdditionalClaim(kv))

	// GET /:additionalClaimsID - Get a single general additional claim
	g.Get("/:additionalClaimsID", handleGetGeneralAdditionalClaim(kv))

	// PUT /:additionalClaimsID - Update a single general additional claim
	withCacheWipe.Put("/:additionalClaimsID", handleUpdateGeneralAdditionalClaim(kv))

	// DELETE /:additionalClaimsID - Delete a single general additional claim
	withCacheWipe.Delete("/:additionalClaimsID", handleDeleteGeneralAdditionalClaim(kv))
}

func loadGeneralAdditionalClaims(kv model.KeyValueStore) ([]generalAdditionalClaim, error) {
	var claims []generalAdditionalClaim
	found, err := kv.GetAs(model.KeyValueScopeSubordinateStatement, model.KeyValueKeyAdditionalClaims, &claims)
	if err != nil {
		return nil, err
	}
	if !found {
		return []generalAdditionalClaim{}, nil
	}
	return claims, nil
}

func saveGeneralAdditionalClaims(kv model.KeyValueStore, claims []generalAdditionalClaim) error {
	return kv.SetAny(model.KeyValueScopeSubordinateStatement, model.KeyValueKeyAdditionalClaims, claims)
}

func nextGeneralAdditionalClaimID(claims []generalAdditionalClaim) int {
	maxID := 0
	for _, c := range claims {
		if c.ID > maxID {
			maxID = c.ID
		}
	}
	return maxID + 1
}

func handleListGeneralAdditionalClaims(kv model.KeyValueStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		claims, err := loadGeneralAdditionalClaims(kv)
		if err != nil {
			return writeServerError(c, err)
		}
		return c.JSON(claims)
	}
}

func handlePutGeneralAdditionalClaims(kv model.KeyValueStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		var req []model.AddAdditionalClaim
		if err := c.Bind().Body(&req); err != nil {
			return writeBadBody(c)
		}
		claims := make([]generalAdditionalClaim, len(req))
		for i, r := range req {
			claims[i] = generalAdditionalClaim{
				ID:    i + 1,
				Claim: r.Claim,
				Value: r.Value,
				Crit:  r.Crit,
			}
		}
		if err := saveGeneralAdditionalClaims(kv, claims); err != nil {
			return writeServerError(c, err)
		}
		return c.JSON(claims)
	}
}

func handlePostGeneralAdditionalClaim(kv model.KeyValueStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		var req model.AddAdditionalClaim
		if err := c.Bind().Body(&req); err != nil {
			return writeBadBody(c)
		}
		claims, err := loadGeneralAdditionalClaims(kv)
		if err != nil {
			return writeServerError(c, err)
		}
		// Check for duplicate claim name
		for _, existing := range claims {
			if existing.Claim == req.Claim {
				return writeConflict(c, "claim already exists")
			}
		}
		newClaim := generalAdditionalClaim{
			ID:    nextGeneralAdditionalClaimID(claims),
			Claim: req.Claim,
			Value: req.Value,
			Crit:  req.Crit,
		}
		claims = append(claims, newClaim)
		if err = saveGeneralAdditionalClaims(kv, claims); err != nil {
			return writeServerError(c, err)
		}
		return c.Status(fiber.StatusCreated).JSON(newClaim)
	}
}

func handleGetGeneralAdditionalClaim(kv model.KeyValueStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		idStr := pathParam(c, "additionalClaimsID")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid additionalClaimsID"))
		}
		claims, err := loadGeneralAdditionalClaims(kv)
		if err != nil {
			return writeServerError(c, err)
		}
		for _, claim := range claims {
			if claim.ID == id {
				return c.JSON(claim)
			}
		}
		return writeNotFound(c, "additional claim not found")
	}
}

func handleUpdateGeneralAdditionalClaim(kv model.KeyValueStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		idStr := pathParam(c, "additionalClaimsID")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid additionalClaimsID"))
		}
		var req model.AddAdditionalClaim
		if err := c.Bind().Body(&req); err != nil {
			return writeBadBody(c)
		}
		if req.Claim == "" {
			return writeBadRequest(c, "claim is required")
		}
		claims, err := loadGeneralAdditionalClaims(kv)
		if err != nil {
			return writeServerError(c, err)
		}
		found := -1
		for i, claim := range claims {
			if claim.ID == id {
				found = i
				break
			}
		}
		if found == -1 {
			return writeNotFound(c, "additional claim not found")
		}
		// Check for duplicate claim name (excluding current)
		if req.Claim != "" && req.Claim != claims[found].Claim {
			for i, existing := range claims {
				if i != found && existing.Claim == req.Claim {
					return writeConflict(c, "claim already exists")
				}
			}
			claims[found].Claim = req.Claim
		}
		claims[found].Value = req.Value
		claims[found].Crit = req.Crit
		if err := saveGeneralAdditionalClaims(kv, claims); err != nil {
			return writeServerError(c, err)
		}
		return c.JSON(claims[found])
	}
}

func handleDeleteGeneralAdditionalClaim(kv model.KeyValueStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		idStr := pathParam(c, "additionalClaimsID")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid additionalClaimsID"))
		}
		claims, err := loadGeneralAdditionalClaims(kv)
		if err != nil {
			return writeServerError(c, err)
		}
		found := -1
		for i, claim := range claims {
			if claim.ID == id {
				found = i
				break
			}
		}
		if found == -1 {
			return writeNotFound(c, "additional claim not found")
		}
		claims = append(claims[:found], claims[found+1:]...)
		if err := saveGeneralAdditionalClaims(kv, claims); err != nil {
			return writeServerError(c, err)
		}
		return c.SendStatus(fiber.StatusNoContent)
	}
}
