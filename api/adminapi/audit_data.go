package adminapi

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/gofiber/fiber/v3"
)

// Locals keys under which handlers store audit data snapshots for the audit
// middleware (see SetAuditDataBefore/SetAuditDataAfter).
const (
	localsKeyAuditDataBefore = "audit_data_before"
	localsKeyAuditDataAfter  = "audit_data_after"
)

// SetAuditDataBefore stores the resource state before a mutation on the
// request context; the audit middleware records it as data_before. Handlers
// that loaded (or created) the affected resource call this so every route can
// carry a snapshot, regardless of resource type. A nil value clears the
// snapshot (e.g. a creation has no before state).
func SetAuditDataBefore(c fiber.Ctx, v any) {
	c.Locals(localsKeyAuditDataBefore, marshalAuditData(v))
}

// SetAuditDataAfter stores the resource state after a mutation on the request
// context; the audit middleware records it as data_after. A nil value clears
// the snapshot (e.g. a deletion has no after state).
func SetAuditDataAfter(c fiber.Ctx, v any) {
	c.Locals(localsKeyAuditDataAfter, marshalAuditData(v))
}

// marshalAuditData serializes v for storage in the request context; a nil
// value yields nil (field omitted from the audit entry). A marshal failure is
// reported by omission rather than failing the request. Housekeeping
// timestamps (created_at/updated_at) are stripped so resource snapshots show
// meaningful state, not GORM-managed churn that changes on every write.
func marshalAuditData(v any) []byte {
	if v == nil {
		return nil
	}
	var b []byte
	if raw, ok := v.(json.RawMessage); ok {
		b = raw
	} else {
		var err error
		b, err = json.Marshal(v)
		if err != nil {
			return nil
		}
	}
	return stripAuditTimestamps(b)
}

// isHousekeepingAuditKey reports whether a JSON object key names a
// GORM-managed timestamp: updated_at changes on every write (so a no-op
// mutation would otherwise diff only on it) and created_at adds no signal.
func isHousekeepingAuditKey(key string) bool {
	return key == "created_at" || key == "updated_at"
}

// stripAuditTimestamps rewrites an audit snapshot, dropping object members
// whose key is a housekeeping timestamp (created_at/updated_at) at any depth.
// The value of a dropped member is consumed from the stream but not written.
// Everything else — key order, numbers (carried as json.Number, so large
// int64 values keep full precision), omission of zero values — is preserved;
// string escapes are re-encoded canonically. Malformed input is returned
// unchanged.
func stripAuditTimestamps(b []byte) []byte {
	var out bytes.Buffer
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := copyAuditJSON(&out, dec); err != nil {
		return b
	}
	return out.Bytes()
}

// copyAuditJSON copies the next JSON value from dec into out, skipping object
// members whose key is a housekeeping timestamp.
func copyAuditJSON(out *bytes.Buffer, dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			if err := copyAuditObject(out, dec); err != nil {
				return err
			}
		case '[':
			if err := copyAuditArray(out, dec); err != nil {
				return err
			}
		default:
			return fmt.Errorf("audit snapshot: unexpected delimiter %v", t)
		}
	default:
		// Scalars: string, json.Number, bool, nil.
		b, err := json.Marshal(tok)
		if err != nil {
			return err
		}
		out.Write(b)
	}
	return nil
}

// copyAuditObject copies the object whose opening delimiter dec already
// returned, skipping housekeeping members. The closing delimiter is always
// consumed from the stream (More only peeks) and written.
func copyAuditObject(out *bytes.Buffer, dec *json.Decoder) error {
	out.WriteByte('{')
	first := true
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return err
		}
		key := keyTok.(string)
		if isHousekeepingAuditKey(key) {
			if err := skipAuditValue(dec); err != nil {
				return err
			}
			continue
		}
		if !first {
			out.WriteByte(',')
		}
		first = false
		kb, err := json.Marshal(key)
		if err != nil {
			return err
		}
		out.Write(kb)
		out.WriteByte(':')
		if err := copyAuditJSON(out, dec); err != nil {
			return err
		}
	}
	closeTok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := closeTok.(json.Delim); !ok || d != '}' {
		return fmt.Errorf("audit snapshot: expected } got %v", closeTok)
	}
	out.WriteByte('}')
	return nil
}

// copyAuditArray copies the array whose opening delimiter dec already
// returned. The closing delimiter is always consumed from the stream.
func copyAuditArray(out *bytes.Buffer, dec *json.Decoder) error {
	out.WriteByte('[')
	first := true
	for dec.More() {
		if !first {
			out.WriteByte(',')
		}
		first = false
		if err := copyAuditJSON(out, dec); err != nil {
			return err
		}
	}
	closeTok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := closeTok.(json.Delim); !ok || d != ']' {
		return fmt.Errorf("audit snapshot: expected ] got %v", closeTok)
	}
	out.WriteByte(']')
	return nil
}

// skipAuditValue consumes and discards the next JSON value from dec, keeping
// the decoder aligned with the input stream.
func skipAuditValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); ok {
		switch d {
		case '{':
			for dec.More() {
				if _, err := dec.Token(); err != nil { // key
					return err
				}
				if err := skipAuditValue(dec); err != nil {
					return err
				}
			}
		case '[':
			for dec.More() {
				if err := skipAuditValue(dec); err != nil {
					return err
				}
			}
		}
		// Consume the closing delimiter.
		if _, err := dec.Token(); err != nil {
			return err
		}
	}
	return nil
}
