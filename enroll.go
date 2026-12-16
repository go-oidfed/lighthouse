package lighthouse

import (
	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lib/jwx"
	"github.com/go-oidfed/lib/oidfedconst"
	"github.com/gofiber/fiber/v3"
	"github.com/pkg/errors"

	"github.com/go-oidfed/lighthouse/middleware"
	"github.com/go-oidfed/lighthouse/storage/model"
)

type enrollRequest struct {
	Subject     string   `json:"sub" form:"sub" query:"sub"`
	EntityTypes []string `json:"entity_type" form:"entity_type" query:"entity_type"`
}

// runSubordinateTransaction runs fn against the transaction-scoped subordinate
// storage when the LightHouse has transaction support, otherwise against the
// passed storage backend.
func runSubordinateTransaction(
	storages *model.Backends, fallback model.SubordinateStorageBackend,
	fn func(model.SubordinateStorageBackend) error,
) error {
	if storages == nil || storages.Transaction == nil {
		return fn(fallback)
	}
	return storages.Transaction(func(tx *model.Backends) error {
		s := fallback
		if tx != nil && tx.Subordinates != nil {
			s = tx.Subordinates
		}
		return fn(s)
	})
}

// AddEnrollEndpoint adds an endpoint to enroll to this IA/TA
func (fed *LightHouse) AddEnrollEndpoint(
	endpoint EndpointConf,
	store model.SubordinateStorageBackend,
	checker EntityChecker,
) error {
	if fed.fedMetadata.Extra == nil {
		fed.fedMetadata.Extra = make(map[string]any)
	}
	if endpoint.Path == "" {
		// No local route (externally hosted endpoint): still publish a
		// configured URL in the EC.
		if endpoint.URL != "" {
			fed.fedMetadata.Extra["federation_enroll_endpoint"] = endpoint.ValidateURL(fed.FederationEntity.EntityID())
		}
		fed.setEnrollChecker(checker)
		return nil
	}
	// Build the auth middleware before advertising so an auth misconfiguration
	// (e.g. auth_enabled with no auth_trust_anchors) fails loudly at load time
	// instead of publishing an EC entry for an endpoint that is never
	// registered.
	var auth *middleware.PrivateKeyJWTAuth
	if endpoint.AuthEnabled {
		var err error
		auth, err = middleware.NewPrivateKeyJWTAuth(
			fed.FederationEntity.EntityID(),
			fed.FederationEntity,
			endpoint.AuthTrustAnchors,
			fed.TAResolver(),
			fed.storages.JTI,
		)
		if err != nil {
			return errors.Wrap(err, "failed to create auth middleware for enroll endpoint")
		}
	}
	fed.fedMetadata.Extra["federation_enroll_endpoint"] = endpoint.ValidateURL(fed.FederationEntity.EntityID())
	handler := func(ctx fiber.Ctx) error {
		var req enrollRequest
		if err := parseRequest(ctx, &req); err != nil {
			ctx.Status(fiber.StatusBadRequest)
			return ctx.JSON(oidfed.ErrorInvalidRequest("could not parse request parameters: " + err.Error()))
		}
		if req.Subject == "" {
			ctx.Status(fiber.StatusBadRequest)
			return ctx.JSON(oidfed.ErrorInvalidRequest("required parameter 'sub' not given"))
		}
		writeActiveStatement := func(info *model.ExtendedSubordinateInfo) error {
			// This is not necessarily needed, but we return a fetch response
			payload := fed.CreateSubordinateStatement(info)
			jwt, err := fed.SignEntityStatement(payload)
			if err != nil {
				ctx.Status(fiber.StatusInternalServerError)
				return ctx.JSON(oidfed.ErrorServerError(err.Error()))
			}
			ctx.Set(fiber.HeaderContentType, oidfedconst.ContentTypeEntityStatement)
			ctx.Status(fiber.StatusCreated)
			return ctx.Send(jwt)
		}
		writePending := func() error {
			ctx.Status(fiber.StatusAccepted)
			return ctx.JSON(
				oidfed.ErrorInvalidRequest(
					"the enrollment needs to be approved by an administrator",
				),
			)
		}
		writeBlocked := func() error {
			ctx.Status(fiber.StatusForbidden)
			return ctx.JSON(oidfed.ErrorInvalidRequest("the entity cannot enroll"))
		}
		storedInfo, err := store.Get(req.Subject)
		if err != nil {
			ctx.Status(fiber.StatusInternalServerError)
			return ctx.JSON(oidfed.ErrorServerError(err.Error()))
		}
		if storedInfo != nil { // Already a subordinate
			switch storedInfo.Status {
			case model.StatusActive:
				return writeActiveStatement(storedInfo)
			case model.StatusPending:
				return writePending()
			case model.StatusBlocked:
				return writeBlocked()
			default:
			}
		}
		// We use a TrustResolver to obtain the entity configuration
		// instead of simply fetching the entity configuration,
		// because this will also verify the signature.
		resolver := oidfed.TrustResolver{
			TrustAnchors:   oidfed.NewTrustAnchorsFromEntityIDs(req.Subject),
			StartingEntity: req.Subject,
			Types:          req.EntityTypes,
		}
		chains := resolver.ResolveToValidChainsWithoutVerifyingMetadata()
		if len(chains) == 0 {
			ctx.Status(fiber.StatusBadRequest)
			return ctx.JSON(oidfed.ErrorInvalidRequest("could not obtain or verify entity configuration"))
		}
		entityConfig := chains[0][0]
		if len(req.EntityTypes) == 0 {
			req.EntityTypes = entityConfig.Metadata.GuessEntityTypes()
		}
		if checker != nil {
			ok, errStatus, errResponse := checker.Check(entityConfig, req.EntityTypes)
			if !ok {
				ctx.Status(errStatus)
				return ctx.JSON(errResponse)
			}
		}

		subEntityTypes := make([]model.SubordinateEntityType, len(req.EntityTypes))
		for i, t := range req.EntityTypes {
			subEntityTypes[i] = model.SubordinateEntityType{EntityType: t}
		}
		var finalInfo *model.ExtendedSubordinateInfo
		var concurrentStatus *model.Status
		err = runSubordinateTransaction(&fed.storages, store, func(s model.SubordinateStorageBackend) error {
			current, err := s.Get(entityConfig.Subject)
			if err != nil {
				return err
			}
			if current != nil {
				switch current.Status {
				case model.StatusActive, model.StatusPending, model.StatusBlocked:
					status := current.Status
					concurrentStatus = &status
					finalInfo = current
					return nil
				case model.StatusInactive:
				default:
				}
			}
			if err := s.Enroll(
				entityConfig.Subject, model.StatusActive,
				model.NewJWKS(entityConfig.JWKS), subEntityTypes,
			); err != nil {
				return err
			}
			finalInfo, err = s.Get(entityConfig.Subject)
			if err != nil {
				return err
			}
			if finalInfo == nil {
				return model.NotFoundError("subordinate not found after enrollment")
			}
			return nil
		})
		if err != nil {
			ctx.Status(fiber.StatusInternalServerError)
			return ctx.JSON(oidfed.ErrorServerError(err.Error()))
		}
		if concurrentStatus != nil {
			switch *concurrentStatus {
			case model.StatusActive:
				return writeActiveStatement(finalInfo)
			case model.StatusPending:
				return writePending()
			case model.StatusBlocked:
				return writeBlocked()
			}
		}
		fed.recordEnrollmentEvent(store, entityConfig.Subject, model.EventTypeCreated, req.EntityTypes, "enrolled")
		fed.notifySubordinateJWKSRefresher(entityConfig.Subject)
		return writeActiveStatement(finalInfo)
	}

	if endpoint.AuthEnabled {
		fed.registerEndpoint(model.EndpointTypeEnroll, endpoint.Path, fiber.MethodPost, handler, auth.EndpointAuth())
		fed.fedMetadata.Extra["federation_enroll_endpoint_auth_methods"] = []string{oidfedconst.AuthMethodPrivateKeyJWT}
		fed.fedMetadata.EndpointAuthSigningAlgValuesSupported = jwx.SupportedAlgsStrings()
	} else {
		fed.registerEndpoint(model.EndpointTypeEnroll, endpoint.Path, fiber.MethodGet, handler, nil)
	}
	fed.setEnrollChecker(checker)

	return nil
}
