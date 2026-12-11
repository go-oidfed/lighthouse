package adminapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"

	"github.com/go-oidfed/lighthouse/storage"
	"github.com/go-oidfed/lighthouse/storage/model"
)

// mockTokenStore implements model.TokenStore in memory for auth/token tests.
type mockTokenStore struct {
	known   map[[32]byte]*model.Token
	byID    map[uint]*model.Token
	nextID  uint
	created []*model.Token
}

func newMockTokenStore() *mockTokenStore {
	return &mockTokenStore{known: map[[32]byte]*model.Token{}, byID: map[uint]*model.Token{}}
}

func (s *mockTokenStore) Create(t *model.Token) error {
	s.nextID++
	t.ID = s.nextID
	t.CreatedAt = time.Now()
	if t.TokenHash != nil {
		var key [32]byte
		copy(key[:], t.TokenHash)
		s.known[key] = t
	}
	s.byID[t.ID] = t
	s.created = append(s.created, t)
	return nil
}

func (s *mockTokenStore) GetByHash(hash []byte) (*model.Token, error) {
	var key [32]byte
	copy(key[:], hash)
	t, ok := s.known[key]
	if !ok {
		return nil, model.NotFoundError("token not found")
	}
	return t, nil
}

func (s *mockTokenStore) Get(id uint) (*model.Token, error) {
	t, ok := s.byID[id]
	if !ok {
		return nil, model.NotFoundError("token not found")
	}
	return t, nil
}

func (s *mockTokenStore) List(kind string) ([]model.Token, error) {
	var out []model.Token
	for _, t := range s.created {
		if kind == "" || t.Kind == kind {
			c := *t
			c.TokenHash = nil
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *mockTokenStore) Revoke(id uint) error {
	t, ok := s.byID[id]
	if !ok {
		return model.NotFoundError("token not found")
	}
	now := time.Now()
	t.RevokedAt = &now
	return nil
}

func (s *mockTokenStore) DeleteExpired() (int64, error) { return 0, nil }

// addToken inserts a pre-built token and returns a hash-stripped copy.
func (s *mockTokenStore) addToken(t *model.Token) *model.Token {
	s.Create(t)
	c := *t
	c.TokenHash = nil
	return &c
}

// v2AuthApp wires the v2 middleware order exactly like registerAPI: the audit
// middleware first (so /login and /logout are audited), then /login+/logout,
// then the token auth middleware, then probe + mutation routes.
func v2AuthApp(t *testing.T, users model.UsersStore, tokens model.TokenStore) (*fiber.App, model.AdminEventStore) {
	t.Helper()
	if tokens == nil {
		tokens = newMockTokenStore()
	}
	store, err := storage.NewStorage(storage.Config{Driver: storage.DriverSQLite, DSN: fmt.Sprintf("file:vt2-%s?mode=memory&cache=shared", t.Name())})
	if err != nil {
		t.Fatalf("create storage: %v", err)
	}
	audit := store.AuditLogStorage()

	app := fiber.New()
	app.Use(recover.New())
	grp := app.Group("/api/admin/v2")
	grp.Use(auditMiddleware(audit))
	registerAuth(grp, users, tokens, 0)
	grp.Use(tokenAuthMiddleware(authDeps{users: users, tokens: tokens, actorHeader: "X-Actor"}))
	grp.Use(auditMessageMiddleware())
	grp.Get("/whoami", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"actor":      GetActor(c),
			"principal":  getPrincipal(c),
			"authMethod": getAuthMethod(c),
		})
	})
	grp.Post("/subordinates", func(c fiber.Ctx) error {
		return c.SendStatus(http.StatusCreated)
	})
	registerUsers(grp, users)
	registerTokens(grp, tokens)
	registerAuditLog(grp, "/auditlog", audit)
	return app, audit
}

func oneUserStore(username, password string) *mockUsersStore {
	return &mockUsersStore{
		CountFunc: func() (int64, error) { return 1, nil },
		AuthenticateFunc: func(u, p string) (*model.User, error) {
			if u == username && p == password {
				return &model.User{Username: u, DisplayName: "Admin"}, nil
			}
			return nil, fmt.Errorf("bad credentials")
		},
		GetFunc: func(name string) (*model.User, error) {
			if name == username {
				return &model.User{Username: name}, nil
			}
			return nil, model.NotFoundError(name)
		},
		CreateFunc: func(u, p, dn string, _ *string) (*model.User, error) {
			return &model.User{Username: u}, nil
		},
	}
}

func noUsersStore() *mockUsersStore {
	return &mockUsersStore{CountFunc: func() (int64, error) { return 0, nil }}
}

// doStatus runs req against app and asserts the status code, returning the body.
func doStatus(t *testing.T, app *fiber.App, req *http.Request, expected int) []byte {
	t.Helper()
	resp, body := doRequest(t, app, req)
	if resp.StatusCode != expected {
		t.Fatalf("%s %s: status %d, want %d. Body: %s", req.Method, req.URL.Path, resp.StatusCode, expected, fmtBody(body))
	}
	return body
}

func bearerReq(t *testing.T, method, path, value string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(method, path, http.NoBody)
	if value != "" {
		req.Header.Set("Authorization", "Bearer "+value)
	}
	return req
}

// mkSessionToken builds a pre-authenticated session token for username.
func mkSessionToken(t *testing.T, store *mockTokenStore, username string) string {
	t.Helper()
	value, hash, err := generateTokenValue()
	if err != nil {
		t.Fatal(err)
	}
	store.addToken(&model.Token{
		Kind:          model.TokenKindSession,
		Name:          username,
		Actor:         username,
		OwnerUsername: username,
		TokenHash:     hash,
	})
	return value
}

// --- Test: token authentication + attribution ---

func TestV2TokenAuthAndAttribution(t *testing.T) {
	t.Parallel()

	session := func(t *testing.T, store *mockTokenStore) string { return mkSessionToken(t, store, "alice") }
	service := func(t *testing.T, store *mockTokenStore, name, actor string, override bool) string {
		t.Helper()
		v, h, err := generateTokenValue()
		if err != nil {
			t.Fatal(err)
		}
		store.addToken(&model.Token{
			Kind:               model.TokenKindService,
			Name:               name,
			Actor:              actor,
			AllowActorOverride: override,
			OwnerUsername:      "alice",
			TokenHash:          h,
		})
		return v
	}

	t.Run("SessionAttribution", func(t *testing.T) {
		t.Parallel()
		store := newMockTokenStore()
		val := session(t, store)
		app, _ := v2AuthApp(t, oneUserStore("alice", "pw"), store)
		body := doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/whoami", val), http.StatusOK)
		var got map[string]any
		_ = json.Unmarshal(body, &got)
		if got["actor"] != "alice" || got["principal"] != "alice" {
			t.Errorf("actor=%v principal=%v, want alice/alice", got["actor"], got["principal"])
		}
		if got["authMethod"] != model.AuthMethodSession {
			t.Errorf("authMethod = %v, want %s", got["authMethod"], model.AuthMethodSession)
		}
	})

	t.Run("ServiceTokenAndOverride", func(t *testing.T) {
		t.Parallel()
		store := newMockTokenStore()
		v, h, err := generateTokenValue()
		if err != nil {
			t.Fatal(err)
		}
		store.addToken(&model.Token{
			Kind: model.TokenKindService, Name: "operator-console", Actor: "console",
			AllowActorOverride: true, OwnerUsername: "alice", TokenHash: h,
		})
		app, _ := v2AuthApp(t, oneUserStore("alice", "pw"), store)

		body := doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/whoami", v), http.StatusOK)
		var got map[string]any
		_ = json.Unmarshal(body, &got)
		if got["actor"] != "console" || got["principal"] != "operator-console" {
			t.Errorf("actor=%v principal=%v", got["actor"], got["principal"])
		}
		if got["authMethod"] != model.AuthMethodService {
			t.Errorf("authMethod = %v, want %s", got["authMethod"], model.AuthMethodService)
		}

		req := bearerReq(t, "GET", "/api/admin/v2/whoami", v)
		req.Header.Set("X-Actor", "carol")
		body = doStatus(t, app, req, http.StatusOK)
		_ = json.Unmarshal(body, &got)
		if got["actor"] != "carol" {
			t.Errorf("overridden actor=%v, want carol", got["actor"])
		}
		if got["principal"] != "operator-console" {
			t.Errorf("principal must stay the token, got %v", got["principal"])
		}
	})

	t.Run("OverrideIgnoredWithoutFlag", func(t *testing.T) {
		t.Parallel()
		store := newMockTokenStore()
		val := service(t, store, "backup", "backup", false)
		app, _ := v2AuthApp(t, oneUserStore("alice", "pw"), store)
		req := bearerReq(t, "GET", "/api/admin/v2/whoami", val)
		req.Header.Set("X-Actor", "mallory")
		body := doStatus(t, app, req, http.StatusOK)
		var got map[string]any
		_ = json.Unmarshal(body, &got)
		if got["actor"] != "backup" {
			t.Errorf("actor=%v, want backup (header ignored)", got["actor"])
		}
	})

	t.Run("UnknownTokenRejected", func(t *testing.T) {
		t.Parallel()
		app, _ := v2AuthApp(t, oneUserStore("alice", "pw"), newMockTokenStore())
		req := bearerReq(t, "GET", "/api/admin/v2/whoami", "definitely-not-a-token")
		_ = doStatus(t, app, req, http.StatusUnauthorized)
	})

	t.Run("BasicStillWorks", func(t *testing.T) {
		t.Parallel()
		app, _ := v2AuthApp(t, oneUserStore("alice", "pw"), newMockTokenStore())
		req := httptest.NewRequest("GET", "/api/admin/v2/whoami", http.NoBody)
		req.Header.Set("Authorization", basicAuthHeader("alice", "pw"))
		body := doStatus(t, app, req, http.StatusOK)
		var got map[string]any
		_ = json.Unmarshal(body, &got)
		if got["actor"] != "alice" || got["authMethod"] != model.AuthMethodBasic {
			t.Errorf("basic: actor=%v method=%v", got["actor"], got["authMethod"])
		}
	})

	t.Run("OpenWithNoUsers", func(t *testing.T) {
		t.Parallel()
		store := newMockTokenStore()
		val := session(t, store)
		app, _ := v2AuthApp(t, noUsersStore(), store)
		_ = doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/whoami", ""), http.StatusOK)
		body := doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/whoami", val), http.StatusOK)
		var got map[string]any
		_ = json.Unmarshal(body, &got)
		if got["principal"] != "alice" {
			t.Errorf("principal=%v, want alice", got["principal"])
		}
	})
}

// --- Test: login / logout ---

func TestV2LoginThenLogout(t *testing.T) {
	t.Parallel()
	users := oneUserStore("alice", "pw")
	store := newMockTokenStore()
	app, audit := v2AuthApp(t, users, store)

	// Audit events by resource type, newest first (both login and logout are
	// POSTs, so they share event type "created" and differ by resource_type).
	byResource := func() map[string]model.AdminEvent {
		evs, _, err := audit.List(model.AuditLogQueryOpts{})
		if err != nil {
			t.Fatalf("list audit: %v", err)
		}
		m := make(map[string]model.AdminEvent, len(evs))
		for _, e := range evs {
			if _, ok := m[e.ResourceType]; !ok {
				m[e.ResourceType] = e // newest first
			}
		}
		return m
	}

	login := func(pw string) (*http.Response, []byte) {
		req := httptest.NewRequest("POST", "/api/admin/v2/login", http.NoBody)
		req.Header.Set("Authorization", basicAuthHeader("alice", pw))
		return doRequest(t, app, req)
	}

	// Correct login returns a session token that authenticates.
	resp, body := login("pw")
	requireStatus(t, resp, body, http.StatusOK)
	var got struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		Actor       string `json:"actor"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("parse login: %v", err)
	}
	if got.TokenType != "Bearer" || got.Actor != "alice" || got.AccessToken == "" {
		t.Errorf("login response = %+v", got)
	}
	wb := doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/whoami", got.AccessToken), http.StatusOK)
	var who map[string]any
	_ = json.Unmarshal(wb, &who)
	if who["authMethod"] != model.AuthMethodSession {
		t.Errorf("after login authMethod = %v, want session", who["authMethod"])
	}

	// Wrong password is rejected.
	resp, body = login("wrong")
	assertStatus(t, resp, body, http.StatusUnauthorized)

	// Logout with the session token; it no longer authenticates.
	logout := httptest.NewRequest("POST", "/api/admin/v2/logout", http.NoBody)
	logout.Header.Set("Authorization", "Bearer "+got.AccessToken)
	resp, body = doRequest(t, app, logout)
	requireStatus(t, resp, body, http.StatusNoContent)
	_ = doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/whoami", got.AccessToken), http.StatusUnauthorized)

	// Login and logout are audited with the actor and a real auth method, not
	// the anonymous fallback. The login resource covers both the successful and
	// the failed attempt (outcome varies), so only actor+method are pinned.
	res := byResource()
	for rt, want := range map[string][2]string{
		"login":  {"alice", model.AuthMethodBasic},
		"logout": {"alice", model.AuthMethodSession},
	} {
		e, ok := res[rt]
		if !ok {
			t.Errorf("no audit entry for %s", rt)
			continue
		}
		if e.Actor != want[0] {
			t.Errorf("%s audit actor = %q, want %q", rt, e.Actor, want[0])
		}
		if e.AuthMethod != want[1] {
			t.Errorf("%s audit auth_method = %q, want %q", rt, e.AuthMethod, want[1])
		}
	}
	// The logout is a single successful event.
	if e, ok := res["logout"]; ok && e.Outcome != model.OutcomeSuccess {
		t.Errorf("logout audit outcome = %q, want success", e.Outcome)
	}
}

func TestLoginFailureLimiter(t *testing.T) {
	t.Parallel()
	l := newLoginFailureLimiter(3, time.Minute)
	for i := 0; i < 3; i++ {
		l.recordFailure("1.2.3.4")
	}
	if _, blocked := l.blocked("1.2.3.4"); !blocked {
		t.Fatal("expected a block after max failures")
	}
	l.clear("1.2.3.4")
	if _, blocked := l.blocked("1.2.3.4"); blocked {
		t.Fatal("expected clear after success")
	}
}

// --- Test: service token CRUD ---

func TestV2ServiceTokenCRUD(t *testing.T) {
	t.Parallel()
	store := newMockTokenStore()
	sessionValue := mkSessionToken(t, store, "alice")
	app, _ := v2AuthApp(t, oneUserStore("alice", "pw"), store)
	auth := func(req *http.Request) *http.Request {
		req.Header.Set("Authorization", "Bearer "+sessionValue)
		return req
	}

	// Create.
	create := httptest.NewRequest("POST", "/api/admin/v2/tokens/", bytes.NewBufferString(
		`{"name":"operator-console","allow_actor_override":true}`,
	))
	create.Header.Set("Content-Type", "application/json")
	body := doStatus(t, app, auth(create), http.StatusCreated)
	var created map[string]any
	_ = json.Unmarshal(body, &created)
	if created["name"] != "operator-console" || created["allow_actor_override"] != true {
		t.Errorf("created = %+v", created)
	}
	raw, _ := created["access_token"].(string)
	if raw == "" {
		t.Fatal("creation did not return a raw token value")
	}

	// List defaults to service tokens only (paginated envelope).
	body = doStatus(t, app, auth(httptest.NewRequest("GET", "/api/admin/v2/tokens/", http.NoBody)), http.StatusOK)
	var env struct {
		Items      []map[string]any `json:"items"`
		Pagination struct {
			Total int `json:"total"`
		} `json:"pagination"`
	}
	_ = json.Unmarshal(body, &env)
	if len(env.Items) != 1 || env.Items[0]["kind"] != model.TokenKindService || env.Pagination.Total != 1 {
		t.Errorf("env = %+v, want the one service token", env)
	}

	// The raw value authenticates.
	doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/whoami", raw), http.StatusOK)

	// Revoke, then the token no longer authenticates.
	id := fmt.Sprintf("%v", created["id"])
	body = doStatus(t, app, auth(httptest.NewRequest("DELETE", "/api/admin/v2/tokens/"+id, http.NoBody)), http.StatusNoContent)
	_ = body
	doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/whoami", raw), http.StatusUnauthorized)
}

// --- Test: token creation privilege cap ---

func TestV2TokenCreatePrivilegeCap(t *testing.T) {
	t.Parallel()

	create := func(t *testing.T, app *fiber.App, session, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/admin/v2/tokens/", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+session)
		resp, respBody := doRequest(t, app, req)
		var got map[string]any
		_ = json.Unmarshal(respBody, &got)
		return resp.StatusCode, got
	}

	t.Run("CappedCreatorInheritsOwnGrants", func(t *testing.T) {
		t.Parallel()
		store := newMockTokenStore()
		session := mkSessionToken(t, store, "alice")
		app, _ := v2AuthApp(t, privilegeUsers("tokens:rw"), store)

		for _, tc := range []struct {
			body     string
			expected string
		}{
			{`{"name":"ci"}`, "tokens:rw"},
			{`{"name":"ci2","privileges":""}`, "tokens:rw"},
			{`{"name":"ro","privileges":"tokens:ro"}`, "tokens:ro"},
		} {
			status, got := create(t, app, session, tc.body)
			if status != http.StatusCreated {
				t.Fatalf("body %s: status %d, want 201", tc.body, status)
			}
			if got["privileges"] != tc.expected {
				t.Errorf("body %s: privileges = %v, want %q", tc.body, got["privileges"], tc.expected)
			}
		}
	})

	t.Run("CappedCreatorCannotExceed", func(t *testing.T) {
		t.Parallel()
		store := newMockTokenStore()
		session := mkSessionToken(t, store, "alice")
		app, _ := v2AuthApp(t, privilegeUsers("tokens:rw"), store)

		for _, body := range []string{
			`{"name":"x","privileges":"users:rw"}`,
			`{"name":"x","privileges":"tokens:rw,stats:ro"}`,
		} {
			status, _ := create(t, app, session, body)
			if status != http.StatusForbidden {
				t.Errorf("body %s: status %d, want 403", body, status)
			}
		}
		left, err := store.List(model.TokenKindService)
		if err != nil {
			t.Fatal(err)
		}
		if len(left) != 0 {
			t.Errorf("expected no service tokens stored, got %d", len(left))
		}
	})

	t.Run("FullAdminLegacyPreserved", func(t *testing.T) {
		t.Parallel()
		store := newMockTokenStore()
		session := mkSessionToken(t, store, "alice")
		app, _ := v2AuthApp(t, privilegeUsers(""), store)

		status, got := create(t, app, session, `{"name":"admin"}`)
		if status != http.StatusCreated {
			t.Fatalf("status %d, want 201", status)
		}
		if got["privileges"] != "" {
			t.Errorf("privileges = %v, want \"\" (full admin)", got["privileges"])
		}
	})
}

// --- Test: token read scoping ---

func TestV2TokenReadScoping(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T, viewerPrivs string) (*fiber.App, string, []*model.Token) {
		t.Helper()
		store := newMockTokenStore()
		session := mkSessionToken(t, store, "viewer")
		app, _ := v2AuthApp(t, privilegeUsers(viewerPrivs), store)

		mk := func(name, owner, privs string) *model.Token {
			_, h, err := generateTokenValue()
			if err != nil {
				t.Fatal(err)
			}
			return store.addToken(&model.Token{
				Kind: model.TokenKindService, Name: name, OwnerUsername: owner,
				TokenHash: h, Privileges: privs,
			})
		}
		t1 := mk("v1", "viewer", "tokens:ro")
		t3 := mk("b2", "bob", "tokens:ro")
		t2 := mk("a1", "alice", "")
		return app, session, []*model.Token{t1, t3, t2}
	}

	listNames := func(t *testing.T, app *fiber.App, session string) []string {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/admin/v2/tokens/", http.NoBody)
		req.Header.Set("Authorization", "Bearer "+session)
		body := doStatus(t, app, req, http.StatusOK)
		var env struct {
			Items []struct {
				Name string `json:"name"`
			} `json:"items"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		out := make([]string, 0, len(env.Items))
		for _, it := range env.Items {
			out = append(out, it.Name)
		}
		return out
	}
	getToken := func(t *testing.T, app *fiber.App, session string, id uint) int {
		t.Helper()
		req := httptest.NewRequest("GET", fmt.Sprintf("/api/admin/v2/tokens/%d", id), http.NoBody)
		req.Header.Set("Authorization", "Bearer "+session)
		resp, _ := doRequest(t, app, req)
		return resp.StatusCode
	}
	want := func(got []string, expected ...string) {
		if fmt.Sprintf("%v", got) != fmt.Sprintf("%v", expected) {
			t.Errorf("items = %v, want %v", got, expected)
		}
	}

	t.Run("OwnershipOnlyWithoutUsersGrant", func(t *testing.T) {
		t.Parallel()
		app, session, toks := setup(t, "tokens:ro")
		want(listNames(t, app, session), "v1")
		if s := getToken(t, app, session, toks[0].ID); s != http.StatusOK {
			t.Errorf("own token GET status %d, want 200", s)
		}
		if s := getToken(t, app, session, toks[1].ID); s != http.StatusNotFound {
			t.Errorf("other-user token GET status %d, want 404", s)
		}
		if s := getToken(t, app, session, toks[2].ID); s != http.StatusNotFound {
			t.Errorf("full-admin token GET status %d, want 404", s)
		}
	})

	t.Run("LevelCappedWithUsersGrant", func(t *testing.T) {
		t.Parallel()
		app, session, toks := setup(t, "users:ro,tokens:ro")
		want(listNames(t, app, session), "v1", "b2")
		if s := getToken(t, app, session, toks[1].ID); s != http.StatusOK {
			t.Errorf("other-user level-capped token GET status %d, want 200", s)
		}
		if s := getToken(t, app, session, toks[2].ID); s != http.StatusNotFound {
			t.Errorf("full-admin token GET status %d, want 404", s)
		}
	})

	t.Run("FullAdminSeesAll", func(t *testing.T) {
		t.Parallel()
		app, session, _ := setup(t, "")
		want(listNames(t, app, session), "v1", "b2", "a1")
	})
}

// --- Test: audit attribution ---

func TestV2TokenAuditAttribution(t *testing.T) {
	t.Parallel()
	store := newMockTokenStore()
	sessionValue := mkSessionToken(t, store, "alice")
	svc, _, err := generateTokenValue()
	if err != nil {
		t.Fatal(err)
	}
	h := hashTokenValue(svc)
	store.addToken(&model.Token{
		Kind: model.TokenKindService, Name: "console", Actor: "console",
		AllowActorOverride: true, OwnerUsername: "alice", TokenHash: h,
	})
	app, _ := v2AuthApp(t, oneUserStore("alice", "pw"), store)

	mutate := func(auth, actor string) {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/admin/v2/subordinates", http.NoBody)
		req.Header.Set("Authorization", "Bearer "+auth)
		if actor != "" {
			req.Header.Set("X-Actor", actor)
		}
		resp, body := doRequest(t, app, req)
		requireStatus(t, resp, body, http.StatusCreated)
	}
	entries := func() []model.AdminEvent {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/admin/v2/auditlog", http.NoBody)
		req.Header.Set("Authorization", "Bearer "+sessionValue)
		body := doStatus(t, app, req, http.StatusOK)
		var got auditListResponse
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("parse audit log: %v", err)
		}
		return got.Events
	}

	mutate(sessionValue, "")
	evs := entries()
	if len(evs) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(evs))
	}
	if evs[0].AuthMethod != model.AuthMethodSession || evs[0].Actor != "alice" || evs[0].Principal != "alice" {
		t.Errorf("session entry = %+v", evs[0])
	}

	mutate(svc, "carol")
	evs = entries()
	if len(evs) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(evs))
	}
	if evs[0].AuthMethod != model.AuthMethodService {
		t.Errorf("service auth_method = %q", evs[0].AuthMethod)
	}
	if evs[0].Actor != "carol" {
		t.Errorf("service actor = %q, want the overridden carol", evs[0].Actor)
	}
	if evs[0].Principal != "console" {
		t.Errorf("service principal = %q, want the token name", evs[0].Principal)
	}
}

// --- Test: token list filters + pagination ---

func TestV2TokenListFilters(t *testing.T) {
	t.Parallel()
	store := newMockTokenStore()
	sessionValue := mkSessionToken(t, store, "alice")
	app, _ := v2AuthApp(t, oneUserStore("alice", "pw"), store)
	auth := func(req *http.Request) *http.Request {
		req.Header.Set("Authorization", "Bearer "+sessionValue)
		return req
	}

	now := time.Now()
	p := func(v time.Time) *time.Time { return &v }
	for _, tk := range []*model.Token{
		{Kind: model.TokenKindService, Name: "ci-deploy", Actor: "tester", Privileges: "auditlog:ro"},
		{Kind: model.TokenKindService, Name: "backup", Actor: "ops", Privileges: "keys:ro", ExpiresAt: p(now.Add(-time.Hour))},
		{Kind: model.TokenKindService, Name: "old-api", Actor: "alice", Privileges: "stats:ro", RevokedAt: p(now.Add(-time.Minute))},
	} {
		store.addToken(tk)
	}

	get := func(qs string) (items []map[string]any, total int) {
		body := doStatus(t, app, auth(httptest.NewRequest("GET", "/api/admin/v2/tokens/"+qs, http.NoBody)), http.StatusOK)
		var env struct {
			Items      []map[string]any `json:"items"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		return env.Items, env.Pagination.Total
	}
	names := func(items []map[string]any) []string {
		out := make([]string, 0, len(items))
		for _, it := range items {
			out = append(out, it["name"].(string))
		}
		return out
	}

	if items, total := get(""); len(items) != 3 || total != 3 {
		t.Errorf("default: got %v (total %d), want 3 service tokens", names(items), total)
	}
	if items, _ := get("?status=expired"); len(items) != 1 || items[0]["name"] != "backup" {
		t.Errorf("status=expired: got %v", names(items))
	}
	if items, _ := get("?status=revoked"); len(items) != 1 || items[0]["name"] != "old-api" {
		t.Errorf("status=revoked: got %v", names(items))
	}
	if items, _ := get("?privilege=auditlog"); len(items) != 1 || items[0]["name"] != "ci-deploy" {
		t.Errorf("privilege=auditlog: got %v", names(items))
	}
	if items, _ := get("?name=dep"); len(items) != 1 || items[0]["name"] != "ci-deploy" {
		t.Errorf("name=dep: got %v", names(items))
	}
	if items, _ := get("?actor=alice"); len(items) != 1 || items[0]["name"] != "old-api" {
		t.Errorf("actor=alice: got %v", names(items))
	}
	if items, total := get("?limit=2&offset=1"); len(items) != 2 || total != 3 {
		t.Errorf("limit/offset: got %v (total %d), want 2 of 3", names(items), total)
	}
}

// --- Test: audit-log read scoping ---

// TestV2AuditLogReadScoping verifies that a level-capped viewer sees only
// audit entries whose privilege group it holds (page contents and
// pagination.total), while a legacy full admin (empty grants) sees every
// entry.
func TestV2AuditLogReadScoping(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T, viewerPrivs string) (*fiber.App, string) {
		t.Helper()
		// The viewer is a service token carrying its own grants, so the
		// viewer's privileges derive from the token, not the users store.
		tokenStore := newMockTokenStore()
		value, h, err := generateTokenValue()
		if err != nil {
			t.Fatal(err)
		}
		tokenStore.addToken(&model.Token{
			Kind: model.TokenKindService, Name: "viewer", OwnerUsername: "viewer",
			TokenHash: h, Privileges: viewerPrivs,
		})
		app, audit := v2AuthApp(t, noUsersStore(), tokenStore)
		for _, e := range []model.AdminEvent{
			{Timestamp: 1, Type: model.EventTypeUpdated, ResourceType: "user", ResourceID: "alice",
				Actor: "root", AuthMethod: model.AuthMethodSession, Outcome: model.OutcomeSuccess,
				HTTPMethod: "PATCH", HTTPPath: "/api/admin/v2/users/alice", PrivilegeGroup: "users"},
			{Timestamp: 2, Type: model.EventTypeCreated, ResourceType: "token", ResourceID: "ci-deploy",
				Actor: "root", AuthMethod: model.AuthMethodService, Outcome: model.OutcomeSuccess,
				HTTPMethod: "POST", HTTPPath: "/api/admin/v2/tokens/", PrivilegeGroup: "tokens"},
			{Timestamp: 3, Type: model.EventTypeJWKSRefreshed, ResourceType: "subordinate", ResourceID: "https://sp.example",
				Actor: "https://sp.example", AuthMethod: model.AuthMethodSystem, Outcome: model.OutcomeSuccess,
				HTTPPath: "/api/admin/v2/subordinates/", PrivilegeGroup: "subordinates"},
			{Timestamp: 4, Type: model.EventTypeUpdated, ResourceType: "user", ResourceID: "alice",
				Actor: "alice", AuthMethod: model.AuthMethodSession, Outcome: model.OutcomeSuccess,
				HTTPPath: "/api/admin/v2/login", PrivilegeGroup: ""},
		} {
			if err := audit.Add(e); err != nil {
				t.Fatalf("seed audit entry: %v", err)
			}
		}
		return app, value
	}

	fetch := func(t *testing.T, app *fiber.App, bearer string) ([]string, int64) {
		t.Helper()
		req := bearerReq(t, "GET", "/api/admin/v2/auditlog", bearer)
		body := doStatus(t, app, req, http.StatusOK)
		var got auditListResponse
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("parse audit log: %v", err)
		}
		paths := make([]string, 0, len(got.Events))
		for _, e := range got.Events {
			paths = append(paths, e.HTTPPath)
		}
		return paths, got.Pagination.Total
	}

	t.Run("LevelCappedUsersRO", func(t *testing.T) {
		t.Parallel()
		app, bearer := setup(t, "users:ro")
		paths, total := fetch(t, app, bearer)
		if total != 1 || len(paths) != 1 || paths[0] != "/api/admin/v2/users/alice" {
			t.Errorf("paths=%v total=%d, want only the users entry (total 1)", paths, total)
		}
	})

	t.Run("FullAdminSeesAll", func(t *testing.T) {
		t.Parallel()
		app, bearer := setup(t, "")
		paths, total := fetch(t, app, bearer)
		if total != 4 || len(paths) != 4 {
			t.Fatalf("paths=%v total=%d, want all 4 entries", paths, total)
		}
		seen := map[string]bool{}
		for _, p := range paths {
			seen[p] = true
		}
		for _, want := range []string{
			"/api/admin/v2/users/alice", "/api/admin/v2/tokens/",
			"/api/admin/v2/subordinates/", "/api/admin/v2/login",
		} {
			if !seen[want] {
				t.Errorf("full admin missing entry %s (got %v)", want, paths)
			}
		}
	})

	t.Run("AuditlogROOnlySeesNothing", func(t *testing.T) {
		t.Parallel()
		app, bearer := setup(t, "auditlog:ro")
		paths, total := fetch(t, app, bearer)
		if total != 0 || len(paths) != 0 {
			t.Errorf("paths=%v total=%d, want empty log (total 0)", paths, total)
		}
	})
}
