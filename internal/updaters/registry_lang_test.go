package updaters_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/rootlauncher"
	. "github.com/Enzord758/archmaid/internal/updaters"
)

// langRow is one v1.2.0 language-toolchain entry: what it runs, its default
// and risk, and which binaries must be on PATH for it to be found.
type langRow struct {
	id      string
	argv    string
	bins    []string
	def     bool
	risk    Risk
	timeout time.Duration
	ok      []int
}

var langRows = []langRow{
	{"rustup", "rustup update", []string{"rustup"}, true, RiskLow, 20 * time.Minute, nil},
	{"cargo-update", "cargo install-update -a", []string{"cargo", "cargo-install-update"}, false, RiskMedium, time.Hour, nil},
	{"pipx", "pipx upgrade-all --include-injected", []string{"pipx"}, true, RiskMedium, 15 * time.Minute, nil},
	{"uv-tools", "uv tool upgrade --all", []string{"uv"}, true, RiskLow, 15 * time.Minute, nil},
	{"mise", "mise upgrade --yes", []string{"mise"}, false, RiskHigh, 30 * time.Minute, nil},
}

func TestLangRegistryTable(t *testing.T) {
	var got []string
	for _, s := range Registry {
		if s.Category == "Languages" {
			got = append(got, s.ID)
		}
	}
	var want []string
	for _, r := range langRows {
		want = append(want, r.id)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Languages entries = %v, want %v", got, want)
	}
	env := DetectEnv{Home: "/home/u"}
	for _, r := range langRows {
		s, ok := ByID(r.id)
		if !ok {
			t.Fatalf("no %s", r.id)
		}
		cmds := s.Commands(env, Config{})
		if len(cmds) != 1 {
			t.Fatalf("%s: %d cmds", r.id, len(cmds))
		}
		c := cmds[0]
		if a := strings.Join(c.Argv, " "); a != r.argv {
			t.Errorf("%s: argv %q, want %q", r.id, a, r.argv)
		}
		if c.Timeout != r.timeout || !slices.Equal(c.OKExit, r.ok) || len(c.Env) != 0 {
			t.Errorf("%s: timeout %v ok %v env %v", r.id, c.Timeout, c.OKExit, c.Env)
		}
		if s.Default != r.def || s.Risk != r.risk {
			t.Errorf("%s: default %v risk %s", r.id, s.Default, s.Risk)
		}
		if s.Root != RootNone || s.SudoByName || !s.Net || s.Gate != nil || s.Verified == "" || s.Title == "" {
			t.Errorf("%s: Root/SudoByName/Net/Gate/Verified/Title wrong: %+v", r.id, s)
		}
		if rootlauncher.Find(c.Argv) != "" {
			t.Errorf("%s: RootLauncher refuses %v", r.id, c.Argv)
		}
		if !slices.Contains(c.Argv, "--yes") && r.id == "mise" {
			t.Error("mise must pass --yes")
		}
		for _, a := range c.Argv {
			if strings.ContainsAny(a, " ;|&$`") {
				t.Errorf("%s: shell-looking argument %q", r.id, a)
			}
		}
	}
}

func TestLangDiscoverDetection(t *testing.T) {
	for _, r := range langRows {
		t.Run(r.id, func(t *testing.T) {
			f := newFake(t)
			if r.id == "uv-tools" {
				f.mkdir(t, ".local/share/uv/tools/ruff")
			}
			if d := find(t, Discover(f.detect(), Config{}), r.id); d.Detected || d.Enabled || d.Reason == "" {
				t.Errorf("nothing on PATH: %+v", d)
			}
			// Each binary alone is not enough when there are two (cargo).
			for i := range r.bins {
				f := newFake(t, r.bins[:i+1]...)
				if r.id == "uv-tools" {
					f.mkdir(t, ".local/share/uv/tools/ruff")
				}
				d := find(t, Discover(f.detect(), Config{}), r.id)
				full := i == len(r.bins)-1
				if d.Detected != full {
					t.Errorf("with %v: detected %v", r.bins[:i+1], d.Detected)
				}
				if full && d.Enabled != r.def {
					t.Errorf("enabled %v, default %v", d.Enabled, r.def)
				}
			}
			// Opt-in entries switch on through Config.Enabled, and off again
			// through Disabled.
			f2 := newFake(t, r.bins...)
			if r.id == "uv-tools" {
				f2.mkdir(t, ".local/share/uv/tools/ruff")
			}
			if d := find(t, Discover(f2.detect(), Config{Enabled: []string{r.id}}), r.id); !d.Enabled {
				t.Errorf("enabled in config: %+v", d)
			}
			if d := find(t, Discover(f2.detect(), Config{Disabled: []string{r.id}, Enabled: []string{r.id}}), r.id); d.Enabled {
				t.Errorf("disabled in config: %+v", d)
			}
		})
	}
}

func TestUVToolsNeedsATool(t *testing.T) {
	f := newFake(t, "uv")
	// No folder, an empty one, and one holding only uv's lock file: no tool.
	if d := find(t, Discover(f.detect(), Config{}), "uv-tools"); d.Detected || !strings.Contains(d.Reason, "uv/tools") {
		t.Errorf("no tools dir: %+v", d)
	}
	f.mkdir(t, ".local/share/uv/tools")
	if d := find(t, Discover(f.detect(), Config{}), "uv-tools"); d.Detected {
		t.Errorf("empty tools dir: %+v", d)
	}
	if err := os.WriteFile(filepath.Join(f.home, ".local/share/uv/tools/.lock"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.mkdir(t, ".local/share/uv/tools/.hidden")
	if d := find(t, Discover(f.detect(), Config{}), "uv-tools"); d.Detected {
		t.Errorf("lock file only: %+v", d)
	}
	f.mkdir(t, ".local/share/uv/tools/ruff")
	if d := find(t, Discover(f.detect(), Config{}), "uv-tools"); !d.Detected || !d.Enabled {
		t.Errorf("one tool: %+v", d)
	}
	// XDG_DATA_HOME moves the folder; UV_TOOL_DIR (absolute) beats it.
	f.env["XDG_DATA_HOME"] = filepath.Join(f.home, "data")
	if d := find(t, Discover(f.detect(), Config{}), "uv-tools"); d.Detected {
		t.Errorf("XDG_DATA_HOME moves the lookup: %+v", d)
	}
	custom := t.TempDir()
	if err := os.Mkdir(filepath.Join(custom, "black"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.env["UV_TOOL_DIR"] = custom
	if d := find(t, Discover(f.detect(), Config{}), "uv-tools"); !d.Detected {
		t.Errorf("UV_TOOL_DIR: %+v", d)
	}
	f.env["UV_TOOL_DIR"] = "relative/dir" // uv's own override must be absolute here
	if d := find(t, Discover(f.detect(), Config{}), "uv-tools"); d.Detected {
		t.Errorf("relative UV_TOOL_DIR ignored: %+v", d)
	}
}

// TestLangEntriesHaveNoGate: detection stats and reads a folder, nothing
// else, and these five need no probe (no pipx --quiet, no version check).
func TestLangEntriesHaveNoGate(t *testing.T) {
	for _, r := range langRows {
		if s, _ := ByID(r.id); s.Gate != nil {
			t.Errorf("%s: pipx --quiet and the like are left out, so no probe: %+v", r.id, s.Gate)
		}
	}
}

// A v1.1-style updaters.json with a custom entry named like a built-in that a
// later release added (the README's old example was "rustup") still loads:
// the custom entry replaces the built-in, once, in its place.
func TestCustomEntryWithABuiltInIDReplacesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "updaters.json")
	body := `{"custom":[{"id":"rustup","title":"My rust","argv":["rustup","update","--no-self-update"],"timeout":"20m"}]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("v1.1-style file refused: %v", err)
	}
	f := newFake(t, "rustup", "pipx")
	got := Discover(f.detect(), cfg)
	n := 0
	for i, d := range got {
		if d.Spec.ID != "rustup" {
			continue
		}
		n++
		if !d.Spec.Custom || !d.Spec.Replaces || !d.Enabled || d.Spec.Title != "My rust" {
			t.Errorf("rustup: %+v", d.Spec)
		}
		if a := strings.Join(d.Spec.Commands(f.detect(), cfg)[0].Argv, " "); a != "rustup update --no-self-update" {
			t.Errorf("argv %q", a)
		}
		if b, _ := ByID("rustup"); i != slices.IndexFunc(got, func(x Found) bool { return x.Spec.ID == b.ID }) || d.Spec.Category != b.Category {
			t.Errorf("not in the built-in's place: index %d category %s", i, d.Spec.Category)
		}
	}
	if n != 1 {
		t.Errorf("discovery lists rustup %d times", n)
	}
	// disabled / enabled naming the id apply to the custom entry.
	cfg.Disabled = []string{"rustup"}
	if d := find(t, Discover(f.detect(), cfg), "rustup"); d.Enabled || !d.Spec.Custom {
		t.Errorf("disabled: %+v", d)
	}
	// An unrelated custom entry is not a replacement.
	other := Config{Custom: []CustomUpdater{{ID: "mine", Argv: []string{"rustup"}}}}
	if d := find(t, Discover(f.detect(), other), "mine"); d.Spec.Replaces {
		t.Error("a new id is not a replacement")
	}
	// Its refusals stay, and a duplicate custom id is still invalid.
	for name, c := range map[string]Config{
		"sudo":      {Custom: []CustomUpdater{{ID: "rustup", Argv: []string{"sudo", "x"}}}},
		"sh -c":     {Custom: []CustomUpdater{{ID: "rustup", Argv: []string{"sh", "-c", "x"}}}},
		"duplicate": {Custom: []CustomUpdater{{ID: "rustup", Argv: []string{"x"}}, {ID: "rustup", Argv: []string{"y"}}}},
	} {
		if c.Validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
