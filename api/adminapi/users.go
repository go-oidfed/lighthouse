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
		Username    string `json:"username"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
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
			u, err := users.Create(req.Username, req.Password, req.DisplayName)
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
			var privCanonical *string
			if req.Privileges != nil {
				parsed, err := model.ParsePrivileges(*req.Privileges)
				if err != nil {
					return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
				}
				ser, err := model.SerializePrivileges(parsed)
				if err != nil {
					return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
				}
				privCanonical = &ser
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
