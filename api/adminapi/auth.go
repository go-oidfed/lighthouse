package adminapi

import (
	"encoding/base64"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/pkg/errors"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// authMiddleware enforces optional authentication for admin API routes.
// If there are no users in storage, all requests are allowed.
// If there is at least one user, it requires HTTP Basic authentication
// and validates credentials using UsersStore.
func authMiddleware(users model.UsersStore) fiber.Handler {
	return func(c fiber.Ctx) error {
		// If no users are configured, allow access
		count, err := users.Count()
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(
				fiber.Map{
					"error":             "server_error",
					"error_description": err.Error(),
				},
			)
		}
		if count == 0 {
			return c.Next()
		}

		// Require Basic auth
		username, password, ok := parseBasicAuth(c)
		if !ok {
			c.Set("WWW-Authenticate", "Basic realm=admin")
			return c.Status(fiber.StatusUnauthorized).JSON(
				fiber.Map{
					"error":             "invalid_client",
					"error_description": "missing credentials",
				},
			)
		}
		// Validate credentials
		if _, err := users.Authenticate(username, password); err != nil {
			c.Set("WWW-Authenticate", "Basic realm=admin")
			return c.Status(fiber.StatusUnauthorized).JSON(
				fiber.Map{
					"error":             "invalid_client",
					"error_description": "invalid credentials",
				},
			)
		}
		// Store authenticated username for actor extraction
		SetAuthUsername(c, username)
		// All good
		return c.Next()
	}
}

// parseBasicAuth extracts Basic auth credentials from request headers
func parseBasicAuth(c fiber.Ctx) (username, password string, ok bool) {
	auth := string(c.Request().Header.Peek("Authorization"))
	if auth == "" {
		return "", "", false
	}
	const prefix = "Basic "
	if !strings.HasPrefix(auth, prefix) {
		return "", "", false
	}
	b, err := base64.StdEncoding.DecodeString(auth[len(prefix):])
	if err != nil {
		return "", "", false
	}
	creds := string(b)
	before, after, ok0 := strings.Cut(creds, ":")
	if !ok0 {
		return "", "", false
	}
	return before, after, true
}

// parseBearerToken extracts a bearer token from the Authorization header. The
// scheme name is matched case-insensitively.
func parseBearerToken(c fiber.Ctx) ([]byte, bool) {
	auth := c.Request().Header.Peek("Authorization")
	const prefix = "bearer "
	if len(auth) <= len(prefix) || !strings.EqualFold(string(auth[:len(prefix)]), prefix) {
		return nil, false
	}
	return auth[len(prefix):], true
}

// authDeps holds the stores and options the v2 token auth middleware needs.
type authDeps struct {
	users  model.UsersStore
	tokens model.TokenStore
	// actorHeader is the request header a service token with
	// AllowActorOverride may use to replace its actor (default "X-Actor").
	actorHeader string
}

// tokenAuthMiddleware authenticates v2 admin API requests. With no users in
// storage the API is open (a presented valid token is still recognized for
// attribution). With at least one user, requests must authenticate with HTTP
// Basic or a session/service bearer token; otherwise 401 invalid_client.
//
// The middleware sets the request's actor, principal and auth method directly
// (the separate actor middleware is not used under v2).
func tokenAuthMiddleware(deps authDeps) fiber.Handler {
	header := deps.actorHeader
	if header == "" {
		header = "X-Actor"
	}
	return func(c fiber.Ctx) error {
		count, err := deps.users.Count()
		if err != nil {
			return writeServerError(c, err)
		}
		if count == 0 {
			if tok, ok := lookupBearerToken(deps, c); ok {
				attachTokenAuth(c, tok, header)
			}
			return c.Next()
		}

		if presented, isBearer := parseBearerToken(c); isBearer {
			tok, err := validateBearerToken(deps, presented)
			if err != nil {
				return writeInvalidCredentialsV2(c, false)
			}
			attachTokenAuth(c, tok, header)
			if tok.Kind == model.TokenKindSession {
				// Session tokens inherit their user's (live) privileges.
				if user, err := deps.users.Get(tok.OwnerUsername); err == nil && user != nil {
					setPrincipalAuth(c, user.Privileges)
				}
			}
			return c.Next()
		}
		if username, password, ok := parseBasicAuth(c); ok {
			user, err := deps.users.Authenticate(username, password)
			if err != nil {
				return writeInvalidCredentialsV2(c, false)
			}
			c.Locals(localsKeyActor, user.Username)
			c.Locals(localsKeyPrincipal, user.Username)
			setAuthMethod(c, model.AuthMethodBasic)
			setPrincipalAuth(c, user.Privileges)
			return c.Next()
		}
		return writeInvalidCredentialsV2(c, true)
	}
}

// lookupBearerToken returns the configured token matching the request's
// bearer value, without validating its state; used in the open (no-users)
// bootstrap to attribute a presented valid token.
func lookupBearerToken(deps authDeps, c fiber.Ctx) (*model.Token, bool) {
	if deps.tokens == nil {
		return nil, false
	}
	presented, ok := parseBearerToken(c)
	if !ok {
		return nil, false
	}
	tok, err := deps.tokens.GetByHash(hashTokenValue(string(presented)))
	if err != nil || tok == nil {
		return nil, false
	}
	return tok, true
}

// validateBearerToken returns the configured token matching presented, or an
// error when the token is unknown, expired, revoked, or (for session tokens)
// its user is missing or disabled.
func validateBearerToken(deps authDeps, presented []byte) (*model.Token, error) {
	if deps.tokens == nil {
		return nil, errors.New("no token store")
	}
	tok, err := deps.tokens.GetByHash(hashTokenValue(string(presented)))
	if err != nil {
		return nil, err
	}
	if tok.Expired(time.Now()) {
		return nil, errors.New("token expired or revoked")
	}
	if tok.Kind == model.TokenKindSession {
		user, err := deps.users.Get(tok.OwnerUsername)
		if err != nil || user == nil || user.Disabled {
			return nil, errors.New("session user missing or disabled")
		}
	}
	return tok, nil
}

// attachTokenAuth records the request's actor, principal and auth method for
// a token-authenticated request, honouring an X-Actor override for service
// tokens with AllowActorOverride.
func attachTokenAuth(c fiber.Ctx, tok *model.Token, header string) {
	method := model.AuthMethodService
	if tok.Kind == model.TokenKindSession {
		method = model.AuthMethodSession
	}
	actor := tok.Actor
	if tok.Kind == model.TokenKindService && tok.AllowActorOverride {
		if named := getHeaderValue(c, header); named != "" {
			actor = named
		}
	}
	principal := tok.Name
	if tok.Kind == model.TokenKindSession {
		principal = tok.OwnerUsername
	}
	c.Locals(localsKeyActor, actor)
	c.Locals(localsKeyPrincipal, principal)
	setAuthMethod(c, method)
	setPrincipalAuth(c, tok.Privileges)
}

// setPrincipalAuth records the request as authenticated and stores the
// principal's parsed privileges. A malformed stored grants string degrades to
// nil (treated as legacy full admin) rather than failing the request.
func setPrincipalAuth(c fiber.Ctx, serializedPrivileges string) {
	var grants []model.Privilege
	if p, err := model.ParsePrivileges(serializedPrivileges); err == nil {
		grants = p
	}
	c.Locals(localsKeyPrivileges, grants)
	c.Locals(localsKeyAuthenticated, true)
}

// writeInvalidCredentialsV2 answers 401 invalid_client for missing (or wrong)
// credentials, advertising both Basic and Bearer challenges.
func writeInvalidCredentialsV2(c fiber.Ctx, missing bool) error {
	c.Set("WWW-Authenticate", `Basic realm="admin", Bearer realm="admin"`)
	description := "invalid credentials"
	if missing {
		description = "missing credentials"
	}
	return c.Status(fiber.StatusUnauthorized).JSON(
		fiber.Map{
			"error":             "invalid_client",
			"error_description": description,
		},
	)
}
