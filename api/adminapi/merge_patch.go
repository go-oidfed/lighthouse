package adminapi

// RFC 7386 (merge-patch) support shared across the v2 PATCH handlers.
//
// Go's encoding cannot distinguish an absent key from an explicit JSON null
// when unmarshalling into plain pointers (*T): both produce a nil pointer.
// Merge-patch semantics require the distinction — absent means "leave
// unchanged", null means "clear". patchJSONValue captures the tri-state
// (present / null / value). Handlers bind with json.Unmarshal(c.Body(), ...)
// directly because fiber's binder ignores json.RawMessage fields.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/go-oidfed/lighthouse/storage/model"
)

// validMergePatchBody returns the raw patch bytes after verifying the body is a
// JSON object — the RFC 7386 merge-patch target. Scalar/array/empty bodies are
// rejected.
func validMergePatchBody(b []byte) ([]byte, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, errors.New("empty merge-patch body")
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return b, nil
}

// patchJSONValue captures a JSON value that may be null: Set reports whether
// the key was present, Null reports an explicit JSON null, and Raw holds the
// non-null value bytes. This distinguishes null (clear) from an absent key
// (leave unchanged), which plain pointers cannot.
type patchJSONValue struct {
	Set  bool
	Null bool
	Raw  json.RawMessage
}

func (p *patchJSONValue) UnmarshalJSON(b []byte) error {
	p.Set = true
	if string(b) == "null" {
		p.Null = true
		p.Raw = nil
		return nil
	}
	p.Raw = append(p.Raw[:0], b...)
	return nil
}

// patchResolveString resolves a nullable string patch field:
// absent → nil (leave unchanged), JSON null → &"" (clear), value → &value.
func patchResolveString(v patchJSONValue) (*string, error) {
	if !v.Set {
		return nil, nil
	}
	if v.Null {
		s := ""
		return &s, nil
	}
	var s string
	if err := json.Unmarshal(v.Raw, &s); err != nil {
		return nil, err
	}
	return &s, nil
}

// patchResolveNullableString resolves a nullable string patch field whose
// null clears the stored value down to a DB NULL: absent → leave unchanged,
// JSON null → nil (clear), value → &value.
func patchResolveNullableString(v patchJSONValue, label string) (*string, bool, error) {
	if !v.Set {
		return nil, false, nil
	}
	if v.Null {
		return nil, true, nil
	}
	var s string
	if err := json.Unmarshal(v.Raw, &s); err != nil {
		return nil, false, fmt.Errorf("%s must be a string or null", label)
	}
	return &s, true, nil
}

// patchResolveStringSlice resolves a nullable array patch field: absent →
// leave unchanged, JSON null → nil (clear), value → the string slice.
func patchResolveStringSlice(v patchJSONValue, label string) ([]string, bool, error) {
	if !v.Set {
		return nil, false, nil
	}
	if v.Null {
		return nil, true, nil
	}
	var ids []string
	if err := json.Unmarshal(v.Raw, &ids); err != nil {
		return nil, false, fmt.Errorf("%s must be an array of strings or null", label)
	}
	return ids, true, nil
}

// patchResolveConfig resolves the config merge-patch field: absent → leave
// unchanged, JSON null → "" (clear), value → merged into the existing JSON
// blob (RFC 7386 semantics; the value may be an inline object or a JSON string
// literal containing the blob).
func patchResolveConfig(existing string, v patchJSONValue) (string, bool, error) {
	if !v.Set {
		return "", false, nil
	}
	if v.Null {
		return "", true, nil
	}
	cfg := string(v.Raw)
	if err := validateConfigJSON(cfg); err != nil {
		return "", false, fmt.Errorf("config must be valid JSON: %w", err)
	}
	if s, isString, sErr := unwrapJSONString(cfg); isString {
		cfg = s
		if sErr != nil {
			return "", false, fmt.Errorf("config must be valid JSON: %w", sErr)
		}
	}
	merged, err := mergeConfigJSON(existing, cfg)
	if err != nil {
		return "", false, fmt.Errorf("config must be valid JSON: %w", err)
	}
	return merged, true, nil
}

// patchResolveJWKS resolves a nullable jwks patch field:
// absent → nil (leave unchanged), JSON null → an empty JWKS signalling "clear"
// (storage removes the association), value → &jwks.
func patchResolveJWKS(v patchJSONValue) (*model.JWKS, error) {
	if !v.Set {
		return nil, nil
	}
	if v.Null {
		return &model.JWKS{}, nil
	}
	var j model.JWKS
	if err := json.Unmarshal(v.Raw, &j); err != nil {
		return nil, err
	}
	return &j, nil
}

// validateConfigJSON checks that s is valid JSON.
func validateConfigJSON(s string) error {
	var raw map[string]any
	return json.Unmarshal([]byte(s), &raw)
}

// unwrapJSONString reports whether s is a JSON string literal; if so it returns
// the decoded inner string (the contained blob). Non-string JSON returns
// isString=false.
func unwrapJSONString(s string) (inner string, isString bool, err error) {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return "", false, err
	}
	str, ok := v.(string)
	if !ok {
		return "", false, nil
	}
	return str, true, nil
}

// mergeConfigJSON merges a JSON patch object into an existing JSON blob
// (RFC 7386 semantics): nested objects merge recursively, leaf values are
// replaced, and a null value removes its key. If either side is not a JSON
// object the patch replaces the whole blob.
func mergeConfigJSON(existing, patch string) (string, error) {
	var o, p any
	if err := json.Unmarshal([]byte(patch), &p); err != nil {
		return "", err
	}
	if existing == "" {
		return patch, nil
	}
	if err := json.Unmarshal([]byte(existing), &o); err != nil {
		return patch, nil
	}
	base, ok := o.(map[string]any)
	if !ok {
		return patch, nil
	}
	pm, ok := p.(map[string]any)
	if !ok {
		return patch, nil
	}
	out, err := json.Marshal(mergeJSONMaps(base, pm))
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// mergeJSONMaps merges patch into base recursively (RFC 7386).
func mergeJSONMaps(base, patch map[string]any) map[string]any {
	for k, v := range patch {
		if v == nil {
			delete(base, k)
			continue
		}
		if pv, ok := v.(map[string]any); ok {
			if bv, ok := base[k].(map[string]any); ok {
				base[k] = mergeJSONMaps(bv, pv)
				continue
			}
		}
		base[k] = v
	}
	return base
}

// mergePatchObject applies an RFC 7386 merge patch (raw JSON bytes) onto the
// current value cur, returning its JSON-marshaled result as a new T. A nil cur
// is treated as an empty object. A non-object/scalar patch returns an error.
// Works for any JSON round-trippable type (constraints, metadata policies,
// metadata).
func mergePatchObject[T any](cur *T, patch []byte) (*T, error) {
	curMap := map[string]any{}
	if cur != nil {
		b, err := json.Marshal(cur)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &curMap); err != nil {
			return nil, err
		}
	}
	var patchMap map[string]any
	if err := json.Unmarshal(patch, &patchMap); err != nil {
		return nil, err
	}
	out, err := json.Marshal(mergeJSONMaps(curMap, patchMap))
	if err != nil {
		return nil, err
	}
	var res T
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	return &res, nil
}
