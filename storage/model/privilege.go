package model

import (
	"fmt"
	"strings"
)

// PrivilegeMode names the access level of a privilege grant. ro allows read
// methods (GET/HEAD), rw additionally allows mutating methods.
const (
	// PrivilegeModeRO grants read access to a privilege group's routes.
	PrivilegeModeRO = "ro"
	// PrivilegeModeRW grants read and write access to a privilege group's
	// routes. Missing modes are treated as rw.
	PrivilegeModeRW = "rw"
)

// Privilege is a named route-group grant with an access mode. An instance
// whose principal has no explicit privileges (an empty grants list) is a
// legacy full admin.
type Privilege struct {
	// Name is the privilege group (mirrors the v2 feature list).
	Name string `json:"name"`
	// Mode is PrivilegeModeRO or PrivilegeModeRW (default rw).
	Mode string `json:"mode"`
}

// ParsePrivileges parses a serialized privilege list of the form
// "name[:ro|rw],name[:ro|rw]". The empty string yields nil. A missing or
// empty mode defaults to rw; an unknown mode is an error.
func ParsePrivileges(s string) ([]Privilege, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []Privilege
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, mode, hasMode := strings.Cut(part, ":")
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, fmt.Errorf("privilege: empty name in %q", part)
		}
		if !hasMode || strings.TrimSpace(mode) == "" {
			mode = PrivilegeModeRW
		}
		if mode != PrivilegeModeRO && mode != PrivilegeModeRW {
			return nil, fmt.Errorf("privilege: invalid mode %q for %q (want ro|rw)", mode, name)
		}
		out = append(out, Privilege{Name: name, Mode: mode})
	}
	return out, nil
}

// SerializePrivileges renders a privilege list to its canonical serialized
// form "name:mode,name:mode". An invalid mode is an error.
func SerializePrivileges(privs []Privilege) (string, error) {
	parts := make([]string, 0, len(privs))
	for _, p := range privs {
		mode := p.Mode
		if mode == "" {
			mode = PrivilegeModeRW
		}
		if mode != PrivilegeModeRO && mode != PrivilegeModeRW {
			return "", fmt.Errorf("privilege: invalid mode %q for %q", mode, p.Name)
		}
		parts = append(parts, p.Name+":"+mode)
	}
	return strings.Join(parts, ","), nil
}
