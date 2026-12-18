# Configuration and State

archmaid has almost no configuration file. What there is:

## Command line (TUI)

```
archmaid [-fc | --full-cleanup] [--dryrun] [--downloads <folder>] | --health-report | --version
```

| Flag | Meaning |
| --- | --- |
| `-fc`, `--full-cleanup` | Open Full Cleanup straight away: its confirm comes first and nothing runs before you say yes; No returns to the menu. `-fc` is one token, not two short flags. |
| `--dryrun` | Log what each step would run instead of running it. No sudo, nothing changed. See [Getting Started](Getting-Started#1-try-a-dry-run-first). |
| `--downloads <folder>` (or `--downloads=<folder>`) | The folder "Delete old downloads" cleans. |
| `--health-report` | Run the [System health](GUI-Tour#system-health) checks, write [`health.json`](#health-json) and exit 0. No terminal UI, no terminal needed, nothing changed but that file. The updates timer runs it; you rarely need to. |
| `--version` | Print the build and exit 0, reading and writing nothing. |
| `-h`, `--help` | Show the usage and exit. |

`archmaid --version` prints the build: `archmaid 1.0.0` on a release, `archmaid 1.0.0 + 3 commits (6ba8744)` past one, `0.8.1 beta` for the old betas, with ` · modified` added when the tree had changes (`archmaid rN.sha` when the build had no tag to describe from). The GUI shows the same under Settings, About.

The GUI takes `--confirm fullcleanup` (opens on Full Cleanup's confirm; the widget uses it).

## GUI settings

The Settings page keeps these in `~/.config/archmaid/gui.json` (mode 0600):

- **Dry run** (`dry_run`): show what each action would do and change nothing.
- **Downloads folder** (`downloads`): a full path (starting with `/`), or empty for the default.
- **Glass look** (`glass`) and **Blur behind window** (`blur`: `auto`, `on` or `off`; anything else counts as `auto`). See [GUI Tour](GUI-Tour#glass-look).

The downloads folder is the first existing of: `--downloads` / the GUI setting, `$ARCHMAID_DOWNLOADS`, `XDG_DOWNLOAD_DIR` from `~/.config/user-dirs.dirs`, `~/Downloads`, `~/Download`.

## Updaters

The updaters that run after the system update are chosen in the TUI's Updaters screen and the GUI's Settings, and saved to `~/.config/archmaid/updaters.json` (mode 0600; `$XDG_CONFIG_HOME` is honoured). The file is optional. Its keys (`aur_helper`, `disabled`, `enabled`, `git_repos`, `custom`) and an example are on the [Updaters](Updaters#updatersjson) page.

## Environment

- **`NO_COLOR`** (set and not empty) turns off the colour archmaid asks the update tools for in the run output (yay or paru, the pacman they run, the root helper's pacman). Logs and state files are always plain text.
- **`ARCHMAID_DOWNLOADS`**: the downloads folder (see above).
- **`TERMINAL`**: used by the [widget](DMS-Widget) to start the TUI.

## The state folder: `~/.local/state/archmaid/`

Private (folders 0700, files 0600). Nothing here needs root.

| Path | What it is |
| --- | --- |
| `<YYYYMMDD-HHMM>/` | One folder per real run (a second run in the same minute gets a `-NN` suffix). Files per category: `update.log` (the system update and the updaters; folders from before 1.1.0 hold `topgrade.log` instead, which the Logs list as "Topgrade (old runs)"), `orphans.log`, `cleanup.log`, `audit.log`, plus check logs from the discovery actions. |
| `dryrun/` | The one reused folder every dry run logs to. |
| `last-run.json` | How the last real action ended. One record, overwritten each run. |
| `aur-maintainers.json` | The AUR snapshot (maintainers and co-maintainers) the next audit compares against. |
| `audit-state.json` | The high AUR findings you haven't accepted yet. |
| `updates-cache.json` | Pending update counts and the list of packages, written by the [timer](DMS-Widget#the-timer). |
| `health.json` | The result of the last System health run, for the [widget](DMS-Widget#the-health-row). Written by `archmaid --health-report` and by the GUI. |
| `aur-reviewed.json` | The commit of each AUR package you last reviewed on the [[Packages]] page (package base to commit). Written after a successful install; the next review's "Changes" diff starts from it. Delete it and every AUR package is reviewed in full again. |

### Run logs and the five kept runs

Ordinary steps log only their failures. The update and the updaters, the AUR audit and the steps that remove or overwrite something (orphans, cache and temp wipes, services, downloads, repair) log their outcome even on success. The **newest 5 run folders are kept**; the oldest goes when a real run writes its first entry, never at startup, and never because of a dry run. Read logs with View log in the TUI or the Logs page in the GUI. Logs are sanitised: terminal escapes from foreign output are stripped.

### `last-run.json`

```json
{"v":1,"action":"fullcleanup","started":"...","finished":"...",
 "outcome":"ok","steps_failed":0,"steps_skipped":0,"steps_refused":0,"dry_run":false,
 "summary":{"upgraded":47,"aur":6,"freed_bytes":3328599654,"attention":["Restart recommended"]}}
```

- `action` is the menu id: `fullcleanup`, `clearcaches`, `repair`, `downloads`, `update`, `services`, `auraudit` (older records may say `topgrade`, which is the same action as `update`, or `usercache` or `wipecache`).
- `outcome`: `ok`, `failed`, `incomplete` (steps never ran because root was refused), `aborted`, or `nothing-found` (the action looked and found nothing to do). A run in which nothing ran (a declined confirm, a cancelled password) leaves the file as it was, so it always describes the last run that did something; a file written before 0.7.0-beta may still say `cancelled`.
- `summary` is the [run summary](Run-Summary) reduced to its headline numbers (a Packages run has `installed` and `removed`, counts of packages, in place of `upgraded`); it is absent when the run had nothing to report. A dry run writes `dryrun/last-run.json` instead and never touches this file.

### `updates-cache.json`

```json
{"v":3,"count":10,"repo":9,"aur":1,"aur_held":2,"checked":"...",
 "packages":[
  {"name":"linux-cachyos","from":"7.3.1-1","to":"7.3.2-1","src":"repo"},
  {"name":"spotify","from":"1.2.74-1","to":"1.2.76-1","src":"aur","held":true,"age":"1d9h"}]}
```

- `count` is the repo updates plus the AUR updates past the cooldown; `repo`, `aur` and `aur_held` are the separate counts. `aur` and `aur_held` are `null` when yay is missing or its check failed. The counts are unchanged from v2.
- `packages` (new in v3) lists the pending updates for the widget's [update list](DMS-Widget#the-update-list): `name`, `from`, `to` and `src` (`repo` or `aur`); an AUR entry also has `held` and, when readable, `age`. At most 200 are listed; the rest are still in the counts.
- Only names and versions that pass a strict allow-list (plain package characters, a length cap) are listed. Anything else is left out of the list but still counted.
- If the list can't be built, the counts are still written, without `packages`. The widget still reads v1 and v2 files; they just have no list.

### The AUR snapshot

`aur-maintainers.json` is what makes the audit notice a takeover: it compares the AUR's current maintainers with the ones your previous audit saved. Leave it alone. A corrupt snapshot is flagged as a high finding, not treated as a first audit, and if you delete it the next audit only records a new baseline, so a takeover that happened in between would pass without a warning.

## The AUR cache and the staging folder

| Path | What it is |
| --- | --- |
| `~/.cache/archmaid/aur/<package base>/` | The Packages page's AUR work, as you (0700): the package's git repository, and `out/` with the built packages. Fetched even in a dry run. Safe to delete; the next install fetches again (the review then has no earlier commit to compare with unless `aur-reviewed.json` still has it). |
| `/var/cache/archmaid/staging/run-*` | Root only (0700). `pkg-install-local` copies the built packages here to install them and removes the folder when it ends, whatever happened. Only a killed run leaves one; the next run removes it. |

## `health.json`

`~/.local/state/archmaid/health.json` (0600, replaced atomically) is what the widget's Health row reads: `{"v":1,"at":…,"attention":N,"checks":[{"id","title","state","detail"}]}`, at most 16 checks, with the text cleaned and capped. `attention` is the number of checks in state "look" (unknown and ignored never count). It is written by `archmaid --health-report` (which the [updates timer](DMS-Widget#the-timer) runs after every check) and by the GUI after each of its own health runs, so the widget and the window agree. Delete it and the widget says "Not checked yet" until the next run.

## The System health ignore list

`~/.local/state/archmaid/health-ignore.json` (0600) lists what you chose to ignore in System health, one key per thing (such as `unit:bluetooth.service` or `restart:7.3.4-1-cachyos`) with when you ignored it. Undo in the sheet removes a key; deleting the file un-ignores everything.

## The news cache

`~/.cache/archmaid/arch-news.xml` (folder 0700, file 0600) is the last Arch news feed the System health check fetched. It is fetched again when it is more than 3 hours old. Deleting it is harmless.

## Cleaning up

Run folders, `dryrun/` and the cache files are safe to delete; archmaid recreates what it needs.
