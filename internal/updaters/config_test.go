package updaters_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/Enzord758/archmaid/internal/updaters"
)

func TestConfigPath(t *testing.T) {
	for _, c := range []struct{ xdg, home, want string }{
		{"/x", "/h", "/x/archmaid/updaters.json"},
		{"", "/h", "/h/.config/archmaid/updaters.json"},
		{"rel", "/h", "/h/.config/archmaid/updaters.json"},
		{"", "", ""}, {"rel", "relhome", ""},
	} {
		if got := ConfigPath(c.xdg, c.home); got != c.want {
			t.Errorf("ConfigPath(%q,%q) = %q, want %q", c.xdg, c.home, got, c.want)
		}
	}
	if p := DefaultConfigPath(); !strings.HasPrefix(p, os.Getenv("XDG_CONFIG_HOME")+"/") {
		t.Errorf("DefaultConfigPath %q: want under the scratch XDG_CONFIG_HOME", p)
	}
}

func TestConfigRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "archmaid", "updaters.json")
	if c, err := Load(p); err != nil || len(c.Disabled)+len(c.Enabled)+len(c.GitRepos)+len(c.Custom) != 0 {
		t.Fatalf("missing file = defaults: %+v %v", c, err)
	}
	in := Config{
		Disabled: []string{"oh-my-zsh"}, Enabled: []string{"x"}, GitRepos: []string{"/a", "~/b"},
		Custom: []CustomUpdater{{ID: "mine", Title: "Mine", Argv: []string{"mytool", "up"}, DetectBin: "mytool", Timeout: "90s"}},
	}
	if err := Save(p, in); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode: %v %v", fi, err)
	}
	if d, _ := os.Stat(filepath.Dir(p)); d.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", d.Mode().Perm())
	}
	if es, _ := os.ReadDir(filepath.Dir(p)); len(es) != 1 {
		t.Errorf("temp file left behind: %v", es)
	}
	out, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(out.Disabled, ",") != "oh-my-zsh" || len(out.GitRepos) != 2 || out.Custom[0].Timeout != "90s" || out.Custom[0].Argv[1] != "up" {
		t.Errorf("%+v", out)
	}
}

func TestConfigRefusals(t *testing.T) {
	c := func(argv ...string) Config {
		return Config{Custom: []CustomUpdater{{ID: "mine", Argv: argv}}}
	}
	bad := map[string]Config{
		"clash with registry": {Custom: []CustomUpdater{{ID: "oh-my-zsh", Argv: []string{"x"}}}},
		"duplicate id":        {Custom: []CustomUpdater{{ID: "a", Argv: []string{"x"}}, {ID: "a", Argv: []string{"y"}}}},
		"bad id":              {Custom: []CustomUpdater{{ID: "Bad_Id", Argv: []string{"x"}}}},
		"empty argv":          c(),
		"empty argv[0]":       c(""),
		"sudo":                c("sudo", "x"),
		"su":                  c("su"),
		"pkexec":              c("pkexec", "x"),
		"doas":                c("doas", "x"),
		"run0":                c("run0", "x"),
		"pkttyagent":          c("pkttyagent"),
		"absolute sudo":       c(filepath.Join("/usr", "bin", "su"+"do"), "x"),
		"relative pkexec":     c("./bin/pkexec"),
		"sh -c":               c("sh", "-c", "x"),
		"bash -c":             c("/bin/bash", "-c", "x"),
		"zsh -lc":             c("zsh", "-lc", "x"),
		"env sudo":            c("env", "sudo", "x"),
		"env -S sudo":         c("env", "-S", "sudo x"),
		"nice doas":           c("nice", "-n", "5", "/usr/bin/doas", "x"),
		"busybox su":          c("busybox", "su"),
		"timeout env sh":      c("timeout", "5", "env", "sh", "-c", "sudo x"),
		"detect path":         {Custom: []CustomUpdater{{ID: "a", Argv: []string{"x"}, DetectBin: "/bin/x"}}},
		"timeout junk":        {Custom: []CustomUpdater{{ID: "a", Argv: []string{"x"}, Timeout: "soon"}}},
		"timeout zero":        {Custom: []CustomUpdater{{ID: "a", Argv: []string{"x"}, Timeout: "0s"}}},
		"timeout huge":        {Custom: []CustomUpdater{{ID: "a", Argv: []string{"x"}, Timeout: "48h"}}},
		"relative repo":       {GitRepos: []string{"rel/repo"}},
		"empty disabled id":   {Disabled: []string{""}},
		"empty enabled id":    {Enabled: []string{""}},
	}
	dir := t.TempDir()
	for name, cfg := range bad {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "_")+".json")
		if err := Save(p, cfg); err == nil {
			t.Errorf("%s: Save accepted it", name)
		}
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s: Save wrote a file", name)
		}
	}
	// A shell without -c, and a shell script, are fine; -- options are not -c.
	for _, ok := range []Config{c("bash", "script.sh"), c("sh", "--version"), c("mytool", "-c", "x")} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%v: %v", ok.Custom[0].Argv, err)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"malformed":   `{"disabled": [`,
		"wrong type":  `{"disabled": "x"}`,
		"unknown key": `{"disabld": ["x"]}`,
		"trailing":    `{} {}`,
		"invalid":     `{"custom":[{"id":"a","argv":["sudo","x"]}]}`,
	} {
		p := filepath.Join(dir, name+".json")
		os.WriteFile(p, []byte(body), 0o600)
		c, err := Load(p)
		if err == nil || !strings.Contains(err.Error(), p) {
			t.Errorf("%s: err = %v", name, err)
		}
		if len(c.Disabled)+len(c.Custom) != 0 {
			t.Errorf("%s: partial config returned", name)
		}
	}
	if _, err := Load(""); err == nil {
		t.Error("Load(\"\")")
	}
	if err := Save("", Config{}); err == nil {
		t.Error("Save(\"\")")
	}
	if _, err := Load(dir); err == nil { // a directory: unreadable
		t.Error("Load(dir)")
	}
	// Save into an unwritable place reports it
	f := filepath.Join(dir, "file")
	os.WriteFile(f, nil, 0o600)
	if err := Save(filepath.Join(f, "x", "updaters.json"), Config{}); err == nil {
		t.Error("Save under a file")
	}
}

// TestAURHelperValidate: aur_helper is paru, yay or absent; anything else is
// refused by Validate, Load and Save, and a good one round-trips.
func TestAURHelperValidate(t *testing.T) {
	for _, v := range []string{"", "paru", "yay"} {
		if err := (Config{AURHelper: v}).Validate(); err != nil {
			t.Errorf("aur_helper %q: %v", v, err)
		}
	}
	for _, v := range []string{"pikaur", "Yay", "yay; rm", "/usr/bin/yay", " paru"} {
		if err := (Config{AURHelper: v}).Validate(); err == nil {
			t.Errorf("aur_helper %q accepted", v)
		}
	}
	p := filepath.Join(t.TempDir(), "updaters.json")
	if err := Save(p, Config{AURHelper: "yay"}); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(p); err != nil || c.AURHelper != "yay" {
		t.Errorf("round trip: %+v %v", c, err)
	}
	if err := Save(p, Config{AURHelper: "pikaur"}); err == nil {
		t.Error("Save accepted pikaur")
	}
	if err := os.WriteFile(p, []byte(`{"aur_helper":"pikaur"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := Load(p); err == nil || c.AURHelper != "" {
		t.Errorf("Load of a bad aur_helper: %+v %v", c, err)
	}
}
