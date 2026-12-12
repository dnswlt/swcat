package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/google/go-cmp/cmp"
)

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db := NewSqlite(":memory:")
	t.Cleanup(func() { db.Close() })
	if err := RecreateTables(context.Background(), db, false); err != nil {
		t.Fatalf("RecreateTables: %v", err)
	}
	return db
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func TestUpdateAndLoadObservations_Roundtrip(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)

	now := time.Now().UTC().Round(time.Nanosecond)
	obs := map[string]catalog.Observation{
		"swcat/foo": {
			Value:     mustJSON(t, "hello"),
			Producer:  "FooPlugin",
			UpdatedAt: now,
			Version:   "v1.0",
			Meta: map[string]string{
				"a": "1",
				"b": "2",
			},
		},
		"swcat/bar": {
			Value:     mustJSON(t, map[string]int{"n": 42}),
			Producer:  "BarPlugin",
			UpdatedAt: now.Add(-time.Minute),
			// No version, no meta
		},
	}
	const ref = "component:comp"

	if err := UpdateObservations(ctx, db, ref, obs, nil); err != nil {
		t.Fatalf("UpdateObservations: %v", err)
	}

	got, err := LoadObservations(ctx, db, ref)
	if err != nil {
		t.Fatalf("LoadObservations: %v", err)
	}
	if len(got) != len(obs) {
		t.Fatalf("got %d observations, want %d", len(got), len(obs))
	}
	for key, want := range obs {
		g, ok := got[key]
		if !ok {
			t.Errorf("missing key %q", key)
			continue
		}
		if g.Producer != want.Producer {
			t.Errorf("%s: producer %q, want %q", key, g.Producer, want.Producer)
		}
		if !g.UpdatedAt.Equal(want.UpdatedAt) {
			t.Errorf("%s: updatedAt %v, want %v", key, g.UpdatedAt, want.UpdatedAt)
		}
		if string(g.Value) != string(want.Value) {
			t.Errorf("%s: value %q, want %q", key, g.Value, want.Value)
		}
		if g.Version != want.Version {
			t.Errorf("%s: version %q, want %q", key, g.Version, want.Version)
		}
		if diff := cmp.Diff(want.Meta, g.Meta); diff != "" {
			t.Errorf("%s: Meta mismatch (-want +got):\n%s", key, diff)
		}
	}
}

// keysOf returns the sorted observation keys stored for ref.
func keysOf(t *testing.T, db *sql.DB, ref string) []string {
	t.Helper()
	got, err := LoadObservations(context.Background(), db, ref)
	if err != nil {
		t.Fatalf("LoadObservations: %v", err)
	}
	var keys []string
	for k := range got {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// TestUpdateObservations_TouchesOnlyGivenKeys guards against an update wiping
// observations the caller did not mention, e.g. a plugin run on a non-default
// ref, whose entities have no observations loaded.
func TestUpdateObservations_TouchesOnlyGivenKeys(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	now := time.Now().UTC()
	const ref = "component:comp"

	if err := UpdateObservations(ctx, db, ref, map[string]catalog.Observation{
		"a": {Value: mustJSON(t, 1), Producer: "p", UpdatedAt: now},
		"b": {Value: mustJSON(t, 2), Producer: "p", UpdatedAt: now},
		"c": {Value: mustJSON(t, 3), Producer: "p", UpdatedAt: now},
	}, nil); err != nil {
		t.Fatalf("UpdateObservations: %v", err)
	}

	// Replace "a", add "d", remove "b" and a key that does not exist; leave "c".
	if err := UpdateObservations(ctx, db, ref, map[string]catalog.Observation{
		"a": {Value: mustJSON(t, 10), Producer: "p2", UpdatedAt: now, Version: "v2"},
		"d": {Value: mustJSON(t, 4), Producer: "p", UpdatedAt: now},
	}, []string{"b", "missing"}); err != nil {
		t.Fatalf("UpdateObservations: %v", err)
	}

	if diff := cmp.Diff([]string{"a", "c", "d"}, keysOf(t, db, ref)); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
	got, _ := LoadObservations(ctx, db, ref)
	if g := got["a"]; g.Producer != "p2" || string(g.Value) != "10" || g.Version != "v2" {
		t.Errorf("key 'a' not replaced; got %+v", g)
	}
	if g := got["c"]; string(g.Value) != "3" {
		t.Errorf("key 'c' changed; got %+v", g)
	}
}

func TestUpdateObservations_SetWinsOverRemoved(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	now := time.Now().UTC()
	const ref = "component:comp"

	if err := UpdateObservations(ctx, db, ref, map[string]catalog.Observation{
		"a": {Value: mustJSON(t, 1), Producer: "p", UpdatedAt: now},
	}, []string{"a"}); err != nil {
		t.Fatalf("UpdateObservations: %v", err)
	}
	if diff := cmp.Diff([]string{"a"}, keysOf(t, db, ref)); diff != "" {
		t.Errorf("keys (-want +got):\n%s", diff)
	}
}

func TestUpdateObservations_Isolation(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	now := time.Now().UTC()

	for _, ref := range []string{"component:one", "component:two"} {
		if err := UpdateObservations(ctx, db, ref, map[string]catalog.Observation{
			"k": {Value: mustJSON(t, "v"), Producer: "p", UpdatedAt: now},
		}, nil); err != nil {
			t.Fatalf("UpdateObservations %s: %v", ref, err)
		}
	}

	// Removing one's key must leave two's alone.
	if err := UpdateObservations(ctx, db, "component:one", nil, []string{"k"}); err != nil {
		t.Fatalf("UpdateObservations: %v", err)
	}
	if got := keysOf(t, db, "component:one"); len(got) != 0 {
		t.Errorf("one: expected no keys, got %v", got)
	}
	if diff := cmp.Diff([]string{"k"}, keysOf(t, db, "component:two")); diff != "" {
		t.Errorf("two: keys (-want +got):\n%s", diff)
	}
}

func TestDeleteObservationsByKey(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	obs := func(keys ...string) map[string]catalog.Observation {
		m := map[string]catalog.Observation{}
		for _, k := range keys {
			m[k] = catalog.Observation{Value: mustJSON(t, "v"), Producer: "p", UpdatedAt: now}
		}
		return m
	}
	// "a%" checks that the prefix is not a LIKE pattern.
	seed := func(t *testing.T) *sql.DB {
		db := newTestDB(t)
		for ref, set := range map[string]map[string]catalog.Observation{
			"component:one": obs("deps/x", "deps/y", "deps-other", "a%b"),
			"component:two": obs("deps/x", "keep", "abc"),
		} {
			if err := UpdateObservations(ctx, db, ref, set, nil); err != nil {
				t.Fatalf("UpdateObservations: %v", err)
			}
		}
		return db
	}

	tests := []struct {
		name             string
		sel              KeySelector
		dryRun           bool
		wantDeleted      []EntityKeys
		wantOne, wantTwo []string
	}{
		{
			name: "key",
			sel:  KeySelector{Key: "deps/x"},
			wantDeleted: []EntityKeys{
				{EntityRef: "component:one", Keys: []string{"deps/x"}},
				{EntityRef: "component:two", Keys: []string{"deps/x"}},
			},
			wantOne: []string{"a%b", "deps-other", "deps/y"},
			wantTwo: []string{"abc", "keep"},
		},
		{
			name: "prefix",
			sel:  KeySelector{Prefix: "deps/"},
			wantDeleted: []EntityKeys{
				{EntityRef: "component:one", Keys: []string{"deps/x", "deps/y"}},
				{EntityRef: "component:two", Keys: []string{"deps/x"}},
			},
			wantOne: []string{"a%b", "deps-other"},
			wantTwo: []string{"abc", "keep"},
		},
		{
			name:        "prefix is not a LIKE pattern",
			sel:         KeySelector{Prefix: "a%"},
			wantDeleted: []EntityKeys{{EntityRef: "component:one", Keys: []string{"a%b"}}},
			wantOne:     []string{"deps-other", "deps/x", "deps/y"},
			wantTwo:     []string{"abc", "deps/x", "keep"},
		},
		{
			name:   "dry run",
			sel:    KeySelector{Prefix: "deps/"},
			dryRun: true,
			wantDeleted: []EntityKeys{
				{EntityRef: "component:one", Keys: []string{"deps/x", "deps/y"}},
				{EntityRef: "component:two", Keys: []string{"deps/x"}},
			},
			wantOne: []string{"a%b", "deps-other", "deps/x", "deps/y"},
			wantTwo: []string{"abc", "deps/x", "keep"},
		},
		{
			name:    "no match",
			sel:     KeySelector{Key: "nope"},
			wantOne: []string{"a%b", "deps-other", "deps/x", "deps/y"},
			wantTwo: []string{"abc", "deps/x", "keep"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := seed(t)
			deleted, err := DeleteObservationsByKey(ctx, db, tt.sel, tt.dryRun)
			if err != nil {
				t.Fatalf("DeleteObservationsByKey: %v", err)
			}
			if diff := cmp.Diff(tt.wantDeleted, deleted); diff != "" {
				t.Errorf("deleted (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantOne, keysOf(t, db, "component:one")); diff != "" {
				t.Errorf("one: remaining keys (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantTwo, keysOf(t, db, "component:two")); diff != "" {
				t.Errorf("two: remaining keys (-want +got):\n%s", diff)
			}
		})
	}

	for _, sel := range []KeySelector{{}, {Key: "a", Prefix: "b"}} {
		if _, err := DeleteObservationsByKey(ctx, newTestDB(t), sel, false); err == nil {
			t.Errorf("selector %+v: want an error", sel)
		}
	}
}
