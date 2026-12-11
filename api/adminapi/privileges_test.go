package adminapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// privilegeUsers returns a users store where the single user carries the
// given serialized privileges.
func privilegeUsers(privs string) *mockUsersStore {
	return &mockUsersStore{
		CountFunc: func() (int64, error) { return 1, nil },
		AuthenticateFunc: func(u, p string) (*model.User, error) {
			return &model.User{Username: u, Privileges: privs}, nil
		},
		GetFunc: func(name string) (*model.User, error) {
			return &model.User{Username: name, Privileges: privs}, nil
		},
	}
}

// privilegeApp wires the real v2 order (auth then privilege gate) with a few
// gated echo routes.
func privilegeApp(t *testing.T, users model.UsersStore, tokens model.TokenStore) *fiber.App {
	t.Helper()
	app := fiber.New()
	app.Use(recover.New())
	grp := app.Group("/api/admin/v2")
	registerAuth(grp, users, tokens, 0)
	grp.Use(tokenAuthMiddleware(authDeps{users: users, tokens: tokens, actorHeader: "X-Actor"}))
	grp.Use(privilegeMiddleware("/api/admin/v2"))

	echo := func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) }
	grp.Get("/tokens/", echo)
	grp.Post("/tokens/", echo)
	grp.Get("/keys/", echo)
	grp.Post("/keys/", echo)
	grp.Get("/kms", echo)
	grp.Get("/subordinates", echo)
	grp.Post("/subordinates", echo)
	grp.Get("/subordinates/:id/enroll-check", echo)
	grp.Get("/auditlog", echo)
	grp.Get("/trust-anchors", echo)
	grp.Post("/trust-anchors", echo)
	grp.Get("/authorities", echo)
	grp.Post("/authorities", echo)
	grp.Get("/entity-configuration", echo)
	grp.Get("/entity-configuration/config", echo)
	grp.Post("/entity-configuration", echo)
	grp.Get("/stats/summary", echo)
	grp.Get("/info", echo) // ungated
	return app
}

func TestPrivilegesAllow(t *testing.T) {
	t.Parallel()
	parse := func(s string) []model.Privilege {
		p, err := model.ParsePrivileges(s)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	cases := []struct {
		name   string
		grants string
		group  string
		mode   string
		want   bool
	}{
		{"FullAdminNil", "", "users", model.PrivilegeModeRW, true},
		{"DirectRO", "auditlog:ro", "auditlog", model.PrivilegeModeRO, true},
		{"RORefusesWrite", "auditlog:ro", "auditlog", model.PrivilegeModeRW, false},
		{"RWAllowsRead", "tokens:rw", "tokens", model.PrivilegeModeRO, true},
		{"RWAllowsWrite", "tokens:rw", "tokens", model.PrivilegeModeRW, true},
		{"NoGrant", "keys:ro", "tokens", model.PrivilegeModeRO, false},
		{"DefaultModeRW", "users", "users", model.PrivilegeModeRW, true},
		{"KMIImpliesKeys", "kms:rw", "keys", model.PrivilegeModeRW, true},
		{"KMSDoesNotGrantKeysWrite", "kms:ro", "keys", model.PrivilegeModeRW, false},
		{"KeysDoesNotImplyKMS", "keys:rw", "kms", model.PrivilegeModeRO, false},
		{"EnrollCheckImpliesSubordinates", "enroll_check:ro", "subordinates", model.PrivilegeModeRO, true},
		{"SubordinatesDoesNotGrantEnrollCheck", "subordinates:ro", "enroll_check", model.PrivilegeModeRO, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := privilegesAllow(parse(tc.grants), tc.group, tc.mode); got != tc.want {
				t.Errorf("privilegesAllow(%q, %s, %s) = %v, want %v", tc.grants, tc.group, tc.mode, got, tc.want)
			}
		})
	}
}

func TestEffectivePrivileges(t *testing.T) {
	t.Parallel()
	parse := func(s string) []model.Privilege {
		p, err := model.ParsePrivileges(s)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// kms:rw grants keys (rw, implied) but not the other groups.
	eff := effectivePrivileges(parse("kms:rw"))
	if eff["kms"] != model.PrivilegeModeRW || eff["keys"] != model.PrivilegeModeRW {
		t.Errorf("effective privileges = %v, want kms=rw and keys=rw (implied)", eff)
	}
	if _, ok := eff["users"]; ok {
		t.Errorf("effective privileges must not grant users, got %v", eff)
	}
	// Legacy full admin: every group at rw.
	full := effectivePrivileges(nil)
	for _, g := range privilegeGroups {
		if full[g] != model.PrivilegeModeRW {
			t.Errorf("full admin effective[%s] = %v, want rw", g, full[g])
		}
	}
}

func TestPrivilegeEnforcement(t *testing.T) {
	t.Parallel()

	mkService := func(privs string) (string, *mockTokenStore) {
		store := newMockTokenStore()
		v, h, err := generateTokenValue()
		if err != nil {
			t.Fatal(err)
		}
		store.addToken(&model.Token{Kind: model.TokenKindService, Name: "svc", Actor: "svc", OwnerUsername: "alice", TokenHash: h, Privileges: privs})
		return v, store
	}
	mkSession := func(privs string) (string, *mockTokenStore) {
		store := newMockTokenStore()
		v, h, err := generateTokenValue()
		if err != nil {
			t.Fatal(err)
		}
		store.addToken(&model.Token{Kind: model.TokenKindSession, Name: "alice", Actor: "alice", OwnerUsername: "alice", TokenHash: h})
		return v, store
	}

	t.Run("ServiceTokenRespectsOwnPrivileges", func(t *testing.T) {
		t.Parallel()
		val, store := mkService("auditlog:ro")
		app := privilegeApp(t, privilegeUsers(""), store)
		// auditlog GET (ro) allowed.
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/auditlog", val), http.StatusOK)
		// tokens write requires rw → denied; auditlog write denied.
		doStatus(t, app, bearerReq(t, "POST", "/api/admin/v2/tokens/", val), http.StatusForbidden)
		// tokens read (ro) — not granted at all → denied.
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/tokens/", val), http.StatusForbidden)
	})

	t.Run("LegacyFullAdminAllowedEverywhere", func(t *testing.T) {
		t.Parallel()
		val, store := mkSession("")
		app := privilegeApp(t, privilegeUsers(""), store)
		doStatus(t, app, bearerReq(t, "POST", "/api/admin/v2/tokens/", val), http.StatusOK)
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/subordinates", val), http.StatusOK)
		doStatus(t, app, bearerReq(t, "POST", "/api/admin/v2/subordinates", val), http.StatusOK)
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/info", val), http.StatusOK)
	})

	t.Run("SessionInheritsUserPrivileges", func(t *testing.T) {
		t.Parallel()
		val, store := mkSession("")
		app := privilegeApp(t, privilegeUsers("tokens:rw"), store)
		// User grants tokens:rw → write allowed, subordinates denied.
		doStatus(t, app, bearerReq(t, "POST", "/api/admin/v2/tokens/", val), http.StatusOK)
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/subordinates", val), http.StatusForbidden)
	})

	t.Run("KMIImpliesKeysOnRoute", func(t *testing.T) {
		t.Parallel()
		val, store := mkService("kms:rw")
		app := privilegeApp(t, privilegeUsers(""), store)
		doStatus(t, app, bearerReq(t, "POST", "/api/admin/v2/keys/", val), http.StatusOK)
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/keys/", val), http.StatusOK)
	})

	t.Run("EnrollCheckRequiresOwnPrivilege", func(t *testing.T) {
		t.Parallel()
		val, store := mkService("subordinates:ro")
		app := privilegeApp(t, privilegeUsers(""), store)
		// Subordinate read granted.
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/subordinates", val), http.StatusOK)
		// Enroll-check is its own group → not granted by subordinates.
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/subordinates/42/enroll-check", val), http.StatusForbidden)
	})

	t.Run("AuthoritiesAndEntityConfigRequireOwnPrivilege", func(t *testing.T) {
		t.Parallel()
		// entity_configuration:rw is NOT enough to touch authorities or others.
		valEC, storeEC := mkService("entity_configuration:rw")
		appEC := privilegeApp(t, privilegeUsers(""), storeEC)
		doStatus(t, appEC, bearerReq(t, "GET", "/api/admin/v2/entity-configuration", valEC), http.StatusOK)
		doStatus(t, appEC, bearerReq(t, "POST", "/api/admin/v2/entity-configuration", valEC), http.StatusOK)
		doStatus(t, appEC, bearerReq(t, "GET", "/api/admin/v2/authorities", valEC), http.StatusForbidden)
		doStatus(t, appEC, bearerReq(t, "GET", "/api/admin/v2/trust-anchors", valEC), http.StatusForbidden)

		// subordinates:rw is not enough to touch entity-config or authorities.
		valSub, storeSub := mkService("subordinates:rw")
		appSub := privilegeApp(t, privilegeUsers(""), storeSub)
		doStatus(t, appSub, bearerReq(t, "GET", "/api/admin/v2/authorities", valSub), http.StatusForbidden)
		doStatus(t, appSub, bearerReq(t, "GET", "/api/admin/v2/entity-configuration", valSub), http.StatusForbidden)

		// authority_hints:ro grants authorities reads but not writes/entity-config.
		valAH, storeAH := mkService("authority_hints:ro")
		appAH := privilegeApp(t, privilegeUsers(""), storeAH)
		doStatus(t, appAH, bearerReq(t, "GET", "/api/admin/v2/authorities", valAH), http.StatusOK)
		doStatus(t, appAH, bearerReq(t, "POST", "/api/admin/v2/authorities", valAH), http.StatusForbidden)
		doStatus(t, appAH, bearerReq(t, "GET", "/api/admin/v2/entity-configuration", valAH), http.StatusForbidden)
	})

	t.Run("TrustAnchorsRequireOwnPrivilege", func(t *testing.T) {
		t.Parallel()
		// A limited principal with an unrelated grant is denied trust-anchors.
		valAny, store := mkService("users:rw")
		app := privilegeApp(t, privilegeUsers(""), store)
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/trust-anchors", valAny), http.StatusForbidden)
		doStatus(t, app, bearerReq(t, "POST", "/api/admin/v2/trust-anchors", valAny), http.StatusForbidden)
		// Grants trust_anchors:ro → reads allowed, writes still denied.
		valRO, storeRO := mkService("trust_anchors:ro")
		appRO := privilegeApp(t, privilegeUsers(""), storeRO)
		doStatus(t, appRO, bearerReq(t, "GET", "/api/admin/v2/trust-anchors", valRO), http.StatusOK)
		doStatus(t, appRO, bearerReq(t, "POST", "/api/admin/v2/trust-anchors", valRO), http.StatusForbidden)
		// trust_anchors:rw → reads and writes allowed.
		valRW, storeRW := mkService("trust_anchors:rw")
		appRW := privilegeApp(t, privilegeUsers(""), storeRW)
		doStatus(t, appRW, bearerReq(t, "POST", "/api/admin/v2/trust-anchors", valRW), http.StatusOK)
	})

	t.Run("StatsGatedWithUnrelatedGrant", func(t *testing.T) {
		t.Parallel()
		val, store := mkService("tokens:ro")
		app := privilegeApp(t, privilegeUsers(""), store)
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/stats/summary", val), http.StatusForbidden)
	})
	t.Run("StatsGrantAllowsRead", func(t *testing.T) {
		t.Parallel()
		val, store := mkService("stats:ro")
		app := privilegeApp(t, privilegeUsers(""), store)
		doStatus(t, app, bearerReq(t, "GET", "/api/admin/v2/stats/summary", val), http.StatusOK)
	})

	t.Run("OpenBootstrapUnauthenticatedAllowed", func(t *testing.T) {
		t.Parallel()
		app := privilegeApp(t, noUsersStore(), newMockTokenStore())
		// No users: the API is open; anonymous is a legacy full admin.
		doStatus(t, app, bearerReq(t, "POST", "/api/admin/v2/subordinates", ""), http.StatusOK)
	})

	t.Run("AnonymousOnlyWhenUsersExistRejected", func(t *testing.T) {
		t.Parallel()
		app := privilegeApp(t, privilegeUsers("tokens:rw"), newMockTokenStore())
		resp, body := doRequest(t, app, httptest.NewRequest("POST", "/api/admin/v2/subordinates", http.NoBody))
		assertStatus(t, resp, body, http.StatusUnauthorized)
	})
}
