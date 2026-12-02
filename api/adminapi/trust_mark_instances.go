package adminapi

// GET /trust-marks/instances: list the trust marks LightHouse has issued,
// newest first, with each instance's state derived at query time
// (revoked → expired → active). State and pagination match the v2 spec's
// listTrustMarkInstances operation.

import (
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	smodel "github.com/go-oidfed/lighthouse/storage/model"
)

const (
	trustMarkInstancesDefaultLimit = 50
	trustMarkInstancesMaxLimit     = 512
)

// trustMarkInstanceResponse is the v2 TrustMarkInstance schema; state is
// derived, it is not a stored column.
type trustMarkInstanceResponse struct {
	JTI           string `json:"jti"`
	TrustMarkType string `json:"trust_mark_type"`
	Subject       string `json:"subject"`
	IssuedAt      int    `json:"issued_at"`
	ExpiresAt     int    `json:"expires_at"`
	State         string `json:"state"`
}

// trustMarkInstanceState derives the instance's state per the spec: revoked if
// revoked, else expired once expires_at (when non-zero) has passed, else active.
func trustMarkInstanceState(inst *smodel.IssuedTrustMarkInstance, now int) string {
	if inst.Revoked {
		return string(smodel.TrustMarkStatusRevoked)
	}
	if inst.ExpiresAt > 0 && inst.ExpiresAt <= now {
		return string(smodel.TrustMarkStatusExpired)
	}
	return string(smodel.TrustMarkStatusActive)
}

type trustMarkInstanceHandlers struct {
	store smodel.IssuedTrustMarkInstanceStore
}

func (h *trustMarkInstanceHandlers) list(c fiber.Ctx) error {
	var q smodel.TrustMarkInstanceQuery
	q.TrustMarkType = strings.TrimSpace(c.Query("trust_mark_type"))
	q.Subject = strings.TrimSpace(c.Query("sub"))

	switch st := c.Query("state"); st {
	case "", string(smodel.TrustMarkStatusActive), string(smodel.TrustMarkStatusRevoked), string(smodel.TrustMarkStatusExpired):
		q.State = smodel.TrustMarkInstanceStatus(st)
	default:
		return badRequest(c, "invalid state")
	}

	q.Limit = trustMarkInstancesDefaultLimit
	if s := c.Query("limit"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v < 1 {
			return badRequest(c, "invalid limit")
		}
		q.Limit = v
	}
	if q.Limit > trustMarkInstancesMaxLimit {
		q.Limit = trustMarkInstancesMaxLimit
	}
	if s := c.Query("offset"); s != "" {
		v, err := strconv.Atoi(s)
		if err != nil || v < 0 {
			return badRequest(c, "invalid offset")
		}
		q.Offset = v
	}

	instances, total, err := h.store.List(q)
	if err != nil {
		return serverError(c, err.Error())
	}
	now := int(time.Now().Unix())
	out := make([]trustMarkInstanceResponse, 0, len(instances))
	for i := range instances {
		inst := &instances[i]
		out = append(
			out, trustMarkInstanceResponse{
				JTI:           inst.JTI,
				TrustMarkType: inst.TrustMarkType,
				Subject:       inst.Subject,
				IssuedAt:      inst.CreatedAt,
				ExpiresAt:     inst.ExpiresAt,
				State:         trustMarkInstanceState(inst, now),
			},
		)
	}
	return c.JSON(
		fiber.Map{
			"instances": out,
			"pagination": fiber.Map{
				"total":  total,
				"limit":  q.Limit,
				"offset": q.Offset,
			},
		},
	)
}

// registerTrustMarkInstances mounts GET /trust-marks/instances.
func registerTrustMarkInstances(r fiber.Router, store smodel.IssuedTrustMarkInstanceStore) {
	r.Group("/trust-marks").Get("/instances", (&trustMarkInstanceHandlers{store: store}).list)
}
