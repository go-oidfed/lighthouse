package adminapi

import (
	"net/url"

	"github.com/gofiber/fiber/v3"
)

// pathParam returns the path parameter name with its percent-encoding
// removed. Fiber only decodes escapes of unreserved characters in the path,
// so c.Params returns e.g. "https:%2F%2Fexample.org" for an entity ID or trust
// mark type a client percent-encoded to fit it into one path segment.
// A malformed escape cannot name an existing resource; the raw value is
// returned so that the lookup fails as before.
func pathParam(c fiber.Ctx, name string) string {
	raw := c.Params(name)
	v, err := url.PathUnescape(raw)
	if err != nil {
		return raw
	}
	return v
}
