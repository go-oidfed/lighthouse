package adminapi

import (
	"net/http"
	"strconv"
	"strings"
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
			privileges, err = model.SerializePrivileges(filterKnownGroups(parsed))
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

		now := time.Now()
		name := strings.TrimSpace(c.Query("name"))
		actor := strings.TrimSpace(c.Query("actor"))
		status := strings.TrimSpace(c.Query("status"))
		priv := strings.TrimSpace(c.Query("privilege"))
		nf, af := strings.ToLower(name), strings.ToLower(actor)
		filtered := make([]model.Token, 0, len(list))
		for _, t := range list {
			if name != "" && !strings.Contains(strings.ToLower(t.Name), nf) {
				continue
			}
			if actor != "" && !strings.Contains(strings.ToLower(t.Actor), af) {
				continue
			}
			if status != "" && tokenStatus(t, now) != status {
				continue
			}
			if priv != "" && !grantedGroup(t.Privileges, priv) {
				continue
			}
			filtered = append(filtered, t)
		}
		list = filtered

		// Paginate (limit/offset), defaulting to all if unspecified.
		limit := len(list)
		offset := 0
		if l := c.Query("limit"); l != "" {
			n, err := strconv.Atoi(l)
			if err != nil || n < 1 {
				return writeBadRequest(c, "limit must be a positive integer")
			}
			limit = n
		}
		if o := c.Query("offset"); o != "" {
			n, err := strconv.Atoi(o)
			if err != nil || n < 0 {
				return writeBadRequest(c, "offset must be a non-negative integer")
			}
			offset = n
		}
		if offset > len(list) {
			offset = len(list)
		}
		end := offset + limit
		if end > len(list) {
			end = len(list)
		}
		return c.JSON(fiber.Map{
			"items": list[offset:end],
			"pagination": fiber.Map{
				"total":  len(list),
				"limit":  limit,
				"offset": offset,
			},
		})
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

// tokenStatus derives the display status of a token: revoked (explicitly
// revoked), expired (past its expiry), or active.
func tokenStatus(t model.Token, now time.Time) string {
	if t.RevokedAt != nil {
		return "revoked"
	}
	if t.ExpiresAt != nil && t.ExpiresAt.Before(now) {
		return "expired"
	}
	return "active"
}

// grantedGroup reports whether a serialized privilege list grants the named
// route-group. Empty privileges (legacy full admin) match every group.
func grantedGroup(privileges, group string) bool {
	if privileges == "" {
		return true
	}
	for _, part := range strings.Split(privileges, ",") {
		p := strings.TrimSpace(part)
		name := p
		if i := strings.LastIndex(p, ":"); i >= 0 {
			name = p[:i]
		}
		if name == group {
			return true
		}
	}
	return false
}
