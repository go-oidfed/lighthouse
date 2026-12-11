package adminapi

import (
	"errors"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// registerUsers wires handlers using a UsersStore abstraction.
func registerUsers(r fiber.Router, users model.UsersStore) {
	g := r.Group("/users")

	g.Get(
		"/", func(c fiber.Ctx) error {
			list, err := users.List()
			if err != nil {
				return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
			}
			return c.JSON(list)
		},
	)

	type createReq struct {
		Username    string  `json:"username"`
		Password    string  `json:"password"`
		DisplayName string  `json:"display_name"`
		Privileges  *string `json:"privileges"`
	}
	g.Post(
		"/", func(c fiber.Ctx) error {
			var req createReq
			if err := c.Bind().Body(&req); err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
			}
			if req.Username == "" || req.Password == "" {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("username and password are required"))
			}
			privCanonical, err := canonicalizePrivileges(req.Privileges)
			if err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
			}
			u, err := users.Create(req.Username, req.Password, req.DisplayName, privCanonical)
			if err != nil {
				if _, ok := errors.AsType[model.AlreadyExistsError](err); ok {
					return c.Status(fiber.StatusConflict).JSON(oidfed.ErrorInvalidRequest("user already exists"))
				}
				return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
			}
			SetAuditDataAfter(c, u)
			return c.Status(fiber.StatusCreated).JSON(u)
		},
	)

	type updateReq struct {
		DisplayName *string `json:"display_name"`
		Password    *string `json:"password"`
		Disabled    *bool   `json:"disabled"`
		Privileges  *string `json:"privileges"`
	}
	g.Put(
		"/:username", func(c fiber.Ctx) error {
			username := c.Params("username")
			var req updateReq
			if err := c.Bind().Body(&req); err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
			}
			// Validate + canonicalize the privilege list before storing it.
			privCanonical, err := canonicalizePrivileges(req.Privileges)
			if err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
			}
			before, _ := users.Get(username)
			u, err := users.Update(username, req.DisplayName, req.Password, req.Disabled, privCanonical)
			if err != nil {
				if _, ok := errors.AsType[model.NotFoundError](err); ok {
					return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("user not found"))
				}
				return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
			}
			SetAuditDataBefore(c, before)
			SetAuditDataAfter(c, u)
			return c.JSON(u)
		},
	)

	g.Get(
		"/:username", func(c fiber.Ctx) error {
			username := c.Params("username")
			u, err := users.Get(username)
			if err != nil {
				if _, ok := errors.AsType[model.NotFoundError](err); ok {
					return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("user not found"))
				}
				return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
			}
			return c.JSON(u)
		},
	)

	g.Delete(
		"/:username", func(c fiber.Ctx) error {
			username := c.Params("username")
			before, _ := users.Get(username)
			if err := users.Delete(username); err != nil {
				if _, ok := errors.AsType[model.NotFoundError](err); ok {
					return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("user not found"))
				}
				return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
			}
			SetAuditDataBefore(c, before)
			return c.SendStatus(fiber.StatusNoContent)
		},
	)
}

// canonicalizePrivileges validates and serializes a privilege list for storage.
// A nil input (privileges omitted) returns nil so the store leaves the field
// unchanged; an empty/blank string is kept as-is (clears to legacy full admin).
// Grants naming a non-route-group (e.g. the "conditional_status" feature) are
// dropped so unknown grants never persist.
func canonicalizePrivileges(privileges *string) (*string, error) {
	if privileges == nil {
		return nil, nil
	}
	parsed, err := model.ParsePrivileges(*privileges)
	if err != nil {
		return nil, err
	}
	ser, err := model.SerializePrivileges(filterKnownGroups(parsed))
	if err != nil {
		return nil, err
	}
	return &ser, nil
}
