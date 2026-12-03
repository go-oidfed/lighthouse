package adminapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// registerTokens mounts the v2 service-token management endpoints. In Stage A
// any authenticated principal may manage tokens (privileges arrive in a later
// iteration); the actor recorded is the authenticated credential unless the
// request creator sets one.
func registerTokens(r fiber.Router, tokens model.TokenStore) {
	// stripHash returns a token for the client with its hash removed.
	g := r.Group("/tokens")

	g.Post("/", func(c fiber.Ctx) error {
		var req struct {
			Name               string     `json:"name"`
			Actor              string     `json:"actor"`
			AllowActorOverride bool       `json:"allow_actor_override"`
			ExpiresAt          *time.Time `json:"expires_at"`
			Privileges         *string    `json:"privileges"`
		}
		if err := c.Bind().Body(&req); err != nil {
			return writeBadBody(c)
		}
		if req.Name == "" {
			return writeBadRequest(c, "name is required")
		}
		actor := req.Actor
		if actor == "" {
			actor = getPrincipal(c)
			if actor == "" {
				actor = "service"
			}
		}
		if req.ExpiresAt != nil && !req.ExpiresAt.After(time.Now()) {
			return writeBadRequest(c, "expires_at must be in the future")
		}
		// Validate + canonicalize the token's privilege list.
		var privileges string
		if req.Privileges != nil {
			parsed, err := model.ParsePrivileges(*req.Privileges)
			if err != nil {
				return writeBadRequest(c, err.Error())
			}
			privileges, err = model.SerializePrivileges(parsed)
			if err != nil {
				return writeServerError(c, err)
			}
		}

		value, hash, err := generateTokenValue()
		if err != nil {
			return writeServerError(c, err)
		}
		tok := &model.Token{
			Kind:               model.TokenKindService,
			Name:               req.Name,
			Actor:              actor,
			AllowActorOverride: req.AllowActorOverride,
			OwnerUsername:      getPrincipal(c),
			TokenHash:          hash,
			ExpiresAt:          req.ExpiresAt,
			Privileges:         privileges,
		}
		if err := tokens.Create(tok); err != nil {
			return writeServerError(c, err)
		}
		return c.Status(http.StatusCreated).JSON(
			fiber.Map{
				"access_token":         value,
				"token_type":           "Bearer",
				"id":                   tok.ID,
				"kind":                 tok.Kind,
				"name":                 tok.Name,
				"actor":                tok.Actor,
				"allow_actor_override": tok.AllowActorOverride,
				"privileges":           tok.Privileges,
				"created_at":           tok.CreatedAt,
				"expires_at":           tok.ExpiresAt,
			},
		)
	})

	g.Get("/", func(c fiber.Ctx) error {
		kind := c.Query("kind")
		if kind == "" {
			kind = model.TokenKindService
		}
		if kind != model.TokenKindService && kind != model.TokenKindSession {
			return writeBadRequest(c, "kind must be \"service\" or \"session\"")
		}
		list, err := tokens.List(kind)
		if err != nil {
			return writeServerError(c, err)
		}
		return c.JSON(list)
	})

	g.Get("/:id", func(c fiber.Ctx) error {
		id, err := strconv.ParseUint(c.Params("id"), 10, 64)
		if err != nil {
			return writeBadRequest(c, "invalid token id")
		}
		tok, err := tokens.Get(uint(id))
		if err != nil {
			return writeNotFound(c, "token not found")
		}
		tok.TokenHash = nil
		return c.JSON(tok)
	})

	g.Delete("/:id", func(c fiber.Ctx) error {
		id, err := strconv.ParseUint(c.Params("id"), 10, 64)
		if err != nil {
			return writeBadRequest(c, "invalid token id")
		}
		if err := tokens.Revoke(uint(id)); err != nil {
			return writeNotFound(c, "token not found")
		}
		return c.SendStatus(http.StatusNoContent)
	})
}
