# Run Summary

When a real run that changed something ends, archmaid shows what it did. The TUI draws a block on its summary screen; the GUI opens the finished Run page with a hero card and two panels; the [DMS Widget](DMS-Widget) shows one line of it. A dry run, and an action with nothing to report, keep the plain outcome line.

![The GUI's run summary](images/run-summary.png)

## Where the numbers come from

- **Packages**: the `[ALPM] upgraded/installed/removed` lines of `/var/log/pacman.log` written since the run started, folded to each package's net change. Any other pacman run at the same time (a second terminal, a scheduled update) writes to the same log and counts too. AUR packages are the foreign ones (`pacman -Qqm`).
- **Orphans removed**: the confirmed orphan list of the run, not the log.
- **Space freed**: the size of each cleaning step's folder, measured as you before and after the step. A folder you can't read, or a measurement that ran out of time, shows **unknown**, never a guess; the total then reads "at least".
- **Cache still holds**: a read-only `paccache -dk0` at the end.

## What it shows

**Packages**: "47 upgraded (6 AUR)" with the first few names, and Installed, Removed and Downgraded lines when not zero.

**Freed**: the total, then a row per cleaning step that ran:

| Row | Step |
| --- | --- |
| Package cache (keeps 3) | Full Cleanup's trim |
| Entire package cache | Clear caches, package cache row |
| Uninstalled packages' cache | the `pacman -Sc` half of the AUR cache step |
| AUR build cache | `yay -Sc` |
| Journal vacuum | logs older than 2 weeks |
| Temp files | `systemd-tmpfiles --clean` |
| User cache | Clear caches, `~/.cache` row |

A step that ran and found nothing shows 0 (dimmed in the TUI).

**Cache line**: "Package cache still holds 4.2 GiB (312 packages). "Clear caches" in the menu frees it." or "The package cache is empty."

**Needs your attention** (or "Nothing needs your attention" / the GUI's "ALL QUIET"):

- **Restart recommended**: the running kernel was replaced (its modules folder is gone), or `systemd`, `mesa` or the NVIDIA driver packages were upgraded in this run.
- **New `.pacnew` / `.pacsave` files** from the pacman log. In the GUI each has a "Copy pacdiff command" button that copies `sudo pacdiff`; nothing in the summary runs a command.
- **A high AUR audit finding**, plus an "Audit" line when the audit found anything, with the flagged packages.

## The TUI block

```
Summary  ·  took 14 m 52 s  ·  9 steps: 8 done, 1 skipped, 0 failed
────────────────────────────────────────────────────────────────────
Packages    47 upgraded (6 AUR)
            linux-cachyos, systemd, nvidia-utils, mesa +43 more
Installed   3 · lib32-vulkan-icd-loader, zenity, ...
Freed       3.1 GiB
            Package cache (keeps 3)            1.83 GiB
            ...
            Package cache still holds 4.2 GiB (312 packages).
            "Clear caches" in the menu frees it.

Needs your attention
⚠ Restart recommended: linux-cachyos, systemd upgraded (running ...)
Audit       2 findings (1 high): evil-bin, meh
```

(The values are an example.) It wraps and trims to the terminal's width.

## The outcome line

Below the block, a clean run says what the action did: "Caches cleared", "Broken packages repaired", "Old downloads deleted", "Unused services disabled", "AUR audit finished"; Full Cleanup and Update system keep their own wording. A run can instead end as **failed** (a step failed), **incomplete** (nothing failed, but steps never ran because root was refused), **aborted** (stopped part-way) or **cancelled** (nothing ran).

## The widget line

The same numbers are saved in `last-run.json` as a `summary` (upgraded, AUR count, bytes freed, short attention items). The widget's LAST RUN shows "47 upgraded · 3.1 GiB freed" and, only when something needs you, a warning line such as "⚠ Restart recommended · 1 new .pacnew". An older file without `summary` shows neither line. See [DMS Widget](DMS-Widget) and [Configuration and State](Configuration-and-State).

## Not shown

AUR updates held back by a 72 h yay cooldown (if you set one up in yay) are not in the summary: there is no reliable source after the run. The widget's UPDATES section shows the held count from its timer.
