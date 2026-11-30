package savegame

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type v3 struct {
	Level  string `json:"level"`
	Coins  int    `json:"coins"`
	Deaths int    `json:"deaths"`
}

// format3: v1 {"version":1,"stage":"…","gold":N} (bare, before the
// envelope); v2 renames stage→level and gold→coins; v3 adds deaths.
func format3() *Format {
	return &Format{Name: "test-game", Version: 3, Migrations: map[int]func(json.RawMessage) (json.RawMessage, error){
		1: func(d json.RawMessage) (json.RawMessage, error) {
			var m map[string]any
			if err := json.Unmarshal(d, &m); err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"level": m["stage"], "coins": m["gold"]})
		},
		2: func(d json.RawMessage) (json.RawMessage, error) {
			var m map[string]any
			if err := json.Unmarshal(d, &m); err != nil {
				return nil, err
			}
			m["deaths"] = 0
			return json.Marshal(m)
		},
	}}
}

// TestSaveMigrates (roadmap G-16): a bare version-1 document and an
// enveloped version-2 save both load as version 3; the current version
// round-trips.
func TestSaveMigrates(t *testing.T) {
	f := format3()
	var got v3
	ver, err := f.Decode([]byte(`{"version":1,"stage":"cave","gold":7}`), &got)
	if err != nil || ver != 1 || got != (v3{Level: "cave", Coins: 7}) {
		t.Fatalf("v1: %+v from %d, %v", got, ver, err)
	}
	two := &Format{Name: "test-game", Version: 2}
	b, _ := two.Encode(map[string]any{"level": "lake", "coins": 3})
	got = v3{}
	if ver, err = f.Decode(b, &got); err != nil || ver != 2 || got != (v3{Level: "lake", Coins: 3}) {
		t.Fatalf("v2: %+v from %d, %v", got, ver, err)
	}
	cur := v3{Level: "peak", Coins: 9, Deaths: 2}
	b, _ = f.Encode(cur)
	got = v3{}
	if ver, err = f.Decode(b, &got); err != nil || ver != 3 || got != cur {
		t.Fatalf("v3: %+v from %d, %v", got, ver, err)
	}
}

// TestSaveRefuses: a newer save, another format's, a damaged one (the
// checksum) and a gap in the migrations each fail, saying which.
func TestSaveRefuses(t *testing.T) {
	f := format3()
	var got v3
	newer := &Format{Name: "test-game", Version: 4}
	b, _ := newer.Encode(v3{})
	if _, err := f.Decode(b, &got); !errors.Is(err, ErrNewer) {
		t.Errorf("newer: %v", err)
	}
	other := &Format{Name: "other", Version: 1}
	b, _ = other.Encode(v3{})
	if _, err := f.Decode(b, &got); !errors.Is(err, ErrFormat) {
		t.Errorf("other format: %v", err)
	}
	b, _ = f.Encode(v3{Coins: 5})
	tampered := []byte(replaceOnce(string(b), `"coins": 5`, `"coins": 6`))
	if _, err := f.Decode(tampered, &got); !errors.Is(err, ErrCorrupt) {
		t.Errorf("tampered: %v", err)
	}
	gap := format3()
	delete(gap.Migrations, 2)
	if _, err := gap.Decode([]byte(`{"version":1,"stage":"a","gold":1}`), &got); !errors.Is(err, ErrMigrate) {
		t.Errorf("missing migration: %v", err)
	}
}

func replaceOnce(s, old, new string) string {
	for i := 0; i+len(old) <= len(s); i++ {
		if s[i:i+len(old)] == old {
			return s[:i] + new + s[i+len(old):]
		}
	}
	return s
}

// TestWriteInterrupted: a write stopped at each of its steps, or a save
// torn on disk, leaves the previous valid save readable — at path or at
// path.prev — never nothing.
func TestWriteInterrupted(t *testing.T) {
	for _, stop := range []string{"partial", "written", "kept"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "slot1.save")
		f := format3()
		if err := f.Write(path, v3{Level: "old", Coins: 1}); err != nil {
			t.Fatal(err)
		}
		if err := f.Write(path, v3{Level: "older-then-old", Coins: 2}); err != nil { // .prev exists too
			t.Fatal(err)
		}
		if err := f.Write(path, v3{Level: "old", Coins: 3}); err != nil {
			t.Fatal(err)
		}
		f.crash = func(step string) bool { return step == stop }
		if err := f.Write(path, v3{Level: "new", Coins: 4}); err == nil {
			t.Fatalf("%s: the stopped write reported success", stop)
		}
		var got v3
		used, _, err := f.Read(path, &got)
		if err != nil || got != (v3{Level: "old", Coins: 3}) {
			t.Errorf("stopped after %q: read %+v from %s, %v; want the previous save", stop, got, used, err)
		}
		left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*"))
		if len(left) != 0 {
			t.Errorf("stopped after %q: temporary files left %v", stop, left)
		}
	}
	// Torn in place (power lost after the rename, before the data was on
	// disk): Read falls back to the previous save.
	dir := t.TempDir()
	path := filepath.Join(dir, "slot1.save")
	f := format3()
	f.Write(path, v3{Level: "a", Coins: 1})
	f.Write(path, v3{Level: "b", Coins: 2})
	b, _ := os.ReadFile(path)
	os.WriteFile(path, b[:len(b)/2], 0o644)
	var got v3
	used, _, err := f.Read(path, &got)
	if err != nil || used != path+".prev" || got.Level != "a" {
		t.Errorf("torn save: read %+v from %s, %v; want a from .prev", got, used, err)
	}
	// Nothing at all.
	if _, _, err := f.Read(filepath.Join(dir, "none"), &got); !errors.Is(err, ErrNoSave) {
		t.Errorf("no save: %v", err)
	}
}
