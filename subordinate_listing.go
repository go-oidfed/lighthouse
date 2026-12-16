package lighthouse

import (
	arrays "github.com/adam-hanna/arrayOperations"
	oidfed "github.com/go-oidfed/lib"
	"github.com/go-oidfed/lib/jwx"
	"github.com/go-oidfed/lib/oidfedconst"
	"github.com/gofiber/fiber/v3"
	"github.com/pkg/errors"

	"github.com/go-oidfed/lighthouse/middleware"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// AddSubordinateListingEndpoint adds a subordinate listing endpoint
func (fed *LightHouse) AddSubordinateListingEndpoint(
	endpoint EndpointConf, store model.SubordinateStorageBackend,
	trustMarkStore model.TrustMarkedEntitiesStorageBackend,
) error {
	if endpoint.Path == "" {
		// No local route (externally hosted endpoint): still publish a
		// configured URL in the EC.
		if endpoint.URL != "" {
			fed.fedMetadata.FederationListEndpoint = endpoint.ValidateURL(fed.FederationEntity.EntityID())
		}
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
			return errors.Wrap(err, "failed to create auth middleware for subordinate listing endpoint")
		}
	}
	fed.fedMetadata.FederationListEndpoint = endpoint.ValidateURL(fed.FederationEntity.EntityID())
	handler := func(ctx fiber.Ctx) error {
		return handleSubordinateListing(ctx, store, trustMarkStore)
	}

	if endpoint.AuthEnabled {
		fed.registerEndpoint(model.EndpointTypeList, endpoint.Path, fiber.MethodPost, handler, auth.EndpointAuth())
		fed.fedMetadata.FederationListEndpointAuthMethods = []string{oidfedconst.AuthMethodPrivateKeyJWT}
		fed.fedMetadata.EndpointAuthSigningAlgValuesSupported = jwx.SupportedAlgsStrings()
	} else {
		fed.registerEndpoint(model.EndpointTypeList, endpoint.Path, fiber.MethodGet, handler, nil)
	}

	return nil
}

type SubordinateListingRequest struct {
	EntityType    []string `json:"entity_type" form:"entity_type" query:"entity_type"`
	Intermediate  bool     `json:"intermediate" form:"intermediate" query:"intermediate"`
	TrustMarked   bool     `json:"trust_marked" form:"trust_marked" query:"trust_marked"`
	TrustMarkType string   `json:"trust_mark_type" form:"trust_mark_type" query:"trust_mark_type"`
}

func handleSubordinateListing(
	ctx fiber.Ctx, subordinates model.SubordinateStorageBackend,
	trustMarkedEntitiesStorage model.TrustMarkedEntitiesStorageBackend,
) error {
	var req SubordinateListingRequest
	if err := parseRequest(ctx, &req); err != nil {
		ctx.Status(fiber.StatusBadRequest)
		return ctx.JSON(oidfed.ErrorInvalidRequest("could not parse request parameters: " + err.Error()))
	}
	// FormValue reads the query and, for an authenticated POST, the form body.
	if ctx.FormValue("intermediate") != "" {
		ctx.Status(fiber.StatusBadRequest)
		return ctx.JSON(oidfed.ErrorUnsupportedParameter("parameter 'intermediate' is not supported"))
	}
	if trustMarkedEntitiesStorage == nil {
		if req.TrustMarked {
			ctx.Status(fiber.StatusBadRequest)
			return ctx.JSON(oidfed.ErrorUnsupportedParameter("parameter 'trust_marked' is not supported"))
		}
		if req.TrustMarkType != "" {
			ctx.Status(fiber.StatusBadRequest)
			return ctx.JSON(oidfed.ErrorUnsupportedParameter("parameter 'trust_mark_type' is not supported"))
		}
	}
	var infos []model.BasicSubordinateInfo
	var err error
	if req.EntityType != nil {
		infos, err = subordinates.GetByStatusAndAnyEntityType(model.StatusActive, req.EntityType)
	} else {
		infos, err = subordinates.GetByStatus(model.StatusActive)
	}
	if err != nil {
		return ctx.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
	}
	if len(infos) == 0 {
		return ctx.JSON([]string{})
	}

	ids := make([]string, len(infos))
	for i, info := range infos {
		ids[i] = info.EntityID
	}

	if req.TrustMarkType != "" || req.TrustMarked {
		trustMarkedEntities, err := trustMarkedEntitiesStorage.Active(req.TrustMarkType)
		if err != nil {
			ctx.Status(fiber.StatusInternalServerError)
			return ctx.JSON(oidfed.ErrorServerError(err.Error()))
		}
		ids = arrays.Intersect(ids, trustMarkedEntities)
	}

	return ctx.JSON(ids)
}
