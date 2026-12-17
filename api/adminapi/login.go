package adminapi

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// Default session token lifetime, and the login failure throttle defaults.
const (
	defaultSessionTTL         = 8 * time.Hour
	defaultLoginMaxFailures   = 5
	defaultLoginFailureWindow = 15 * time.Minute
)

// loginFailureLimiter throttles failed password attempts per client IP, so
// that the /login endpoint (a concentrated password-check surface) is not
// freely brute-forced. Only failures are counted; a successful login clears
// the entry.
type loginFailureLimiter struct {
	max    int
	window time.Duration
	mu     sync.Mutex
	seen   map[string]*loginAttempts
}

type loginAttempts struct {
	count   int
	started time.Time
}

func newLoginFailureLimiter(max int, window time.Duration) *loginFailureLimiter {
	return &loginFailureLimiter{max: max, window: window, seen: make(map[string]*loginAttempts)}
}

// blocked reports whether ip is throttled consequenly: the retry-after
// duration and true when the current failure window is exhausted.
func (l *loginFailureLimiter) blocked(ip string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	a, ok := l.seen[ip]
	if !ok || now.Sub(a.started) >= l.window {
		return 0, false
	}
	if a.count < l.max {
		return 0, false
	}
	until := a.started.Add(l.window)
	return until.Sub(now), true
}

// recordFailure counts one failed attempt for ip.
func (l *loginFailureLimiter) recordFailure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	a, ok := l.seen[ip]
	if !ok || now.Sub(a.started) >= l.window {
		l.seen[ip] = &loginAttempts{count: 1, started: now}
		return
	}
	a.count++
}

// clear forgets the failure history for ip (called on a successful login).
func (l *loginFailureLimiter) clear(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.seen, ip)
}

// registerAuth mounts the password login and logout endpoints. They are
// mounted before the authentication middleware (login must be reachable
// unauthenticated) and after the audit middleware, so logins are audited.
func registerAuth(
	r fiber.Router,
	users model.UsersStore,
	tokens model.TokenStore,
	ttl time.Duration,
) {
	if ttl <= 0 {
		ttl = defaultSessionTTL
	}
	limiter := newLoginFailureLimiter(defaultLoginMaxFailures, defaultLoginFailureWindow)

	r.Post("/login", func(c fiber.Ctx) error {
		username, password, ok := parseBasicAuth(c)
		if !ok {
			return writeInvalidCredentialsV2(c, true)
		}
		// /login is mounted before the auth middleware, so the actor and auth
		// method are not set automatically. Record them explicitly (for both
		// successful and failed attempts) so the audit entry is meaningful.
		c.Locals(localsKeyActor, username)
		setAuthMethod(c, model.AuthMethodBasic)
		ip := c.IP()
		if retryAfter, blocked := limiter.blocked(ip); blocked {
			c.Set("Retry-After", strconv.Itoa(int(retryAfter.Seconds())+1))
			return c.Status(fiber.StatusTooManyRequests).JSON(
				fiber.Map{
					"error":             "rate_limited",
					"error_description": "too many failed login attempts; retry later",
				},
			)
		}

		user, err := users.Authenticate(username, password)
		if err != nil {
			limiter.recordFailure(ip)
			return writeInvalidCredentialsV2(c, false)
		}
		limiter.clear(ip)

		value, hash, err := generateTokenValue()
		if err != nil {
			return writeServerError(c, err)
		}
		expiresAt := time.Now().Add(ttl)
		tok := &model.Token{
			Kind:          model.TokenKindSession,
			Name:          user.Username,
			Actor:         user.Username,
			OwnerUsername: user.Username,
			UserID:        user.ID,
			TokenHash:     hash,
			ExpiresAt:     &expiresAt,
		}
		if err := tokens.Create(tok); err != nil {
			return writeServerError(c, err)
		}
		return c.JSON(
			fiber.Map{
				"access_token": value,
				"token_type":   "Bearer",
				"expires_in":   int(ttl.Seconds()),
				"actor":        user.Username,
			},
		)
	})

	r.Post("/logout", func(c fiber.Ctx) error {
		presented, ok := parseBearerToken(c)
		if !ok {
			return writeInvalidCredentialsV2(c, true)
		}
		// /logout is mounted before the auth middleware: mark it as a session
		// auth event up front (a bearer was presented), then attach the actor
		// to the revoked session when it resolves.
		setAuthMethod(c, model.AuthMethodSession)
		tok, err := tokens.GetByHash(hashTokenValue(string(presented)))
		if err != nil {
			return writeInvalidCredentialsV2(c, false)
		}
		c.Locals(localsKeyActor, tok.Actor)
		if err := tokens.Revoke(tok.ID); err != nil {
			return writeServerError(c, err)
		}
		return c.SendStatus(http.StatusNoContent)
	})
}
