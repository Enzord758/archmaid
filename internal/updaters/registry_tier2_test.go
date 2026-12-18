package updaters_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Enzord758/archmaid/internal/rootlauncher"
	. "github.com/Enzord758/archmaid/internal/updaters"
)

// tier2Row is one v1.3.0 entry (#341). The fake PATH of newFake never
// depends on what the machine has installed.
type tier2Row struct {
	id       string
	category string
	argv     string
	gate     string
	bins     []string
	def      bool
	risk     Risk
	timeout  time.Duration
	ok       []int
	env      []string
}

var tier2Rows = []tier2Row{
	{"lensfun", "Other", "lensfun-update-data", "", []string{"lensfun-update-data"}, true, RiskLow, DefaultTimeout, []int{0, 1}, nil},
	{"go-tools", "Other", "gup update", "", []string{"gup"}, false, RiskMedium, 30 * time.Minute, nil, nil},
	{"gh-skills", "Packages", "gh skill update --all", "gh skill --help", []string{"gh"}, true, RiskLow, DefaultTimeout, nil, []string{"GH_PROMPT_DISABLED=1", "GIT_TERMINAL_PROMPT=0"}},
}

func TestTier2RegistryTable(t *testing.T) {
	env := DetectEnv{Home: "/home/u"}
	for _, r := range tier2Rows {
		s, ok := ByID(r.id)
		if !ok {
			t.Fatalf("no %s", r.id)
		}
		if s.Category != r.category {
			t.Errorf("%s: category %q", r.id, s.Category)
		}
		cmds := s.Commands(env, Config{})
		if len(cmds) != 1 {
			t.Fatalf("%s: %d cmds", r.id, len(cmds))
		}
		c := cmds[0]
		if a := strings.Join(c.Argv, " "); a != r.argv {
			t.Errorf("%s: argv %q, want %q", r.id, a, r.argv)
		}
		if c.Timeout != r.timeout || !slices.Equal(c.OKExit, r.ok) || len(c.Env) != len(r.env) || c.InHome != (r.id == "gh-skills") {
			t.Errorf("%s: timeout %v ok %v env %v", r.id, c.Timeout, c.OKExit, c.Env)
		}
		if !slices.Equal(c.Env, r.env) {
			t.Errorf("%s: env %v, want %v", r.id, c.Env, r.env)
		}
		if s.Default != r.def || s.Risk != r.risk {
			t.Errorf("%s: default %v risk %s", r.id, s.Default, s.Risk)
		}
		if s.Root != RootNone || s.SudoByName || !s.Net || s.Verified == "" || s.Title == "" {
			t.Errorf("%s: Root/SudoByName/Net/Verified/Title wrong: %+v", r.id, s)
		}
		if (s.Gate == nil) != (r.gate == "") || (s.Gate != nil && strings.Join(s.Gate.Argv, " ") != r.gate) {
			t.Errorf("%s: gate %+v, want %q", r.id, s.Gate, r.gate)
		}
		if rootlauncher.Find(c.Argv) != "" {
			t.Errorf("%s: RootLauncher refuses %v", r.id, c.Argv)
		}
		if err := (Config{Custom: []CustomUpdater{{ID: "x", Argv: c.Argv}}}).Validate(); err != nil {
			t.Errorf("%s: %v", r.id, err)
		}
	}
}

// Exit 1 of lensfun-update-data is "no newer database": a success. 3 (no
// location responsive) and any other code fail.
func TestLensfunExitCodes(t *testing.T) {
	s, _ := ByID("lensfun")
	c := s.Commands(DetectEnv{Home: "/home/u"}, Config{})[0]
	for code, want := range map[int]bool{0: true, 1: true, 2: false, 3: false, 127: false} {
		if c.OK(code) != want {
			t.Errorf("exit %d: OK = %v", code, !want)
		}
	}
}

func TestTier2Detection(t *testing.T) {
	for _, r := range tier2Rows {
		t.Run(r.id, func(t *testing.T) {
			// Nothing on PATH, whatever the machine has.
			f := newFake(t)
			if d := find(t, Discover(f.detect(), Config{}), r.id); d.Detected || d.Enabled || d.Reason == "" {
				t.Errorf("nothing on PATH: %+v", d)
			}
			// Another tool is not enough: `go` alone is not gup.
			f = newFake(t, "go", "lensfun-update-datum")
			if d := find(t, Discover(f.detect(), Config{}), r.id); d.Detected {
				t.Errorf("an unrelated binary detected it: %+v", d)
			}
			f = newFake(t, r.bins...)
			d := find(t, Discover(f.detect(), Config{}), r.id)
			if !d.Detected || d.Enabled != r.def {
				t.Errorf("on PATH: %+v, default %v", d, r.def)
			}
			if d := find(t, Discover(f.detect(), Config{Enabled: []string{r.id}}), r.id); !d.Enabled {
				t.Errorf("enabled in config: %+v", d)
			}
			if d := find(t, Discover(f.detect(), Config{Disabled: []string{r.id}}), r.id); d.Enabled {
				t.Errorf("disabled in config: %+v", d)
			}
		})
	}
}

// A user's custom go-tools (the old README example) replaces the built-in.
func TestGoToolsCustomReplaces(t *testing.T) {
	f := newFake(t, "gup")
	cfg := Config{Custom: []CustomUpdater{{ID: "go-tools", Title: "mine", Argv: []string{"gup", "update", "-q"}}}}
	d := find(t, Discover(f.detect(), cfg), "go-tools")
	if !d.Spec.Replaces || d.Spec.Title != "mine" {
		t.Errorf("custom go-tools: %+v", d.Spec)
	}
}
