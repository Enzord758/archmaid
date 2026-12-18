# Packages

The **Packages** page of `archmaid-gui` searches the repositories and the AUR, and installs or removes packages from a confirm sheet. It is GUI-only: the TUI has no package page.

The screenshots come from a demo build with a stub backend and made-up data: they show the layout, not a real machine. For the page-by-page tour of the rest of the window, see [[GUI-Tour]]; for how root is reached and what the helper may do, see [[Security-Model]].

![The Packages page: search results in two groups and the details of the selected package](images/packages-search.png)

## Search

Type a name or a word from the description in the box.

- **The repositories answer as you type.** archmaid reads pacman's own package databases (`/var/lib/pacman/sync` and the repos of your `pacman.conf`, in its order), so CachyOS and local mirrors work like the Arch repos. A name that is in two repos belongs to the first, as pacman does. Results are ranked: exact name, name prefix, name contains, a package that provides the name, then the description. The page shows up to 50.
- **The AUR is asked after a short pause.** Only a term of at least 2 characters is sent to `aur.archlinux.org`, and only after you stop typing; a newer term cancels the request still running. Up to 40 AUR packages are shown. If the AUR can't be reached, "AUR unreachable" appears in the AUR group with **Try again**, and the repository results stay.
- **Two groups.** Repositories first, then AUR. An AUR package whose name exists in a repository is left out of the AUR group: the repository wins. Each row has the repo as a neutral tag (`extra`, `cachyos-v3` and a local mirror are all just names) and a `+` to add it to the list. A package you already have shows an `installed` tag.
- **Nothing typed** shows "Recently installed": the packages you installed lately, from pacman's own records.

The page never refreshes the package lists (no `pacman -Sy`). It tells you how old they are on the confirm sheet ("Package lists are 3 h old"); a system update refreshes them. A list older than a week is shown as a warning.

The page does re-read pacman's database (what is installed, and the details of the selected package) after every run it starts, after an Update system or Full Cleanup, and whenever the page is shown. A package that pacman installed or removed outside archmaid therefore appears without a restart.

## Details

Click a package to see its details on the right. Below 760 px the page is a drill-in instead: the list first, the details after a click, with a back button.

- Repo, version, download and installed size, licence, and for an installed package why it is installed (explicitly or as a dependency) and what requires it. The package's web address is shown as text.
- **Dependencies** (with `installed` or `pulled in` per dependency; a dependency counts as installed when an installed package provides it, whether by name or as a provide such as `libcap.so` or `sh`) and **Optional dependencies**. Optional ones are never installed for you.
- **For an AUR package**: maintainer (or "orphaned"), votes, the date it was last modified and whether it is flagged out of date. This comes from one extra AUR request when you select it ("Loading the AUR details...").

Every text from the repos and the AUR is cleaned of control characters before it is shown.

## Installing

**Install** on the details goes straight to the confirm sheet. **Add to list** (the round `+` in a row works too) gathers packages first. The **Install list** at the bottom of the page shows the names; the badge on the sidebar's Packages entry counts them. At most 32 names go in one run.

A list is either installs or removals, never both: "Installs only. Removals are a separate run." The same goes for AUR and repository packages, which can't share a list. When a package can't join for one of these reasons, the notice carries **Clear the list and add this**: one click empties the list and adds the package. **Review and install** opens the sheet.

![The confirm sheet for a repository install](images/packages-sheet-repo.png)

### The confirm sheet

It is the same kind of sheet as Full Cleanup's gate, and **Cancel is the default**.

- **Will be installed** lists the whole transaction, not only what you picked: the packages, their dependencies that are missing (tagged `dependency`), each with its repo, plus the download size and what it takes on disk. archmaid asks pacman (`-Sp`) for this, as you, without root.
- **Before you start** says what will happen: it runs as root after you authorise it and can't be stopped once started, how many password prompts to expect (none in a dry run), how old the package lists are, and any warnings (a plan above 30 packages, for instance).
- **Install** asks for your password in polkit's dialog, **every run** (a dry run asks none). One authorisation covers the whole list.

archmaid does not run `pacman -Sy`, `--overwrite` or `-dd`, and it never installs a group or a provider by name: each name must exist in a repository exactly as typed.

### What blocks an install

archmaid refuses before the sheet shows, so you never confirm something that would be refused later.

- **Updates are pending.** Arch doesn't support installing on a partly updated system. When your last updates check found repository updates (the page reads the same file as the widget; it counts for 24 hours), the page shows **"N updates are waiting"** with **Update system first**, and Install is disabled. The button starts **Update system**, the usual gate and Run page. When that run ends, the page re-reads the check and Install is enabled again; the install list is kept. AUR-only updates don't block. The helper also checks `pacman -Qu` itself, so a stale or missing cache doesn't let it through: the sheet then says "Update the system first".
- **A conflict or replacement.** A package that replaces or conflicts with an installed one (`gvim` replacing `vim`) is refused with the names, for example "remove vim first, then install gvim.": remove the old package first, then install the new one, as two runs. An item that would be an upgrade of an installed package also counts as an update.
- **Not found.** The name isn't in a repository.
- **pacman is busy.** Another package operation or pacman itself is running; try again when it is done.
- **The list changed.** Between your confirm and the root step the plan was recomputed and came out different (a repo was synced, say). Nothing was installed. The page shows the new plan: **Review again**.

![The page blocks an install while updates are waiting](images/packages-update-first.png)

## Removing

In the **Installed** view (below), the `-` on a row adds the package to the **removal list**; **Review and remove** opens the sheet.

- **`pacman -Rs` by default**: the package and the dependencies nothing else needs. The sheet lists everything that goes. A box, **Also delete config files**, makes it `-Rns` (the plan is read with `-Rs`, because pacman refuses `-Rns` together with `--print`; the run itself uses `-Rns`). archmaid never uses `-Rc` or `-Rdd`.
- **Protected packages are never removed**, neither as a target nor through the cascade: `base`, `filesystem`, `glibc`, `bash`, `coreutils`, `util-linux`, `systemd`, `pacman`, `archlinux-keyring`, `sudo`, `polkit`, the kernels (the running one and every installed one), `mkinitcpio`, `dracut`, the bootloaders, what `base` depends on, and anything named `archmaid*`. Their rows are greyed out with the reason "System-critical: archmaid does not remove it." The list comes from the helper (`plan-protected`, read-only, no password), so it is the one the removal itself enforces; a built-in list is only the fallback. The targets are checked against it before pacman is asked about the cascade. If the cascade of something else would reach one, the whole removal is refused and names it.
- **Still needed**: pacman itself would refuse, so the sheet does too, and says which package needs it ("X is still needed by Y.").
- **Orphans aren't removed here.** Full Cleanup removes them (see [[Actions]]); their row says so.
- Removals are never blocked by pending updates.
- The password is asked every run, as for an install (except in a dry run).

## AUR packages

The AUR holds packages that anybody can upload. **"Not reviewed by Arch"** means exactly that: nobody at Arch has checked a PKGBUILD there, and what you install can run anything. archmaid therefore makes you read it first, and splits the work so that nothing untrusted runs as root until you have said yes.

1. **Fetch.** archmaid clones the package's git repository from `aur.archlinux.org` into `~/.cache/archmaid/aur/<package base>` as you, with no git configuration and no hooks. Nothing sources the PKGBUILD in this step.
2. **Review (the sheet).** You see the repository's files as plain text: the **PKGBUILD**, `.install` scripts, patches and so on, with the `.SRCINFO` facts (sources, checksums). For an update, **Changes** shows the diff against the commit you reviewed last time, so you read only what is new. The first time, everything is new.
3. **Hints.** Under the files, archmaid lists things worth a look. They are help for the eye, not a verdict: an empty list is not a clean bill of health.
   - a source that is a moving head (`git+...` without a fixed commit) or has no checksum (`SKIP`), or isn't https;
   - a source host that is a bare IP address, or isn't the project's own or a well-known one;
   - an `.install` script: it **runs as root** when the package is installed;
   - a symlink or a binary in the repository;
   - a PKGBUILD that downloads something and pipes it to a shell, calls `sudo`, or decodes base64.
4. **The maintainer audit.** The same audit as Full Cleanup's runs while the review is fetched, now also over the packages you are about to install and their AUR dependencies. A package whose maintainer changed, that was adopted, or that gained a co-maintainer is a **high finding** and is listed under "Audit findings".
5. **The boxes.** **Install** stays disabled until you tick **"I read the PKGBUILD. I understand this runs the package author's code as root."** When there is a high finding, a second box, **"I've read the findings and accept them"**, must be ticked too. Accepting saves the audit snapshot, as it does in Full Cleanup's gate; that stays even if the build later fails.
6. **Build.** As you, in the package's folder under `~/.cache/archmaid/aur`: `makepkg --clean --cleanbuild`, with your `makepkg.conf`. Never as root, never with `-s` or `-i`, never with the options that skip checksums or dependency checks. `makepkg` downloads the sources the PKGBUILD names; that is why you reviewed them first. The built packages end up in `.../<package base>/out/`.
7. **Install, as root.** The built files go through the helper's `pkg-install-local`: it copies them once into a root-only staging folder (`/var/cache/archmaid/staging`), checks that what it copied is what archmaid hashed after the build, lets pacman read the copy, and runs `pacman -U` on the staged copy only. See [[Security-Model]]. The folder it copies from must be yours and not writable by group or others: a home directory or `~/.cache` with mode 0775 is refused as "writable by group or others".

![The AUR sheet: the plan, the notes and the PKGBUILD review](images/packages-sheet-aur.png)

**Two root steps, one or two passwords.** The repository dependencies of an AUR package (including what it needs only to build) are installed first, as dependencies, with their own plan. The AUR packages follow in a second root step. The sheet says so up front. When the GUI keeps the password for the run, it says "You're asked for your password once", because the second step is answered with the kept password (see [[Security-Model]]); when it can't keep it, "up to twice". When no repo dependency is missing there is one step and one prompt, and in a dry run none. AUR packages that depend on each other are built in order and installed together; an AUR package that needs another only to *build* is refused.

**A failed step stops the run.** Every later step is skipped, never started: a failed fetch or pin cannot lead to a build, and a failed build cannot lead to an install. The run ends as failed.

**Remembered.** Only after a successful install, in the step "Recording what you reviewed", archmaid remembers the commit you reviewed in `~/.local/state/archmaid/aur-reviewed.json` (see [[Configuration-and-State]]); that is what "Changes" compares against next time.

**What it can't do.** archmaid can't tell a good package from a bad one. A package is unsigned, installs files anywhere and may run a script as root. The review, the audit and your tick are the protection. If you doubt a package, don't install it.

## The Installed view

Press **Installed** above the search box. Each tab keeps its own selection: the details pane shows the package you last picked in that tab, or "Pick a package" if you haven't picked one there yet.

![The Installed view with its four tabs](images/packages-installed.png)

- **Explicit**, **Dependencies**, **Orphans** and **Foreign** (installed from no repository: the AUR and local builds), each with a count. A filter narrows the list; at most 150 rows are shown, with a note to filter when there are more.
- Each row: name, version, size, repo tag, `update` when the repos have a newer version, `foreign`. The `-` adds it to the removal list; protected and orphan rows are greyed with the reason (protected: "System-critical: archmaid does not remove it.").
- Orphans and updates here follow pacman's own rules (`-Qdt`, `-Qm`, `-Qu`); the helper makes the final call.

## After the run

The Run page shows the transaction as pacman prints it, then a short summary: "Packages installed" or "Packages removed", with the counts and the size change ("uses 12.4 MiB more" or "frees 3.1 MiB"), read from `pacman.log` like any run summary: see [[Run-Summary]]. A dry run and a run that failed before changing anything have no summary.

![The finished run's summary](images/packages-summary.png)

The run is logged with the other runs (see [[Configuration-and-State]]), and its `last-run.json` carries `summary.installed` and `summary.removed`.

A Packages run stops at its first failed step; the steps after it show as Skipped. The **Stop** button is hidden while the sheet or the prompt is up and while the root step runs, because none of those can be stopped.

## Dry run

With **Settings, Dry run** on, nothing is installed or removed and no password is asked: the root steps only print the command they would run, and the AUR build steps are skipped. The plan is still read for real, and an AUR package's repository is still fetched into `~/.cache/archmaid/aur` so you can read its review. Use it to see what a list would do.

## Troubleshooting

- **"Packages are not available in this build"** or **"The package lists couldn't be read"**: the page needs a package engine and pacman's databases. The second names the file or setting that failed; check that `/etc/pacman.conf` is readable.
- **Install is greyed out and the banner says updates are waiting.** Press **Update system first**. If you just updated, wait a moment: the page re-reads the check every couple of seconds. If it still says so while `pacman -Qu` is empty, the check file is older than your last sync; run the update check again (see [[DMS-Widget]] for the timer).
- **"It replaces an installed package"** (or "would remove"). The message names both packages ("remove vim first, then install gvim."). Remove the old one in its own run, then install.
- **I can't add a package to the list.** The list holds AUR or repository packages, installs or removals, not a mix. Use **Clear the list and add this** in the notice, or empty the list yourself.
- **"It would remove a protected package."** Intended: that package would take the system with it. The names are listed.
- **The page shows old versions or misses a package I installed with pacman.** It re-reads the database after runs and whenever the page is shown; switch to another page and back.
- **"The list changed. Review again."** The databases changed between the sheet and the run. Nothing was installed; press **Review again**.
- **"pacman is busy."** Another pacman (or archmaid) holds the database lock. Wait, or look for a `db.lck` that a crash left behind.
- **"AUR unreachable."** The search term is only sent after a pause and only when it has two characters; check your network and press **Try again**. Repository results are unaffected.
- **The AUR fetch fails with a git error.** AUR installs need `git` and, to build most packages, the `base-devel` group on your machine; archmaid doesn't pull them in. Install them with pacman and try again.
- **A build fails.** `makepkg`'s output is on the Run page and in the log. Missing build dependencies fail the build: archmaid installs the ones the AUR lists, but a PKGBUILD can need more. Nothing was installed.
- **"Writable by group or others."** `pkg-install-local` refuses a home directory or `~/.cache` whose mode lets the group or others write, because those could swap the built file. Make them 0755 or tighter (`chmod go-w`) and run again.
- **"unsafe-file" or "bad-package".** The built file is a symlink, isn't yours, is group- or other-writable, is too big, or isn't the package its name says. Nothing was installed; rebuild, and check the folder.
- **A leftover `run-*` folder in `/var/cache/archmaid/staging`.** Only a killed run leaves one; the next run removes it.
- **Password prompt cancelled or refused.** The run stops at that step and nothing after it runs: a cancel before anything ran says the run was cancelled and nothing ran; in an AUR run with repository dependencies, a cancel at the second step leaves the dependencies installed and skips the build's install and "Recording what you reviewed". archmaid reads the faillock state first and warns before a prompt that could lock the account; see [[Security-Model]].
