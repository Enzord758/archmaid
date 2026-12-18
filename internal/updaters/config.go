package updaters

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Enzord758/archmaid/internal/rootlauncher"
)

// Config is $XDG_CONFIG_HOME/archmaid/updaters.json.
type Config struct {
	Disabled []string        `json:"disabled,omitempty"`  // ids switched off
	Enabled  []string        `json:"enabled,omitempty"`   // ids switched on (opt-in entries)
	GitRepos []string        `json:"git_repos,omitempty"` // repos git-repos pulls (absolute or ~/...)
	Custom   []CustomUpdater `json:"custom,omitempty"`
	// AURHelper is the AUR helper archmaid uses, "paru" or "yay"; empty
	// means autodetect (paru, then yay). internal/aurhelper and
	// packaging/systemd/archmaid-updates-check read it.
	AURHelper string `json:"aur_helper,omitempty"`
}

// CustomUpdater is a user-defined updater: argv, never a shell string, never
// root.
type CustomUpdater struct {
	ID        string   `json:"id"`
	Title     string   `json:"title,omitempty"`
	Argv      []string `json:"argv"`
	DetectBin string   `json:"detect_bin,omitempty"` // default argv[0]
	Timeout   string   `json:"timeout,omitempty"`    // Go duration, e.g. "5m"; default 10m
}

var idRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// refusedBins are never allowed as a custom argv[0] (by base name, so also
// as an absolute path): privilege escalation.
var refusedBins = map[string]bool{"sudo": true, "su": true, "pkexec": true, "doas": true, "run0": true, "pkttyagent": true}

// shells with -c would hide any command from this check.
var shellBins = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true}

// MaxTimeout caps a custom updater's timeout.
const MaxTimeout = 24 * time.Hour

// Validate refuses a config the engine must not run.
func (c Config) Validate() error {
	for _, l := range [][]string{c.Disabled, c.Enabled} {
		for _, id := range l {
			if id == "" {
				return errors.New("empty id in disabled/enabled")
			}
		}
	}
	for _, r := range c.GitRepos {
		if !(filepath.IsAbs(r) || strings.HasPrefix(r, "~/")) {
			return fmt.Errorf("git_repos: %q must be an absolute path or start with ~/", r)
		}
	}
	if c.AURHelper != "" && c.AURHelper != "paru" && c.AURHelper != "yay" {
		return fmt.Errorf("aur_helper: %q must be \"paru\" or \"yay\" (or left out to autodetect)", c.AURHelper)
	}
	seen := map[string]bool{}
	for i, u := range c.Custom {
		if err := u.validate(); err != nil {
			return fmt.Errorf("custom[%d] %q: %w", i, u.ID, err)
		}
		// An id that is a built-in's REPLACES it (Discover): a file written
		// before a release added that built-in keeps working.
		if seen[u.ID] {
			return fmt.Errorf("custom[%d]: duplicate id %q", i, u.ID)
		}
		seen[u.ID] = true
	}
	return nil
}

func (u CustomUpdater) validate() error {
	if !idRE.MatchString(u.ID) {
		return errors.New("id must be kebab-case (a-z, 0-9, -)")
	}
	if len(u.Argv) == 0 || u.Argv[0] == "" {
		return errors.New("argv is empty")
	}
	base := filepath.Base(u.Argv[0])
	if refusedBins[base] {
		return fmt.Errorf("argv[0] %q: privilege tools are refused", u.Argv[0])
	}
	if bad := rootlauncher.Find(u.Argv); bad != "" {
		// the same check the run makes (privilege.UserCommand), said when the
		// file is read or saved, not when the updater has already been chosen
		return fmt.Errorf("argv starts %s: a user-level updater may not start sudo, doas, pkexec, su or run0", bad)
	}
	if shellBins[base] {
		for _, a := range u.Argv[1:] {
			if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "c") {
				return fmt.Errorf("argv: %s -c (a shell string) is refused; give the program and its arguments", base)
			}
		}
	}
	if u.DetectBin != "" && strings.Contains(u.DetectBin, "/") {
		return errors.New("detect_bin is a name, not a path")
	}
	if u.Timeout != "" {
		d, err := time.ParseDuration(u.Timeout)
		if err != nil || d <= 0 || d > MaxTimeout {
			return fmt.Errorf("timeout %q: want a duration between 1s and 24h", u.Timeout)
		}
	}
	return nil
}

// CustomSpecs turns the custom entries into Specs (always Root None, off
// until detected). Entries that fail validation are skipped; Load and Save
// already refuse them.
func (c Config) CustomSpecs() []Spec {
	var out []Spec
	for _, u := range c.Custom {
		if u.validate() != nil {
			continue
		}
		d := DefaultTimeout
		if u.Timeout != "" {
			d, _ = time.ParseDuration(u.Timeout)
		}
		bin := u.DetectBin
		if bin == "" {
			bin = u.Argv[0]
		}
		title := u.Title
		if title == "" {
			title = u.ID
		}
		out = append(out, Spec{
			ID: u.ID, Title: title, Category: "Custom", Custom: true,
			Detect: []Rule{detectCustomBin(bin)},
			Cmds:   []Cmd{{Argv: append([]string{}, u.Argv...), Timeout: d}},
			Root:   RootNone, Default: true, Risk: RiskMedium,
			Verified: "user-defined (updaters.json)",
		})
	}
	return out
}

// detectCustomBin: a bare name is looked up on PATH; an absolute argv[0]
// is a path check.
func detectCustomBin(bin string) Rule {
	if filepath.IsAbs(bin) {
		return Path(bin)
	}
	return Bin(bin)
}

// ConfigPath is the config file: $XDG_CONFIG_HOME/archmaid/updaters.json, or
// $HOME/.config/archmaid/updaters.json when XDG_CONFIG_HOME is unset or not
// absolute (as gui/internal/settings does). "" when neither is usable.
func ConfigPath(xdgConfigHome, home string) string {
	dir := xdgConfigHome
	if !filepath.IsAbs(dir) {
		if !filepath.IsAbs(home) {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "archmaid", "updaters.json")
}

// DefaultConfigPath is ConfigPath from the process's environment.
func DefaultConfigPath() string {
	return ConfigPath(os.Getenv("XDG_CONFIG_HOME"), os.Getenv("HOME"))
}

var errNoConfigDir = errors.New("no config folder: neither XDG_CONFIG_HOME nor HOME is set")

// Load reads the config at path. A missing file is the defaults. A file that
// is unreadable, malformed (unknown keys included) or invalid is an error to
// show; the returned Config is then empty, never a silently trimmed one.
func Load(path string) (Config, error) {
	if path == "" {
		return Config{}, errNoConfigDir
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if dec.More() {
		return Config{}, fmt.Errorf("%s: trailing data after the JSON object", path)
	}
	if err := c.Validate(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Save validates c and writes it to path atomically (temp file in the same
// folder, synced, renamed), mode 0600, creating the folder 0700.
func Save(path string, c Config) error {
	if path == "" {
		return errNoConfigDir
	}
	if err := c.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".updaters.json.*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // a no-op once renamed
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
