package adminapi

// v2 /subordinates/{subordinateID}/enroll-check: run the enroll entity
// checker on a subordinate the way the enroll endpoint does, so the operator
// can preview the enroll decision before approving. The server obtains and
// verifies the subordinate's entity configuration itself (TrustResolver,
// like the enroll endpoint) within a bounded time, checks the entity types
// registered for the subordinate (or, when none are registered, the types
// guessed from its metadata), and returns the checker's decision. The check
// changes nothing.

import (
	"time"

	oidfed "github.com/go-oidfed/lib"
	"github.com/gofiber/fiber/v3"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// EnrollChecker is the subset of the enroll endpoint's entity checker the
// /enroll-check route needs. Lighthouse's EntityChecker satisfies it.
type EnrollChecker interface {
	Check(entityConfiguration *oidfed.EntityStatement, entityTypes []string) (bool, int, *oidfed.Error)
}

// EnrollCheckResult is the v2 EnrollCheckResult schema.
type EnrollCheckResult struct {
	Configured  bool     `json:"configured"`
	Ok          bool     `json:"ok"`
	ReasonCode  string   `json:"reason_code,omitempty"`
	Reason      string   `json:"reason,omitempty"`
	EntityTypes []string `json:"entity_types"`
}

const (
	enrollCheckReasonNoMetadata   = "no_metadata"
	enrollCheckReasonUnverifiable = "unverifiable"
	enrollCheckReasonTimedOut     = "timed_out"
	enrollCheckReasonRefused      = "refused"
	enrollCheckTimeout            = 20 * time.Second
	enrollCheckMaxConcurrent      = 10
)

// enrollCheckLimiter bounds concurrent in-flight enroll checks; when the cap
// is reached the route answers 503 enroll_check_busy.
type enrollCheckLimiter struct {
	slots chan struct{}
}

func newEnrollCheckLimiter(max int) *enrollCheckLimiter {
	return &enrollCheckLimiter{slots: make(chan struct{}, max)}
}

func (l *enrollCheckLimiter) tryAcquire() bool {
	select {
	case l.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *enrollCheckLimiter) release() { <-l.slots }

type enrollCheckHandlers struct {
	storages   model.Backends
	getChecker func() EnrollChecker
	limiter    *enrollCheckLimiter
	// fetchEC, when set, overrides TrustResolver resolution (tests only).
	fetchEC func(info *model.ExtendedSubordinateInfo, registered []string) (*oidfed.EntityStatement, string)
}

// resolveEC fetches the entity configuration, honoring the injectable test
// override when present.
func (h *enrollCheckHandlers) resolveEC(
	info *model.ExtendedSubordinateInfo, registered []string,
) (*oidfed.EntityStatement, string) {
	if h.fetchEC != nil {
		return h.fetchEC(info, registered)
	}
	return h.fetchEntityConfiguration(info, registered)
}

// registeredEntityTypes returns the subordinate's registered entity type
// names (exactly the types the checker is asked to validate).
func registeredEntityTypes(info *model.ExtendedSubordinateInfo) []string {
	types := make([]string, 0, len(info.SubordinateEntityTypes))
	for _, et := range info.SubordinateEntityTypes {
		types = append(types, et.EntityType)
	}
	return types
}

func (h *enrollCheckHandlers) check(c fiber.Ctx) error {
	if !h.limiter.tryAcquire() {
		return c.Status(fiber.StatusServiceUnavailable).JSON(oidfed.Error{
			Error:            "enroll_check_busy",
			ErrorDescription: "too many enroll checks are running; retry later",
		})
	}
	defer h.limiter.release()

	id := pathParam(c, "subordinateID")
	info, err := h.storages.Subordinates.GetByDBID(id)
	if err != nil {
		return writeServerError(c, err)
	}
	if info == nil {
		return writeNotFound(c, "subordinate not found")
	}

	checker := h.getChecker()
	registered := registeredEntityTypes(info)

	// No checker configured: the entity configuration is not fetched.
	if checker == nil {
		return c.JSON(EnrollCheckResult{EntityTypes: registered})
	}

	// Fetch + verify the entity configuration the way the enroll endpoint
	// does, within a bounded time.
	ec, reasonCode := h.resolveEC(info, registered)
	if ec == nil {
		res := EnrollCheckResult{Configured: true, EntityTypes: registered}
		if reasonCode != "" {
			res.Ok = false
			res.ReasonCode = reasonCode
		}
		return c.JSON(res)
	}

	// Determine the entity types to check: the registered ones, else the ones
	// guessed from the entity configuration metadata; with neither → no_metadata.
	types := registered
	if len(types) == 0 && ec.Metadata != nil {
		types = ec.Metadata.GuessEntityTypes()
	}
	if len(types) == 0 {
		return c.JSON(EnrollCheckResult{
			Configured:  true,
			Ok:          false,
			ReasonCode:  enrollCheckReasonNoMetadata,
			EntityTypes: registered,
		})
	}

	ok, _, errResp := checker.Check(ec, types)
	res := EnrollCheckResult{Configured: true, Ok: ok, EntityTypes: types}
	if !ok {
		res.ReasonCode = enrollCheckReasonRefused
		if errResp != nil {
			res.Reason = errResp.ErrorDescription
		}
	}
	return c.JSON(res)
}

// fetchEntityConfiguration resolves the subordinate's entity configuration via
// a TrustResolver (self-anchored, as the enroll endpoint does). It returns the
// leaf entity configuration, or a reason_code when it could not be obtained or
// verified in time.
func (h *enrollCheckHandlers) fetchEntityConfiguration(
	info *model.ExtendedSubordinateInfo, registered []string,
) (*oidfed.EntityStatement, string) {
	type result struct {
		ec  *oidfed.EntityStatement
		got bool
	}
	done := make(chan result, 1)
	go func() {
		resolver := oidfed.TrustResolver{
			TrustAnchors:   oidfed.NewTrustAnchorsFromEntityIDs(info.EntityID),
			StartingEntity: info.EntityID,
			Types:          registered,
		}
		chains := resolver.ResolveToValidChainsWithoutVerifyingMetadata()
		if len(chains) == 0 {
			done <- result{}
			return
		}
		done <- result{ec: chains[0][0], got: true}
	}()

	select {
	case r := <-done:
		if r.got {
			return r.ec, ""
		}
		return nil, enrollCheckReasonUnverifiable
	case <-time.After(enrollCheckTimeout):
		return nil, enrollCheckReasonTimedOut
	}
}

// registerEnrollCheck mounts POST /subordinates/:subordinateID/enroll-check.
func registerEnrollCheck(r fiber.Router, storages model.Backends, getChecker func() EnrollChecker) {
	if getChecker == nil {
		getChecker = func() EnrollChecker { return nil }
	}
	h := &enrollCheckHandlers{
		storages:   storages,
		getChecker: getChecker,
		limiter:    newEnrollCheckLimiter(enrollCheckMaxConcurrent),
	}
	r.Post("/subordinates/:subordinateID/enroll-check", h.check)
}
