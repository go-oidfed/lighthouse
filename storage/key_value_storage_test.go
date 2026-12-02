package storage

import (
	"testing"
)

// TestKeyValueDeleteThenSet verifies the delete→set round-trip: a Delete must
// physically remove the (scope, key) row so a later Set can upsert a fresh
// one. Regression for the soft-delete tombstone bug where Set's upsert kept
// deleted_at set and the key stayed invisible to reads forever.
func TestKeyValueDeleteThenSet(t *testing.T) {
	store := newTrustMarkOwnerTestStorage(t)
	kv := store.KeyValue()

	const scope, key = "test_scope", "test_key"

	// Fresh key: set, read back.
	var v = struct {
		A string `json:"a"`
	}{A: "one"}
	if err := kv.SetAny(scope, key, v); err != nil {
		t.Fatalf("SetAny: %v", err)
	}
	var got struct {
		A string `json:"a"`
	}
	found, err := kv.GetAs(scope, key, &got)
	if err != nil || !found || got.A != "one" {
		t.Fatalf("GetAs after Set = (found %v, %+v, %v), want found, A=one", found, got, err)
	}

	// Delete, then re-set with a different value: must be visible again.
	if err := kv.Delete(scope, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if found, _ := kv.GetAs(scope, key, &got); found {
		t.Fatalf("GetAs after Delete = found, want gone")
	}
	if err := kv.SetAny(scope, key, struct {
		A string `json:"a"`
	}{A: "two"}); err != nil {
		t.Fatalf("SetAny after Delete: %v", err)
	}
	found, err = kv.GetAs(scope, key, &got)
	if err != nil || !found || got.A != "two" {
		t.Fatalf("GetAs after delete→set = (found %v, %+v, %v), want found, A=two", found, got, err)
	}
}
