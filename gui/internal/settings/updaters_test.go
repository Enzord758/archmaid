package settings

import (
	"reflect"
	"testing"

	"github.com/Enzord758/archmaid/internal/updaters"
)

func TestBuildUpdaterListKeepsAbsentOnes(t *testing.T) {
	found := updaters.Discover(updaters.DetectEnv{Path: "/nonexistent", Home: "/nonexistent"}, updaters.Config{})
	l := BuildUpdaterList(found)
	if len(l.Groups) != 0 || len(l.Absent) != len(updaters.Registry) {
		t.Fatalf("groups %d absent %d, want none and all %d", len(l.Groups), len(l.Absent), len(updaters.Registry))
	}
	for _, r := range l.Absent {
		if r.Reason == "" || r.Enabled {
			t.Errorf("%s: reason %q enabled %v", r.ID, r.Reason, r.Enabled)
		}
	}
}

func TestWithToggle(t *testing.T) {
	c := updaters.Config{Disabled: []string{"a"}, Enabled: []string{"b"}, GitRepos: []string{"/r"}}
	if got := WithToggle(c, "x", true, false); !reflect.DeepEqual(got.Disabled, []string{"a", "x"}) {
		t.Errorf("default-on off: %v", got.Disabled)
	}
	if got := WithToggle(c, "a", true, true); len(got.Disabled) != 0 {
		t.Errorf("default-on back on: %v", got.Disabled)
	}
	if got := WithToggle(c, "y", false, true); !reflect.DeepEqual(got.Enabled, []string{"b", "y"}) {
		t.Errorf("opt-in on: %v", got.Enabled)
	}
	if got := WithToggle(c, "b", false, false); len(got.Enabled) != 0 || len(got.Disabled) != 1 {
		t.Errorf("opt-in off: %+v", got)
	}
	if !reflect.DeepEqual(c.Disabled, []string{"a"}) {
		t.Errorf("the input changed: %v", c.Disabled)
	}
}

func TestRepos(t *testing.T) {
	c, ok := WithRepo(updaters.Config{}, "/home/u/src/")
	if !ok || !reflect.DeepEqual(c.GitRepos, []string{"/home/u/src"}) {
		t.Fatalf("%v %v", ok, c.GitRepos)
	}
	if _, ok := WithRepo(c, "/home/u/src"); ok {
		t.Error("a repo twice")
	}
	if got := WithoutRepo(c, "/home/u/src"); len(got.GitRepos) != 0 || len(c.GitRepos) != 1 {
		t.Errorf("%v / %v", got.GitRepos, c.GitRepos)
	}
}

func TestRowTagsNoteAReplacedBuiltIn(t *testing.T) {
	if got := RowTags(UpdaterRow{Custom: true, Replaces: true, Risk: "medium"}); got != "custom · replaces built-in · medium risk" {
		t.Errorf("tags %q", got)
	}
	if got := RowTags(UpdaterRow{Custom: true, Risk: "medium"}); got != "custom · medium risk" {
		t.Errorf("tags %q", got)
	}
	f := updaters.Discover(updaters.DetectEnv{Path: "/nonexistent", Home: "/nonexistent"},
		updaters.Config{Custom: []updaters.CustomUpdater{{ID: "rustup", Argv: []string{"x"}}}})
	for _, r := range BuildUpdaterList(f).Absent {
		if r.ID == "rustup" && !r.Replaces {
			t.Error("the replacing row lost its flag")
		}
	}
}
