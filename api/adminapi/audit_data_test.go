package adminapi

import (
	"encoding/json"
	"testing"

	"github.com/go-oidfed/lighthouse/storage/model"
)

func TestStripAuditTimestamps(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "top-level timestamps dropped, order kept",
			in:   `{"id":1,"created_at":123,"updated_at":456,"description":"x"}`,
			want: `{"id":1,"description":"x"}`,
		},
		{
			name: "nested objects and arrays",
			in:   `{"entity_id":"e","meta":{"updated_at":1,"a":2},"claims":[{"k":1,"created_at":3},{"updated_at":4}]}`,
			want: `{"entity_id":"e","meta":{"a":2},"claims":[{"k":1},{}]}`,
		},
		{
			name: "large integers preserved exactly",
			in:   `{"id":900719925474099312345,"updated_at":123}`,
			want: `{"id":900719925474099312345}`,
		},
		{
			name: "key names in values untouched",
			in:   `{"a":"created_at","updated_at":5}`,
			want: `{"a":"created_at"}`,
		},
		{
			name: "empty containers, null, bool and escaped strings",
			in:   `{"u":{},"arr":[],"v":null,"b":true,"s":"a\u0022created_at"}`,
			want: `{"u":{},"arr":[],"v":null,"b":true,"s":"a\"created_at"}`,
		},
		{
			name: "stripped member value is a nested object",
			in:   `{"k":2,"updated_at":{"created_at":1,"keep":3}}`,
			want: `{"k":2}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(stripAuditTimestamps([]byte(tc.in)))
			if got != tc.want {
				t.Errorf("strip(%s) = %s, want %s", tc.in, got, tc.want)
			}
		})
	}
}

func TestStripAuditTimestampsMalformed(t *testing.T) {
	in := []byte(`{"broken":`)
	if got := stripAuditTimestamps(in); string(got) != string(in) {
		t.Errorf("malformed input should pass through unchanged, got %q", got)
	}
}

// TestMarshalAuditDataStripsTimestamps proves that a handler snapshotting a
// real GORM-backed model produces data_before/data_after without
// created_at/updated_at (which GORM bumps on every write), while business
// fields survive.
func TestMarshalAuditDataStripsTimestamps(t *testing.T) {
	u := model.AuthorityHint{
		ID: 7, EntityID: "https://example.org", Description: "a hint",
		CreatedAt: 1700000000, UpdatedAt: 1700000001,
	}
	b := marshalAuditData(&u)
	if b == nil {
		t.Fatal("marshalAuditData returned nil")
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal snapshot: %v (%s)", err, b)
	}
	for _, banned := range []string{"created_at", "updated_at"} {
		if _, ok := out[banned]; ok {
			t.Errorf("snapshot still contains %q: %s", banned, b)
		}
	}
	if out["entity_id"] != "https://example.org" || out["description"] != "a hint" || out["id"] != float64(7) {
		t.Errorf("business fields lost or mangled: %s", b)
	}
}
