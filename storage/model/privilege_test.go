package model

import "testing"

func TestParsePrivileges(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    []Privilege
		wantErr bool
	}{
		{"Empty", "", nil, false},
		{"Whitespace", "  ", nil, false},
		{"SingleDefaultMode", "users", []Privilege{{"users", PrivilegeModeRW}}, false},
		{"SingleRO", "auditlog:ro", []Privilege{{"auditlog", PrivilegeModeRO}}, false},
		{"Multiple", "keys:ro,kms,users:rw", []Privilege{{"keys", "ro"}, {"kms", "rw"}, {"users", "rw"}}, false},
		{"SpacesTolerated", " tokens:ro , keys ", []Privilege{{"tokens", "ro"}, {"keys", "rw"}}, false},
		{"EmptyEntrySkipped", "keys,,tokens:rw", []Privilege{{"keys", "rw"}, {"tokens", "rw"}}, false},
		{"BadMode", "keys:rro", nil, true},
		{"EmptyName", ":ro", nil, true},
		{"EmptyGrantName", ",", nil, false}, // all-empty entries skipped -> nil
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParsePrivileges(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParsePrivileges(%q) = %v, want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParsePrivileges(%q) error: %v", tc.in, err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("ParsePrivileges(%q) = %v, want %v", tc.in, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("ParsePrivileges(%q)[%d] = %+v, want %+v", tc.in, i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestSerializePrivileges(t *testing.T) {
	cases := []struct {
		name    string
		in      []Privilege
		want    string
		wantErr bool
	}{
		{"EmptyInputNil", nil, "", false},
		{"EmptyInputSlice", []Privilege{}, "", false},
		{"Canonical", []Privilege{{"keys", "ro"}, {"kms", ""}}, "keys:ro,kms:rw", false},
		{"BadMode", []Privilege{{"keys", "xx"}}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SerializePrivileges(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("SerializePrivileges(%v) = %q, want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("SerializePrivileges(%v) error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("SerializePrivileges(%v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	// Round trip: parse then serialize is stable and canonical.
	parsed, err := ParsePrivileges("keys:ro, kms ,users:rw,auditlog")
	if err != nil {
		t.Fatalf("round-trip parse: %v", err)
	}
	ser, err := SerializePrivileges(parsed)
	if err != nil {
		t.Fatalf("round-trip serialize: %v", err)
	}
	if ser != "keys:ro,kms:rw,users:rw,auditlog:rw" {
		t.Fatalf("round-trip = %q", ser)
	}
}
