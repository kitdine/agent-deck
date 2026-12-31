package store

import "testing"

// A part without a value adds no setting, which every reader of the settings
// revision would take for a change. It still takes back an earlier value.
func TestSettleCheckpointAddsNoEmptyPart(t *testing.T) {
	core, err := Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close()
	var revision int
	settle := func(when, files, part string, changes int, want string, kept bool) {
		t.Helper()
		if err := core.SettleCheckpoint(t.Context(), map[string]string{"files": files, "part": part}); err != nil {
			t.Fatal(err)
		}
		before := revision
		if err := core.DB.QueryRow("SELECT revision FROM quota_projection_revision").Scan(&revision); err != nil {
			t.Fatal(err)
		}
		value, found, err := core.Setting(t.Context(), "part")
		if err != nil || value != want || found != kept || revision-before != changes {
			t.Fatalf("%s: part %q, stored %t, %d changes: %v", when, value, found, revision-before, err)
		}
		if value, _, err := core.Setting(t.Context(), "files"); err != nil || value != files {
			t.Fatalf("%s: files %q: %v", when, value, err)
		}
	}
	if err := core.DB.QueryRow("SELECT revision FROM quota_projection_revision").Scan(&revision); err != nil {
		t.Fatal(err)
	}
	settle("no part", "a", "", 1, "", false)
	settle("a part", "b", "x", 2, "x", true)
	settle("unchanged", "b", "x", 0, "x", true)
	settle("the part is gone", "b", "", 1, "", true)
	settle("still gone", "b", "", 0, "", true)

	// An empty part with a meaning is stored, once.
	for _, want := range []int{1, 0} {
		if err := core.SettleCheckpoint(t.Context(), map[string]string{"files": "b", "part": "", "meant": ""}, "meant"); err != nil {
			t.Fatal(err)
		}
		before := revision
		if err := core.DB.QueryRow("SELECT revision FROM quota_projection_revision").Scan(&revision); err != nil {
			t.Fatal(err)
		}
		if value, found, err := core.Setting(t.Context(), "meant"); err != nil || value != "" || !found || revision-before != want {
			t.Fatalf("the part with a meaning: %q, stored %t, %d changes, want %d: %v", value, found, revision-before, want, err)
		}
	}
}
