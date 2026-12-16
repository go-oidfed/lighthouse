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
			// Level-capped visibility: a full admin (nil grants) sees all; an
			// explicitly-granted viewer sees only users whose privileges are
			// within its own grants.
			viewer := principalPrivileges(c)
			if len(viewer) > 0 {
				filtered := make([]model.User, 0, len(list))
				for _, u := range list {
					ug, _ := model.ParsePrivileges(u.Privileges)
					if visibleTo(ug, viewer) {
						filtered = append(filtered, u)
					}
				}
				list = filtered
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
			creatorGrants := principalPrivileges(c)
			wanted := creatorGrants
			if req.Privileges != nil {
				parsed, err := model.ParsePrivileges(*req.Privileges)
				if err != nil {
					return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
				}
				parsed = filterKnownGroups(parsed)
				if len(parsed) > 0 {
					if g := exceedsCreatorPrivileges(creatorGrants, parsed); g != nil {
						return writeForbiddenGrant(c, g.Name, g.Mode)
					}
					wanted = parsed
				}
			}
			var privCanonical *string
			if len(wanted) > 0 {
				ser, err := model.SerializePrivileges(wanted)
				if err != nil {
					return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
				}
				privCanonical = &ser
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
			username := pathParam(c, "username")
			var req updateReq
			if err := c.Bind().Body(&req); err != nil {
				return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest("invalid body"))
			}
			creatorGrants := principalPrivileges(c)
			var privCanonical *string
			if req.Privileges != nil {
				parsed, err := model.ParsePrivileges(*req.Privileges)
				if err != nil {
					return c.Status(fiber.StatusBadRequest).JSON(oidfed.ErrorInvalidRequest(err.Error()))
				}
				parsed = filterKnownGroups(parsed)
				if len(parsed) == 0 {
					// Explicit blank clears the target to legacy full admin — a grant of
					// every group, which only a full admin may bestow.
					if len(creatorGrants) > 0 {
						return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
							"error":             "forbidden",
							"error_description": "cannot clear privileges to full admin: exceeds caller's privileges",
						})
					}
					ser := ""
					privCanonical = &ser
				} else {
					if g := exceedsCreatorPrivileges(creatorGrants, parsed); g != nil {
						return writeForbiddenGrant(c, g.Name, g.Mode)
					}
					ser, err := model.SerializePrivileges(parsed)
					if err != nil {
						return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
					}
					privCanonical = &ser
				}
			}
			// req.Privileges == nil → privCanonical nil → store leaves privileges unchanged.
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
			username := pathParam(c, "username")
			u, err := users.Get(username)
			if err != nil {
				if _, ok := errors.AsType[model.NotFoundError](err); ok {
					return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("user not found"))
				}
				return c.Status(fiber.StatusInternalServerError).JSON(oidfed.ErrorServerError(err.Error()))
			}
			viewer := principalPrivileges(c)
			if len(viewer) > 0 {
				ug, _ := model.ParsePrivileges(u.Privileges)
				if !visibleTo(ug, viewer) {
					return c.Status(fiber.StatusNotFound).JSON(oidfed.ErrorNotFound("user not found"))
				}
			}
			return c.JSON(u)
		},
	)

	g.Delete(
		"/:username", func(c fiber.Ctx) error {
			username := pathParam(c, "username")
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
