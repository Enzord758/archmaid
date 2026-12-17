package privilege

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/Enzord758/archmaid/internal/sysbin"
)

// The kept password's config guard, the PATH guard's twin (pathguard.go).
// paru and yay choose the program they run sudo with, and what they run it
// on, from files the user can write, so a build script under an earlier run
// can plant them (the update step is yay or paru itself since #325, so
// topgrade's own config is no longer read or guarded):
//
//   - paru.conf ($PARU_CONF, else <config>/paru/paru.conf): the programs it
//     runs (Sudo, Pacman, PacmanConf as a binary, Makepkg, Git, Gpg, Pkgctl,
//     Bat) and the options that run a command through sudo or the shell
//     (SudoFlags, SudoLoop = args, which paru runs as `sudo args` every few
//     minutes; PreBuildCommand), the config files pacman and makepkg read
//     (PacmanConf), and Include (which can pull in any of those);
//   - yay's config.json and init.lua (+ any other *.lua beside it, which
//     require() loads): sudobin, sudoflags, pacmanbin, pacmanconf,
//     makepkgbin, gitbin, gpgbin (Lua: sudo_bin, sudo_flags, ... in snake
//     case), and Lua that can start a program (os.execute, io.popen).
//
// Sources: paru's man/paru.conf.5 and src/config.rs (v2.2.1); yay v13.1.0's
// pkg/settings/config.go (json and lua tags), doc/lua.md and meta/yay.d.lua.
//
// A script named there that execs the real sudo -A with a command of its own
// is sudo run by the helper, which is a kept caller: the request passes
// Request.Verify and KeptMayAnswer and the kept password answers it without a
// dialog. The same goes for a pacman or pacman.conf of the user's own, which
// sudo then runs as root, and for a program the helper starts that is sudo
// itself (Git = /usr/bin/sudo, with GitFlags). So the Driver scans these
// files when a step that gets the askpass starts, with the PATH scan, and
// turns the kept password off for the run when one of them sets any of those
// keys to something but the system's own default for that key. Like the PATH
// scan it sees the files as they are when the step starts, not a file planted
// mid-run. It is a heuristic over text, not a Lua parser: a hostile init.lua
// can spell a key in a way no pattern sees, so it narrows the plants a build
// script is likely to make, it does not close them (docs/design/update-privilege.md).

// ConfigShadows returns the files of the user's paru and yay config that
// name a program, command or config of their own for what the update runs
// as root or hands root's sudo, for a child started with env and extra (as
// ChildPATH). A file that exists but can't be read counts too. Each Shadow
// is one file, its Note the key (or the reason).
func ConfigShadows(env, extra []string) []Shadow {
	get := childEnv(env, extra)
	cfg := get("XDG_CONFIG_HOME")
	if !filepath.IsAbs(cfg) {
		home := get("HOME")
		if !filepath.IsAbs(home) {
			return nil
		}
		cfg = filepath.Join(home, ".config")
	}
	paru := get("PARU_CONF")
	if paru == "" {
		paru = filepath.Join(cfg, "paru", "paru.conf")
	}
	var out []Shadow
	scan := func(path string, sp spec) {
		if note := configRisk(path, sp); note != "" {
			out = append(out, Shadow{Path: path, Note: note})
		}
	}
	scan(paru, paruSpec)
	scan(filepath.Join(cfg, "yay", "config.json"), yayJSONSpec)
	// yay's init.lua, and the modules it require()s (<config dir>/name.lua,
	// <config dir>/name/init.lua, hooks/x.lua): every Lua file one or two
	// levels down is as good as init.lua.
	yay := filepath.Join(cfg, "yay")
	lua := map[string]bool{filepath.Join(yay, "init.lua"): true}
	for _, pat := range []string{"*.lua", "*/*.lua", "*/*/init.lua"} {
		files, _ := filepath.Glob(filepath.Join(yay, pat))
		for _, f := range files {
			if len(lua) < maxLuaFiles {
				lua[f] = true
			}
		}
	}
	names := make([]string, 0, len(lua))
	for f := range lua {
		names = append(names, f)
	}
	sort.Strings(names)
	for _, f := range names {
		scan(f, yayLuaSpec)
	}
	return out
}

// childEnv looks a name up as exec would: the last NAME= of env (nil: our
// own environment) then extra.
func childEnv(env, extra []string) func(string) string {
	if env == nil {
		env = os.Environ()
	}
	return func(name string) string {
		v := ""
		for _, list := range [][]string{env, extra} {
			for _, kv := range list {
				if s, ok := strings.CutPrefix(kv, name+"="); ok {
					v = s
				}
			}
		}
		return v
	}
}

// spec is what to look for in one kind of config file.
type spec struct {
	keys    *regexp.Regexp // a line that sets a key: (key, value)
	comment string         // a line starting with it is a comment
	code    *regexp.Regexp // Lua that can start a program (nil: none)
}

var (
	paruSpec = spec{
		comment: "#",
		keys:    regexp.MustCompile(`^\s*(Sudo|SudoFlags|SudoLoop|Pacman|PacmanConf|Makepkg|Git|Gpg|Pkgctl|Bat|PreBuildCommand|Include)\s*=\s*(.*)$`),
	}
	yayJSONSpec = spec{
		keys: regexp.MustCompile(`"(sudobin|sudoflags|pacmanbin|pacmanconf|makepkgbin|gitbin|gpgbin)"\s*:\s*("[^"]*"|[^,}\s]*)`),
	}
	// yay 13 configures in Lua with snake_case names (yay.opt.sudo_bin); the
	// syntax isn't parsed: a line that names one of the keys counts, in any
	// of the forms Lua has for a table field.
	yayLuaSpec = spec{
		comment: "--",
		keys:    regexp.MustCompile(`(?i)["']?\b(sudo_?bin|sudo_?flags|pacman_?bin|pacman_?conf|makepkg_?bin|git_?bin|gpg_?bin)\b["']?\]?\s*(?:=|:)\s*(.*)$`),
		code:    regexp.MustCompile(`\b(os\.execute|io\.popen|package\.loadlib|loadlib)\b`),
	}

	// What each key may say and still be the system's own, by key with case
	// and underscores dropped ("" is always the default). A program is its
	// bare name or its /usr/bin path; sudo's flags are askpass's.
	// PreBuildCommand and anything not listed has no system value.
	keyDefaults = map[string][]string{
		"sudo": {"sudo", sysbin.Sudo}, "sudobin": {"sudo", sysbin.Sudo},
		"sudoflags": {"-A", "--askpass"},
		"sudoloop":  {"-v", "--validate"},
		"pacman":    {"pacman", "/usr/bin/pacman"}, "pacmanbin": {"pacman", "/usr/bin/pacman"},
		"pacmanconf": {"/etc/pacman.conf", "pacman-conf", "/usr/bin/pacman-conf"},
		"makepkg":    {"makepkg", "/usr/bin/makepkg"}, "makepkgbin": {"makepkg", "/usr/bin/makepkg"},
		"git": {"git", "/usr/bin/git"}, "gitbin": {"git", "/usr/bin/git"},
		"gpg": {"gpg", "/usr/bin/gpg"}, "gpgbin": {"gpg", "/usr/bin/gpg"},
		"pkgctl": {"pkgctl", "/usr/bin/pkgctl"},
		"bat":    {"bat", "/usr/bin/bat"},
	}
)

// maxLuaFiles caps how many Lua files of yay's config folder are read.
const maxLuaFiles = 64

const maxConfigScan = 1 << 20

// configRisk reads path and returns why it is a risk ("" when it is not
// there or sets nothing of the kind).
func configRisk(path string, sp spec) string {
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		return "can't be read"
	}
	if !fi.Mode().IsRegular() {
		return "isn't a regular file"
	}
	f, err := os.Open(path)
	if err != nil {
		return "can't be read"
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxConfigScan+1))
	if err != nil || len(b) > maxConfigScan {
		return "can't be read"
	}
	for _, line := range strings.Split(string(b), "\n") {
		if sp.comment != "" && strings.HasPrefix(strings.TrimSpace(line), sp.comment) {
			continue
		}
		if sp.code != nil {
			if m := sp.code.FindString(line); m != "" {
				return "runs a program (" + m + ")"
			}
		}
		for _, m := range sp.keys.FindAllStringSubmatch(line, -1) { // json may be on one line
			key, val := m[1], cleanValue(m[2])
			if key == "Include" {
				return "sets Include"
			}
			if val != "" && !slices.Contains(keyDefaults[normKey(key)], val) {
				return "sets " + key
			}
		}
	}
	return ""
}

// normKey is a config key as keyDefaults names it: lower case, without the
// underscores of yay's Lua names.
func normKey(key string) string {
	return strings.ReplaceAll(strings.ToLower(key), "_", "")
}

// cleanValue strips a trailing comment, a comma and the quotes from a
// config value.
func cleanValue(v string) string {
	for _, c := range []string{" #", " --"} {
		if i := strings.Index(v, c); i >= 0 {
			v = v[:i]
		}
	}
	v = strings.TrimSpace(v)
	v = strings.TrimRight(v, ",;")
	v = strings.TrimSpace(v)
	return strings.Trim(v, `"'`)
}
