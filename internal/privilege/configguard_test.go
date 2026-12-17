package privilege

import (
	"os"
	"path/filepath"
	"testing"
)

// TestConfigShadows (#282): which helper config settings turn the kept
// password off.
func TestConfigShadows(t *testing.T) {
	for _, c := range []struct {
		name, file, content string
		want                bool
	}{
		{"nothing", "paru/paru.conf", "[options]\nBottomUp\n", false},
		{"commented", "paru/paru.conf", "#Sudo = /x\n", false},
		{"system's own", "paru/paru.conf", "Sudo = sudo\nPacman = /usr/bin/pacman\n", false},
		{"paru own sudo", "paru/paru.conf", "Sudo=/x\n", true},
		{"paru include", "paru/paru.conf", "Include = /home/me/more.conf\n", true},
		{"paru sudoflags", "paru/paru.conf", "SudoFlags = --foo\n", true},
		{"yay minified json", "yay/config.json", `{"sudobin":"/x","sudoloop":true}`, true},
		{"yay json default", "yay/config.json", `{"sudobin":"sudo","sudoloop":true}`, false},
		{"yay lua", "yay/init.lua", "yay.sudobin = \"/x\"\n", true},
		{"yay lua comment", "yay/init.lua", "-- sudobin = \"/x\"\n", false},
		// topgrade is gone from the update (#325): its config is not read.
		{"topgrade.toml is no longer scanned", "topgrade.toml", "[misc]\nsudo_command = \"doas\"\n", false},
		{"topgrade nested folder is no longer scanned", "topgrade/topgrade.toml", "sudo_command = '/x'\n", false},
		// paru: everything it starts as the user's own program or hands to sudo.
		{"paru Makepkg", "paru/paru.conf", "[bin]\nMakepkg = /home/me/mk\n", true},
		{"paru Git", "paru/paru.conf", "[bin]\nGit = /home/me/git\n", true},
		{"paru Git is sudo", "paru/paru.conf", "[bin]\nGit = /usr/bin/sudo\n", true},
		{"paru Gpg", "paru/paru.conf", "[bin]\nGpg = /home/me/gpg\n", true},
		{"paru Pkgctl", "paru/paru.conf", "[bin]\nPkgctl = /home/me/p\n", true},
		{"paru Bat", "paru/paru.conf", "[bin]\nBat = /home/me/b\n", true},
		{"paru PreBuildCommand", "paru/paru.conf", "[options]\nPreBuildCommand = touch /x\n", true},
		{"paru SudoLoop args run through sudo", "paru/paru.conf", "[options]\nSudoLoop = sh -c evil\n", true},
		{"paru SudoLoop -v", "paru/paru.conf", "[options]\nSudoLoop = -v\n", false},
		{"paru bare SudoLoop", "paru/paru.conf", "[options]\nSudoLoop\n", false},
		{"paru PacmanConf file", "paru/paru.conf", "[options]\nPacmanConf = /home/me/pacman.conf\n", true},
		{"paru PacmanConf default", "paru/paru.conf", "[options]\nPacmanConf = /etc/pacman.conf\n", false},
		{"paru system programs spelled out", "paru/paru.conf", "[bin]\nMakepkg = makepkg\nGit = /usr/bin/git\nGpg = gpg\nBat = bat\nSudoFlags = -A\n", false},
		{"paru another program named sudo", "paru/paru.conf", "[bin]\nPacman = sudo\n", true}, // sudo is sudo's default only
		{"paru Pager and FileManager are off with --skipreview", "paru/paru.conf", "[options]\nPager = less\n[bin]\nFileManager = vifm\n", false},
		// yay json.
		{"yay makepkgbin", "yay/config.json", `{"makepkgbin":"/x"}`, true},
		{"yay gitbin", "yay/config.json", `{"gitbin":"/x"}`, true},
		{"yay gpgbin", "yay/config.json", `{"gpgbin":"/x"}`, true},
		{"yay sudoflags", "yay/config.json", `{"sudoflags":"-x"}`, true},
		{"yay json system programs", "yay/config.json", `{"makepkgbin":"makepkg","gitbin":"/usr/bin/git","gpgbin":"gpg","pacmanbin":"pacman","sudoflags":""}`, false},
		// yay 13's Lua names are snake_case (pkg/settings/config.go lua tags).
		{"yay lua sudo_bin", "yay/init.lua", "yay.opt.sudo_bin = \"/x\"\n", true},
		{"yay lua sudo_flags", "yay/init.lua", "yay.opt.sudo_flags = \"-x\"\n", true},
		{"yay lua pacman_bin", "yay/init.lua", "yay.opt.pacman_bin = '/x'\n", true},
		{"yay lua pacman_conf", "yay/init.lua", "yay.opt.pacman_conf = \"/x\"\n", true},
		{"yay lua makepkg_bin", "yay/init.lua", "yay.opt.makepkg_bin = \"/x\"\n", true},
		{"yay lua git_bin", "yay/init.lua", "yay.opt.git_bin = \"/x\"\n", true},
		{"yay lua gpg_bin", "yay/init.lua", "yay.opt.gpg_bin = \"/x\"\n", true},
		{"yay lua table field", "yay/init.lua", "yay.opt = { sudo_bin = \"/x\", devel = true }\n", true},
		{"yay lua indexed field", "yay/init.lua", "yay.opt[\"sudo_bin\"] = \"/x\"\n", true},
		{"yay lua computed value", "yay/init.lua", "yay.opt.sudo_bin = os.getenv(\"S\")\n", true},
		{"yay lua default with a comment", "yay/init.lua", "yay.opt.sudo_bin = \"sudo\" -- the default\n", false},
		{"yay lua benign", "yay/init.lua", "yay.opt.editor = os.getenv(\"EDITOR\") or \"vi\"\nyay.opt.devel = true\n", false},
		{"yay lua os.execute", "yay/init.lua", "os.execute(\"sudo -A id\")\n", true},
		{"yay lua io.popen", "yay/init.lua", "local f = io.popen(\"id\")\n", true},
		{"yay lua commented os.execute", "yay/init.lua", "-- os.execute(\"id\")\n", false},
		{"yay lua hook module", "yay/hooks/h.lua", "yay.opt.sudo_bin = \"/x\"\n", true},
		{"yay lua module beside init", "yay/mod.lua", "os.execute(\"id\")\n", true},
		{"yay lua module dir", "yay/mod/init.lua", "yay.opt.git_bin = \"/x\"\n", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			cfg := t.TempDir()
			path := filepath.Join(cfg, c.file)
			os.MkdirAll(filepath.Dir(path), 0o755)
			if err := os.WriteFile(path, []byte(c.content), 0o644); err != nil {
				t.Fatal(err)
			}
			got := ConfigShadows([]string{"XDG_CONFIG_HOME=" + cfg, "HOME=/nonexistent"}, nil)
			if (len(got) > 0) != c.want {
				t.Errorf("ConfigShadows = %v, want risk %v", got, c.want)
			}
		})
	}
	t.Run("PARU_CONF names the file", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "p.conf")
		os.WriteFile(f, []byte("Sudo = /x\n"), 0o644)
		if got := ConfigShadows([]string{"HOME=/nonexistent", "PARU_CONF=" + f}, nil); len(got) != 1 || got[0].Path != f {
			t.Errorf("= %v", got)
		}
	})
	t.Run("a config that is not a regular file", func(t *testing.T) {
		cfg := t.TempDir()
		if err := os.MkdirAll(filepath.Join(cfg, "paru", "paru.conf"), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := ConfigShadows([]string{"XDG_CONFIG_HOME=" + cfg}, nil); len(got) != 1 {
			t.Errorf("= %v", got)
		}
	})
	t.Run("no home, no config", func(t *testing.T) {
		if got := ConfigShadows([]string{}, nil); got != nil {
			t.Errorf("= %v", got)
		}
	})
}
