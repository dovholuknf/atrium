# Packaging: installing atrium, running it as a service, and what publishing costs

There is no way to install atrium. You build it and copy the binary somewhere, and every machine ends up with a
different somewhere. Three things go stale when that somewhere moves: every hook in `settings.json`, the logon
task, and the binary swap `atrium restart` performs.

An `atrium install` subcommand was written for this and removed before it shipped. Copying a file to a fixed
path is the shallow half of the problem, and doing it in-tree makes the deep half harder to reach: no version,
no uninstall, no PATH entry, no upgrade, no way to be told an upgrade exists, and a `~/.atrium/bin` convention
invented here that no packaging format would have agreed with.

**Registration belongs in packaging, not in the binary.** Everything below that starts atrium at login is a
script or a package scriptlet. Nothing in `cmd/atrium` knows how to install itself, and nothing should learn.

**What is built, and what is not.** Everything that does not need a certificate, an account or a publishing
decision is written, and most of it has now been run rather than only written.

| | Built | Needs you |
| --- | --- | --- |
| A version the binary reports | yes, `atrium version` | nothing |
| Cross-platform release builds | yes, `scripts/release.sh`, run and verified | nothing |
| deb and rpm, both arches | yes, `scripts/package-linux.sh`; deb installed on WSL, rpm inspected | an rpm distro to install the rpm |
| systemd unit, enabled on install | yes, `packaging/postinstall.sh`, installed and enabled on WSL | nothing |
| macOS LaunchAgent | yes, `packaging/atrium.plist` and `scripts/atrium-service.sh` | a desktop login to load it |
| macOS .pkg, both arches | yes, `scripts/package-macos.sh`, built on Apple silicon | a desktop login to install, a Developer ID Installer cert to sign |
| Windows logon task, with verbs | yes, `scripts/atrium-service.ps1`, installed on claudevm | a desktop session |
| Windows MSI | yes, `scripts/package-windows.ps1` with WiX, installed on claudevm | a code signing certificate to sign |
| No-sudo/no-admin install, each OS | yes, tarball/zip + service script, proven on all three | nothing |
| CI, and a release workflow | yes, `.github/workflows/`, all logic in `scripts/` | nothing until you push |
| Publishing to GitHub Releases | yes, `scripts/publish-release.sh`, dry run verified | a tag, and one command |
| Scoop manifest | written, `packaging/scoop-atrium.json` | a bucket repository, a release |
| An apt and yum repository | not written, costed below | a GPG signing key and somewhere to host it |
| Homebrew | not written | a tap, and Developer ID signing to be pleasant |
| Chocolatey | not written | a code signing certificate, community moderation |
| Microsoft Store | not written | MSIX, package identity, a certificate, and a decision |

---

## Running as a service, on three operating systems

The ask was "run as a service in all the operating systems". Read as intent rather than as a mechanism, that
means: atrium starts by itself, stays running, comes back after a reboot, and can be installed, removed,
started, stopped and questioned with one obvious command. All four of those are now true everywhere. The
mechanism is different on each platform, and it has to be.

### The constraint that decides all three

**Atrium supervises pseudo terminals and spawns claude sessions that need the user's environment.** PATH, shell
configuration, the ssh agent, credential helpers, and the Claude Code configuration in the home directory. A
daemon running as LocalSystem on Windows, or from a system-wide systemd unit, or from a launchd LaunchDaemon,
has none of those, and every runner it started would inherit none of them.

The failure that prevents is specific and quiet: atrium installs, reports itself running, serves the board, and
every session it starts is useless. Nothing errors. Supervision is most of what atrium is for, so a
system-context atrium is atrium with its main feature removed and nothing to say so.

So on every platform atrium runs **as you, in your session**. What that costs is stated per platform below
rather than hidden, because on two of the three it costs something real.

`packaging/atrium.service`, `packaging/atrium.plist` and `scripts/atrium-autostart.ps1` are one design in three
spellings. Change them together.

### Linux: a systemd user unit, enabled for one person by the package

```
sudo dpkg -i atrium_0.4.1_amd64.deb        # or: sudo dnf install ./atrium-0.4.1-1.x86_64.rpm
systemctl --user status atrium
```

The second line is a check rather than a step. The package already did it.

`atrium.service` goes to `/usr/lib/systemd/user/atrium.service`, which is where systemd expects a vendor unit
and where the package manager may own the file. Somebody who wants to change it drops an override in
`~/.config/systemd/user/atrium.service.d/`, which survives every upgrade. Editing the shipped file would be
overwritten by the next one.

**The subtle part is enabling a per-user unit from a postinstall that runs as root.** Three obvious ways to do
it are all wrong, and `packaging/postinstall.sh` names them at the top so nobody reaches for one again:

- `systemctl enable atrium` enables it as a **system** unit. There is no system unit by that name, so this
  either fails or, on a machine that happens to have one, starts the wrong thing.
- `systemctl --user enable atrium` talks to **root's** user manager, which is not the manager anybody wanted,
  and fails with a message about a bus on a machine where root has no session.
- `systemctl --global enable atrium` enables it for **every user on the machine**, now and in future. That is a
  policy decision about somebody's server, taken by a package, and it is not a package's to take.

What is correct is to find the one human who typed the install command and enable it for that human only. The
postinstall does that in this order:

1. **Identify the person.** `SUDO_USER`, then `PKEXEC_UID` for a graphical package manager going through
   polkit, then `DOAS_USER`. A bare `root` answer is not a person: it means a container build, a cloud-init run
   or a configuration manager, and enabling anything there produces a daemon nobody asked for supervising
   sessions nobody is in. In that case the postinstall prints the two commands and stops.
2. **Turn on lingering,** unless `ATRIUM_NO_LINGER=1`. This is what makes the daemon survive logout. It is also
   done first for a mechanical reason: `loginctl enable-linger` starts the user's systemd manager if it is not
   already up, which creates `/run/user/$uid`, and everything after this step talks to that manager over that
   path.
3. **Reach the manager as that user.** `runuser -u "$user" -- env XDG_RUNTIME_DIR=/run/user/$uid
   DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/$uid/bus systemctl --user enable --now atrium.service`. Both
   variables are named explicitly because root has neither of them for another account. `runuser` rather than
   `su -` because it does not run a login shell, so a `.bashrc` that prints something or exits non-zero cannot
   break an install.
4. **Fall back to writing the symlink by hand** when there is no running manager, no bus, or no `runuser`. This
   is not a hack: `~/.config/systemd/user/default.target.wants/atrium.service` pointing at the vendor unit is
   exactly what `systemctl --user enable` creates. What is lost is the `--now`, so it starts at the next login
   instead of this second, and the postinstall says so out loud rather than reporting success.

**This reverses the earlier rule that a package enables nothing.** "Installing says put this here, starting a
daemon is a different sentence" is a good rule and it is wrong for atrium specifically. Atrium's whole job is to
still be running when you come back to it. An install that leaves you to start it by hand leaves you exactly
where this repository started: a daemon somebody ran once by hand months ago, which nothing would bring back,
so `atrium stop` looked like losing everything. Two escape hatches are provided instead: `ATRIUM_NO_ENABLE=1`
installs the files and touches nothing, and `ATRIUM_NO_LINGER=1` enables it but lets it stop at logout.

**Removal has to know the difference between a removal and an upgrade.** `packaging/preremove.sh` runs on both,
and the two packaging systems say which with different words: deb passes `remove` or `upgrade <version>`, rpm
passes `0` for the last copy going away and `1` for one replacing another. Without that check, `apt upgrade
atrium` quietly turns atrium off and the person who ran it finds out at the next reboot.

The trade, stated: **lingering is on by default, which means atrium keeps running after you log out.** That is a
decision about your machine and `ATRIUM_NO_LINGER=1` refuses it. Removal leaves lingering as it found it,
because it may have been on before atrium existed there, and turning off something you did not turn on is how
an uninstall breaks something unrelated.

### macOS: a LaunchAgent, never a LaunchDaemon

```
scripts/atrium-service.sh install
scripts/atrium-service.sh status
```

`packaging/atrium.plist` is a template rather than a finished file, because a plist cannot expand anything.
launchd reads it as data, so every path has to be absolute and already correct, and there is no equivalent of
systemd's `%h`. The install script substitutes five placeholders and writes the result to
`~/Library/LaunchAgents/io.github.dovholuknf.atrium.plist`.

A LaunchAgent belongs to your GUI login session. A LaunchDaemon runs as root before anybody logs in and has
none of your environment, which is the constraint at the top of this section arriving on a third platform.

Three details in that file are each a failure avoided:

- **It starts through a login shell:** `$SHELL -l -c 'exec atrium daemon --db ...'`. A LaunchAgent inherits the
  PATH launchd was configured with, which is `/usr/bin:/bin:/usr/sbin:/sbin` plus `/etc/paths.d`. `claude` is
  usually in none of those. Without this, atrium starts fine and then cannot spawn a single runner, which looks
  like atrium being broken rather than like a PATH. `exec` so launchd supervises atrium and not a shell holding
  it, because otherwise SIGTERM reaches the shell and atrium is killed rather than wound down.
- **`KeepAlive` is `SuccessfulExit: false`, not `true`.** A bare true means `launchctl stop` starts it straight
  back up and `atrium stop` becomes a command that appears to do nothing.
- **`ExitTimeOut` is 30 seconds,** matching the daemon's own grace period. launchd sends SIGTERM, waits, then
  sends SIGKILL. Too short and a stop becomes a kill, which takes every supervised runner down at the moment
  atrium was trying to wind them up tidily.

`launchctl bootstrap` on a label that is already loaded fails with "service already loaded" and changes nothing,
so re-installing after editing the plist would silently keep the old one. The script boots it out first, which
is the supported way to reload and is what makes `install` idempotent.

The trade, stated: **a LaunchAgent goes away when you log out, and macOS has no equivalent of
`enable-linger`.** The nearest thing is a LaunchDaemon, which is the thing this file exists not to be.

### Windows: a logon task, and why not a real service

```
.\scripts\atrium-service.ps1 install
.\scripts\atrium-service.ps1 status
```

This is the platform where the literal reading of "run as a service" produces something that installs, starts,
reports `Running`, and supervises nothing anybody can use. Three options were weighed.

**1. A real Windows service running as the logged-in user.** `sc.exe create atrium binPath=... obj=DOMAIN\user
password=...`.

What it buys is genuinely the strongest form of "stays running" that Windows has: it starts before anybody logs
in, survives logout, restarts through the SCM, and answers `Get-Service`. What it costs is three things, and
each on its own is enough:

- **A stored password.** The account's password goes into the LSA secret store at registration and has to be
  re-entered every time it changes. On a machine signed in with a Microsoft account or joined to Entra there is
  frequently no password to give. A gMSA avoids the password, is domain-only, and is a **different account**,
  which defeats the purpose: the reason to run as the user is to be the user.
- **Session 0.** A service runs in session 0 no matter whose account it uses, and never joins the interactive
  session. The user profile is not loaded unless the service loads it itself, so DPAPI, the credential manager,
  the ssh agent and the per-session PATH are all absent or different. Every claude session it spawned would
  inherit that.
- **It would need code in the binary.** A console program registered as a service is killed by the SCM after
  about thirty seconds for not answering the service control protocol. Making atrium a service means a service
  control handler in `cmd/atrium`, which is a change to atrium rather than to packaging, and this document opens
  by saying registration does not belong in the binary.

**2. A service wrapper, WinSW or NSSM.** Solves only the third bullet: the wrapper answers the SCM and runs
atrium as a child. The stored password and session 0 are unchanged, and it adds a third-party binary that has to
be shipped, versioned and trusted. It turns "atrium supervises nothing usable" into "atrium supervises nothing
usable, with a dependency".

**3. A logon task. This is what ships.** It runs as you, in your session, with your PATH, your profile, your ssh
agent and your Claude Code configuration, so it can open a pseudo terminal you can attach to. No stored
credential, and no elevation to register. It restarts on failure, has no run-time limit, and survives a reboot:
the machine comes up, you log in, atrium starts.

**A real service running as the logged-in user without a stored credential is not achievable,** which is the
question this section was asked to answer. gMSA is the only credential-free option and it is a different
account. So the honest answer is the logon task, and the cost is stated rather than papered over: **it stops
when you log out.** Windows has no `enable-linger`. Linux can buy its way out of the same trade and Windows and
macOS cannot.

`scripts/atrium-service.ps1` wraps `scripts/atrium-autostart.ps1`, which still owns the registration itself.
Two scripts writing the same task is how they drift into registering two daemons on one database, so there is
one place that knows how to write it and one place that knows the verbs.

The verbs are `install`, `uninstall`, `start`, `stop`, `restart`, `status` and `selftest`. Two of them are worth
a note:

- **`stop` calls `atrium stop` before it touches the task.** A kill is not a stop. The daemon owns a pseudo
  terminal per supervised runner and closing one takes the attached process with it, so ending the task's
  process ends every agent at once.
- **`status` asks the daemon, not only the scheduler.** A task reporting `Running` is not the same as atrium
  being up, and with `conhost --headless` in front the process the scheduler reports is conhost. The only honest
  answer comes from the location file and a `/v1/health` call.

---

## Publishing Linux: GitHub Releases, and what the alternatives would cost

**Chosen: GitHub Releases carrying the `.deb` and the `.rpm` as assets.** `scripts/publish-release.sh`
implements it.

It costs nothing that is not already built. `scripts/release.sh` writes the archives and the checksum file,
`scripts/package-linux.sh` writes the packages, and the publish step uploads them. Installing is `curl` then
`dpkg -i` or `dnf install ./atrium.rpm`, which is one line in a README. It is also the substrate under both
alternatives: an apt repository and an OCI artefact would each be built from exactly these files, so choosing
this throws nothing away and changing course later changes only the last step.

What it does not give you is `apt upgrade`. Named as the cost rather than discovered later: you find out about a
new atrium the way you find out about a new anything on GitHub, by looking.

**An apt and yum repository, hosted on GitHub Pages.** This is the one that buys the real thing, `apt upgrade
atrium` and `dnf upgrade atrium`. It costs a **GPG signing key**, and that key is the whole story: generated,
kept somewhere that is not a repository, put into CI as a secret, published somewhere people can decide to trust
it, and rotated at some point by somebody who remembers how. That is the same class of cost as code signing,
which is already what gates Chocolatey and a pleasant Homebrew. It is worth doing when there are users to
upgrade, and there are not yet.

**GHCR as an OCI registry.** Worth being precise about, because the obvious reading of it is wrong. A
**container image of the daemon is close to useless**: atrium opens pseudo terminals and spawns claude sessions
that need the user's PATH, shell configuration, ssh agent and Claude Code configuration, and a container has
none of those. It is the same constraint that makes the systemd unit a user unit, one layer further out. GHCR
can also hold non-container **OCI artefacts**, which is a real and different idea, and `oras pull` of a `.deb`
would work. But nothing on a Linux machine reaches for `oras` to install software, so it buys a distribution
channel with no clients.

The full reasoning is repeated at the top of `scripts/publish-release.sh`, because that is the file that
implements the answer and is where somebody will go to change it.

---

## The five package managers, easiest first

### Scoop, which is nearly free

A JSON manifest in a bucket repository, pointing at a GitHub release asset and its hash. No account, no review,
no signing. `packaging/scoop-atrium.json` is written and carries an `autoupdate` block, which is what makes a
bucket worth having: scoop rewrites the version, URL and hash itself when a new tag appears, so publishing
becomes one commit rather than three edits somebody gets wrong.

**Do this one first,** and not only because it is easy. It exercises the release shape end to end, so if the
archive layout or the checksum file is wrong it is found here rather than four targets later.

### deb and rpm, from one config

`nfpm` emits both from `packaging/nfpm.yaml`. Chosen over `fpm` and hand-rolled `dpkg-deb` because it is one
static Go binary and needs no build host of the target distribution, which is the same property that makes the
cross-compilation free. Both packages are built on Windows and that is not a compromise: nfpm writes the `ar`
and `cpio` archives itself.

`scripts/package-linux.sh` is what to run. It builds both architectures, stages the binary each one needs, and
rewrites the checksum file.

**Three defects were found by building the real packages and unpacking them,** and none of them would have been
found by reading the config. All three are recorded in `packaging/nfpm.yaml` beside the line that had them:

1. **`type: doc` is not an nfpm content type, and an unrecognised type is dropped silently.** The valid types
   are `symlink`, `ghost`, `config`, `config|noreplace`, `dir` and `tree`. Both documentation files carried
   `type: doc`, so the package built, reported success, and shipped without them. It was found by unpacking
   `data.tar.gz` and counting.
2. **nfpm does not expand environment variables in `contents.src`.** It expands them almost everywhere else, so
   `arch: ${ARCH}` and `version: ${VERSION}` both work, and `src: ${BINARY}` goes straight to the globber, which
   reports `glob failed: ${BINARY}: no matching files` and gives no hint that expansion was ever expected. The
   first guess was that the path was wrong. Verified against nfpm v2.43.0 with a two-line config. The binary is
   now copied to one fixed staging path and named in the config as a constant.
3. **`type: config` on `/usr/lib/systemd/user/atrium.service` was wrong.** A conffile is a file the
   administrator is expected to edit, so dpkg stops an upgrade to ask about it. This one lives under `/usr/lib`,
   which is package-owned by policy. The symptom would have been every `apt upgrade` prompting about a file
   nobody had touched.

Two smaller things fixed at the same time. **File modes are stated rather than inherited,** because these
packages are built on Windows where the source file's mode is whatever the filesystem invented, and a binary
that unpacks as 0644 installs cleanly and then cannot be run. And **`package-linux.sh` deletes any package
already in the output directory before it builds.** A run that fails halfway leaves a zero-byte `.deb` behind,
because nfpm creates the target file and then discovers it cannot fill it, and the next run hashes whatever it
finds and puts that empty file in the release. That happened on the first run. The empty-file hash is
`e3b0c44298fc...`, which is worth recognising on sight.

**The package version drops the leading `v`.** dpkg requires an upstream version to begin with a digit, so
`v0.4.1` is rejected by a strict dpkg and mis-sorted by a lenient one, and rpm sorts a leading letter in a way
nobody predicts. The git tag keeps its `v`, because that is what the tag is called and what the release URL
contains. The package version does not.

### Homebrew, where signing starts to matter

A tap of our own to begin with, since core has criteria atrium does not meet. A formula installing the binary
and a `brew services` plist. The plist is already written as `packaging/atrium.plist` and a formula would render
the same template.

Unsigned means macOS quarantines the download and the first run is a right-click-open, which is possible and
unpleasant. Making it pleasant means a Developer ID certificate and notarization, which is an Apple developer
account and a per-release step.

### Chocolatey, where signing is required rather than merely nice

A nuspec, an install script, and moderation on the community feed. It wants a code-signed executable, and that
certificate is the real cost of this target and the next one together. Worth doing only if there is an audience
for it beyond one machine.

### The Microsoft Store, last and possibly never

MSIX, a package identity and a certificate. Also the strictest, and the one with a design consequence rather
than only a cost: **an MSIX-packaged application runs with a virtualized filesystem and registry.** That moves
where `~/.atrium/atrium.db` actually lands, and it moves it whether or not anybody decides it should. The
decision has to be made before packaging rather than discovered after.

And the audience question: atrium is for people who already have a terminal open.

---

## The two native installers: a .pkg and an MSI

The deb and the rpm above are packages a Linux package manager installs. macOS and
Windows have their own native installer a person double-clicks, and both are now
built from a script the same way everything else here is. Neither is a package
manager, so neither gets `upgrade`. They are the file you hand somebody who wants
to install atrium without a bucket or a tap.

### macOS: a .pkg, built only on a Mac

`scripts/package-macos.sh` builds `atrium_<version>_darwin_<arch>.pkg` for both
architectures from the darwin binaries `release.sh` already produced.

**It runs only on macOS, and that is a real limit rather than an oversight.**
`pkgbuild` and `productbuild` are Apple's, ship with the developer tools, and have
no cross-platform equivalent, so unlike nfpm this cannot build a macOS artefact
from Windows. On any other platform it says so and exits, and `cut-release.sh`
treats that as never fatal: a release is routinely cut from Linux or Windows and
the .pkg is built and signed on a Mac afterwards, with the darwin archives
carrying the binary either way.

Three decisions are worth reading before changing it:

- **The binary lands in `/usr/local/bin`, not `/usr/bin`.** `/usr` on macOS is on
  the read-only system volume and owned by the OS, and writing there means
  defeating System Integrity Protection. `/usr/local` is the documented home for
  third-party command line tools.
- **`productbuild` wraps the `pkgbuild` component only to enforce the
  architecture.** A component package installs on its own, but it cannot refuse
  the wrong arch, so an arm64 payload would install on an Intel Mac and produce a
  binary that cannot run. The distribution's `hostArchitectures` is the whole
  reason the second wrapper exists.
- **The postinstall loads a LaunchAgent for the person at the console, not for
  root.** This is the macOS spelling of the per-user-from-a-root-context problem
  `packaging/postinstall.sh` solves on Linux. The installer runs as root, finds
  the console user with `stat -f%Su /dev/console`, renders the same
  `packaging/atrium.plist` template `scripts/atrium-service.sh` renders by hand,
  and loads it in that user's GUI domain with `launchctl asuser`. A `root` or
  `loginwindow` answer is not a person, so it prints the command and stops, the
  same as the Linux postinstall does for an unattended install. `ATRIUM_NO_ENABLE=1`
  lays the files down and loads nothing.

Unsigned means Gatekeeper quarantines the download and the first run is a
right-click-open. Signing needs a Developer ID Installer certificate, and
notarization on top of that needs an Apple account. Set
`ATRIUM_INSTALLER_IDENTITY` to sign; the script lists the notarization step when
it does not.

### Windows: an MSI, built with WiX

`scripts/package-windows.ps1` builds `atrium_<version>_windows_amd64.msi` with the
WiX toolset, from `packaging/windows/atrium.wxs`. WiX is a .NET tool the script
fetches into `build.claude/bin` the way `package-linux.sh` fetches nfpm, pinned
rather than latest so one source does not produce two differently-shaped
installers. It builds anywhere .NET runs, and is written and tested on Windows
because that is where the MSI is installed.

**The MSI lays the binary down in Program Files, puts that directory on the system
PATH, and ships the service scripts beside it. It does NOT register the logon
task.** That is the same decision the deb postinstall and the .pkg postinstall
make from the other direction. An MSI runs elevated, as SYSTEM or as an
administrator who may not be the person who will use atrium, and a logon task
belongs to one interactive user's session. Registering it from the MSI would be
the Windows version of root enabling a daemon for an account that is not in a
session. So the task stays the per-user step the user runs as themselves:

```
atrium-service.ps1 install
```

which resolves atrium from the PATH the MSI just set. One place writes the task,
`scripts/atrium-autostart.ps1`, for the reason recorded there: two writers is how
a machine ends up with two daemons on one database. The MSI ships both service
scripts into `scripts\` beside the binary so that instruction works on a machine
that only has the MSI and not the repository.

Two details are each a failure avoided:

- **The MSI version is the tag with its `v` off and any prerelease suffix
  dropped.** Windows Installer stores `ProductVersion` as up to four integers and
  compares them numerically, so it rejects a leading `v` and ignores anything
  after a dash. `v0.5.0-rc1` becomes `0.5.0`. The tag keeps its `v` because that
  is what the release URL contains.
- **`checksums.txt` is rewritten with LF line endings and lowercase hashes.** A
  trailing carriage return from a Windows newline becomes part of the filename and
  every `sha256sum -c` fails with "FAILED open or read", so the file this writes on
  Windows verifies the same as the one the bash packagers write elsewhere.

Unsigned means SmartScreen shows a warning and Chocolatey will not take it.
Signing needs a code signing certificate. Set `ATRIUM_SIGN_THUMBPRINT` to a
certificate in the machine store to sign with `signtool`; the script says what is
needed when it does not.

### Both are wired into the release

`cut-release.sh` builds the .pkg (when on a Mac) and the MSI (when pwsh is present)
after the deb and the rpm, and neither is fatal off its platform. Every packager
rewrites `checksums.txt` from every artefact type present, so they run in any order
without dropping each other's output from the file every manifest points at.
`publish-release.sh` carries the `.pkg` and the `.msi` as release assets alongside
the archives and packages.

---

## CI, which contains no logic

`.github/workflows/ci.yml` checks out the code, installs Go and node, and calls `scripts/ci.sh`. That is the
whole file. `.github/workflows/release.yml` checks out with full history, then calls `scripts/release.sh`,
`scripts/package-linux.sh` and `scripts/publish-release.sh` in order.

The failure the rule prevents is ordinary and expensive: a check that exists only inside a YAML file can only be
debugged by pushing, and every push to debug it is a five minute round trip to find out you got a quoting wrong.
Everything CI does runs on this machine, today, with `bash scripts/ci.sh`.

Two details in the release workflow are each a bug avoided:

- **`fetch-depth: 0`.** `release.sh` stamps the binary using `git describe --tags --exact-match`, and a shallow
  clone with no tags makes that fail and the version silently become `dev`. A release reporting itself as `dev`
  is one a package manager will never offer an upgrade over.
- **`publish-release.sh` passes `--verify-tag`.** Without it, `gh release create` happily creates the tag for
  you off whatever HEAD happens to be, so a release can be cut from a commit nobody tagged and nobody can find
  again.

`scripts/ci.sh` runs gofmt, `go vet`, a build, the tests, `check-board.sh`, `check-skins.sh`, a parse of every
shell script in `packaging/` and `scripts/`, and `check-powershell.ps1` where pwsh is present. The build passes
`-o build.claude/` even though `./...` writes nothing anybody keeps, because a CI script that the repository's
own hook would block is a script nobody can run locally.

---

## Three things packaging has to get right

### 1. Which binary is running

Every hook in `settings.json` names one, the logon task names one, and `atrium restart` swaps onto one. The
daemon records its own binary in the location file it already writes, and `claudeconf.HookExe` resolves against
that. This is correct however the binary arrived, which is why packaging does not disturb it.

Both service scripts resolve the binary from PATH first and deliberately never default to the build in this
checkout. A path under `build.claude/` is a moving identity: it changes with the checkout, every `go build`
rewrites it, and on Windows it cannot be written at all while the daemon is running from it, so rebuilding
during a working session fails with a sharing violation that reads like a virus scanner.

### 2. Self-update against a package manager

**This is the unsolved one and it is worth naming before it bites.** `atrium restart` renames a staged binary
over the running one. Under scoop, choco, a deb or a Homebrew formula, the package manager owns that file, and a
rename behind its back leaves it reporting a version that is not what is installed. The next `scoop update`
would then quietly put the old one back.

The rule to land on is probably: **a packaged atrium refuses the swap and tells you the upgrade command for the
manager that owns it.** That means the build has to know how it was installed, which is one more linker
variable, set by each packaging path.

`docs/runtime/reload-design.md` assumes the swap always works, and will need a section when this is decided.

### 3. Where the database lives

`~/.atrium/atrium.db`, keyed off `WORKTREE_ROOT`. Both the systemd unit and the Windows task name it explicitly
rather than letting it be inherited, and that is the whole reason those files are more than one line each.
Which database atrium opens otherwise depends on `WORKTREE_ROOT` in the environment it was started from, and a
unit or a task inherits almost nothing, so leaving it out means the daemon started at login opens a **different**
database from the one you get running it by hand. The symptom is a board that has lost every card.

Packaging is also the moment to decide whether `~/.atrium` is right at all, because MSIX will move it whether or
not anybody decides.

---

## What was proved by running it, and what was not

**Proved on this machine, by running it:**

- `bash scripts/ci.sh` passes end to end: gofmt, vet, build, tests, the board, the skins, and every script
  parsed.
- `scripts/release.sh` builds all five targets and writes one checksum file.
- `scripts/package-linux.sh` builds four packages, two architectures times deb and rpm, using nfpm v2.43.0.
- The `.deb` was unpacked and inspected: `/usr/bin/atrium` at mode 0755, the unit at
  `/usr/lib/systemd/user/atrium.service` at 0644, both documentation files present, an empty `conffiles`, and
  both `postinst` and `prerm` present and executable. The `.rpm` was checked for the same four paths and for the
  scriptlet text.
- `scripts/publish-release.sh` verifies every asset against `checksums.txt` and then refuses to publish, which
  is what it does without `--publish`.
- `scripts/package-windows.ps1` builds the MSI with WiX and its database tables were read back with the Windows
  Installer API without installing it: `atrium.exe` under `ProgramFiles64Folder\atrium`, the `ProductVersion`
  stamped from the tag, an `Environment` row that appends the install directory to the system PATH and removes it
  on uninstall, and both service scripts staged into `scripts\`. `checksums.txt` was verified with `sha256sum -c`
  after the MSI rewrote it, which is the check that catches the CRLF-in-filenames failure.
- On Windows, `scripts/atrium-service.ps1` was run for real: `status` against no registration, `install` twice,
  `start`, `status`, `stop` twice, and `uninstall` twice. Each verb is idempotent, exactly one registration
  exists after two installs, and the second uninstall says there is nothing to remove and succeeds. Nothing was
  left behind.

**A defect found that way, which reading would not have caught:** `scripts/atrium-autostart.ps1` had
`[CmdletBinding()]` and a parameter named `$Db`. CmdletBinding adds the common parameters, and `-Debug` carries
the alias `db`, so PowerShell refused to bind **any** invocation of the script, including `-Remove`, with a
message about an alias nobody had written. The script had been written, reviewed and documented and had never
been executed once. `[Parameter(Position = 0)]` on any single parameter does the same thing, because either
attribute turns a script into an advanced function. Both scripts now carry neither, and the position of a
parameter comes from the order it is declared in.

The `.deb`, the `.rpm`, the macOS `.pkg` on real hardware, and the remaining install gaps are recorded in
"Verified on real machines" below, which supersedes the Linux and macOS entries this list used to carry.

**Not proved, and why:**

- **The rpm has not been installed on an rpm-based distro,** because none is reachable. It is structurally
  verified, and "Verified on real machines" below records how.
- **The macOS `.pkg` has not been installed with `sudo`,** because `m1mini` is headless and asks for a password a
  non-interactive ssh session cannot answer. The `.pkg` is built and its payload verified, and the no-sudo tarball
  path on macOS is proven instead. Both are in "Verified on real machines" below.
- **The Windows `start` verb could not be proved on this machine.** The interactive console session belongs to a
  different account than the one the tests ran as, and an Interactive-logon task cannot run for an account with
  no interactive session. The registration succeeds, `Start-ScheduledTask` returns, and the task stays `Ready`
  with a last result of `0x41303`, `SCHED_S_TASK_HAS_NOT_RUN`. That is the task scheduler being correct. On a
  normal desktop, where you are the person logged in, this is exactly the case that works, and the selftest
  says so rather than reporting a pass it did not earn.
- **Nothing is signed and nothing has been published.** No release exists, so the URL in
  `packaging/scoop-atrium.json` still points at nothing.
- **No workflow has run.** `.github/workflows/` has never been pushed. Every script it calls has been run by
  hand here, which is the point of the rule that put them in scripts.

---

## Verified on real machines (2026-09-19)

All four formats were built from `v0.4.1` and carried to the hardware they target. The deb and the MSI were fully
installed and removed on real machines, autostart and all. The macOS `.pkg` builds on Apple silicon and its
payload checks out, and the rpm is structurally verified since no rpm distro is reachable. A no-sudo install path
was then proven on each of the three operating systems. Nothing was signed, nothing was published, and nothing
was pushed.

A defect the round found and fixed: `scripts/package-linux.sh` and `scripts/package-macos.sh` fed unmatched
globs straight to `sha256sum` under `pipefail` when rewriting `checksums.txt`. Run before the `.pkg` or the
`.msi` exists, the literal `./*.pkg` reaches `sha256sum`, it fails, and the whole script exits non-zero after
every real artefact was already written. Both now collect the files that exist first, the way `scripts/release.sh`
already did for exactly this reason.

### Linux deb: built and installed on WSL, Ubuntu 24.04

Proven end to end on Ubuntu 24.04 (Noble) under WSL2, reached over `ssh localhost`.

```
sudo dpkg -i atrium_0.4.1_amd64.deb
atrium version                       # v0.4.1, commit 931b89b, platform linux/amd64
ls -l /usr/lib/systemd/user/atrium.service
systemctl --user status atrium       # active (running), enabled
sudo dpkg -P atrium                  # stopped and disabled, files removed, lingering left alone
```

The install exercised the postinstall's live path, which had never run before: it identified the installing user
from `SUDO_USER`, turned on lingering, reached that user's systemd manager through `runuser`, and the unit came
up `active (running)` and `enabled`. `atrium version` reported `v0.4.1` from `/usr/bin/atrium`. The purge stopped
and disabled the unit, removed the binary, the unit file and both documentation files, and left lingering as it
found it. This proves the case docs above marked unproven.

### Linux rpm: built and structurally verified, no rpm distro reachable

No rpm-based distribution is reachable, so the `.rpm` was not installed. It was inspected on the Ubuntu box with
the `rpm` query tool, which was installed only to read the package and removed afterwards:

```
rpm -qip atrium-0.4.1-1.x86_64.rpm   # version 0.4.1, arch x86_64, packager Clint, signature none
rpm -qlvp atrium-0.4.1-1.x86_64.rpm  # /usr/bin/atrium 0755, unit 0644, both docs
rpm -qp --scripts atrium-0.4.1-1.x86_64.rpm   # the postinstall scriptlet, matching the deb
```

The contents and scriptlet match the deb. What stays unproven is only the live rpm postinstall, which needs a
Fedora or RHEL-family box that clint has not provided.

### macOS .pkg: built on Apple silicon, install blocked on the headless mini

Built on `m1mini` (Apple silicon, macOS 15.6.1), both architectures, from the darwin binaries `release.sh`
produced. This proves the `pkgbuild` and `productbuild` path that was macOS-only and had never run. The two
packages were expanded with `pkgutil --expand` and their payloads read with `lsbom`: `/usr/local/bin/atrium` at
mode 0755, `atrium.plist` and both documentation files present, the postinstall staged, and the architecture gate
correct, `hostArchitectures="arm64"` on the arm64 package and `x86_64` on the Intel one.

The live `installer -pkg` was not run, and it needs clint. Two things block it on this machine, and both are the
machine rather than the package. `installer` writes to `/usr/local` and needs root, and `sudo` on `m1mini` asks
for a password that a non-interactive ssh session cannot answer. Separately, the console user is `root` because
the mini is headless with nobody logged into the GUI, and the postinstall correctly refuses to load a LaunchAgent
for a non-person, so even a successful install could not prove the live `launchctl asuser` load. To finish this,
clint runs `sudo installer -pkg atrium_v0.4.1_darwin_arm64.pkg -target /` while logged into the mini's desktop.

### Windows MSI: built and installed on the Hyper-V VM claudevm

Proven end to end on `claudevm` (Windows, reached over `ssh`), built with WiX 5.0.2.

```
Start-Process msiexec "/i atrium.msi /qn /norestart" -Wait     # exit 0
& "C:\Program Files\atrium\atrium.exe" version                 # v0.4.1, platform windows/amd64
[Environment]::GetEnvironmentVariable("PATH","Machine")        # contains C:\Program Files\atrium\
powershell -ExecutionPolicy Bypass -File "C:\Program Files\atrium\scripts\atrium-service.ps1" install
Get-ScheduledTask atrium                                       # State Ready, the autostart task landed
powershell -ExecutionPolicy Bypass -File "...\atrium-service.ps1" uninstall   # task removed
Start-Process msiexec "/x atrium.msi /qn /norestart" -Wait     # exit 0, binary gone, PATH entry removed
```

The MSI installed into `C:\Program Files\atrium`, added that directory to the system PATH, and staged both service
scripts beside the binary. `atrium version` reported `v0.4.1`. The logon task registered as documented and showed
`Ready`. Uninstall removed the binary, the install folder and the PATH entry. This is the perMachine install and
it needs an administrator, which the ssh session had.

One snag worth stating: `atrium-service.ps1 install` is a `.ps1`, and a stock Windows blocks running scripts with
its default execution policy. It was run with `powershell -ExecutionPolicy Bypass -File ...`. On a desktop where
the user has set `RemoteSigned`, the documented `atrium-service.ps1 install` runs as written.

### No-sudo and no-admin installs, proven per OS

clint asked for an install path on each OS that needs no `sudo` and no administrator. There is one on all three,
and each was proven on the real machine. The recipe is the same everywhere: unpack the archive, put the binary
somewhere in your home, and run the service installer, which registers autostart AS YOU and touches no system
location. `scripts/release.sh` now ships the service scripts inside every archive so this path is self-contained.

**Linux, proven end to end on WSL Ubuntu 24.04, no root:**

```
tar -xzf atrium_v0.4.1_linux_amd64.tar.gz
cp atrium_v0.4.1_linux_amd64/atrium ~/.local/bin/atrium
cd atrium_v0.4.1_linux_amd64
ATRIUM_EXE=$HOME/.local/bin/atrium scripts/atrium-service.sh install   # systemctl --user, no sudo
```

`atrium version` reported `v0.4.1` from `~/.local/bin`. `atrium-service.sh install` wrote
`~/.config/systemd/user/atrium.service` with `ExecStart` pointed at the home binary, enabled it and started it,
and `systemctl --user status` showed `active (running)`. Uninstall removed the unit and stopped the service, all
without root. This is the full no-sudo Linux path.

**macOS, proven on m1mini over ssh, no sudo:**

```
tar -xzf atrium_v0.4.1_darwin_arm64.tar.gz
cp atrium_v0.4.1_darwin_arm64/atrium ~/.local/bin/atrium
cd atrium_v0.4.1_darwin_arm64
ATRIUM_EXE=$HOME/.local/bin/atrium scripts/atrium-service.sh install   # LaunchAgent, no sudo
```

`atrium version` reported `v0.4.1` from `~/.local/bin` with no sudo, and `atrium-service.sh install` wrote
`~/Library/LaunchAgents/io.github.dovholuknf.atrium.plist`, also with no sudo. The one thing that cannot be done
over headless ssh is the launchd LOAD: `launchctl bootstrap gui/$uid` needs an Aqua login session, and a headless
mini has none, so it returns "125: Domain does not support specified action". That is a GUI-session limit, not a
sudo one. The plist is in the folder launchd reads at login, so it loads by itself at the next desktop login. The
script was changed to say this and exit cleanly rather than error, matching the Linux fallback. The other no-sudo
route, `installer -pkg ... -target CurrentUserHomeDirectory`, was tried and DOES NOT WORK: the `.pkg` payload is
anchored at `/usr/local` and is not relocatable, so `installer` fails with "The install failed". The tarball is
the no-sudo macOS path.

**Windows, proven on claudevm, no admin:**

```
Expand-Archive atrium_v0.4.1_windows_amd64.zip -DestinationPath $HOME\atrium-portable
$exe = "$HOME\atrium-portable\atrium_v0.4.1_windows_amd64\atrium.exe"
powershell -ExecutionPolicy Bypass -File "$HOME\atrium-portable\atrium_v0.4.1_windows_amd64\scripts\atrium-service.ps1" install -Exe $exe
```

`atrium version` ran from the unzipped folder with no install. `atrium-service.ps1 install` registered the logon
task with `LogonType Interactive` and, the point of the test, `RunLevel Limited`, which is a standard-user task
that needs no elevation. It runs the binary from the home folder against a database in the home folder, and
nothing was written to Program Files or the system PATH. Uninstall removed the task and the folder. Scoop is the
other no-admin route and is already written as `packaging/scoop-atrium.json`: it shims the binary onto the user
PATH and needs no administrator either.

### Provisioning a room over ssh, from the hub

`scripts/provision-room.ps1` does the no-admin install above on another machine, from the hub, and joins it:

```
pwsh -File scripts\provision-room.ps1 user@host -Runners claude,codex
pwsh -File scripts\provision-room.ps1 user@host -Install claude          # fetch it from Anthropic, after a warning
pwsh -File scripts\provision-room.ps1 user@host -FromCheckout            # dev: build instead of a release
pwsh -File scripts\provision-room.ps1 user@host -Remove
```

**The hub.** It reads the running hub's `--transport`, `--link`, `--link-advertise`, `--atrium-dir` and
`--atrium-service` from its process. `-HubAddr` picks one when more than one hub is running.

**The binary.** By default it fetches the GitHub release of dovholuknf/atrium for the remote's OS and arch and checks
it against the release's `checksums.txt`. With no release, no `-Version` and the script in a checkout, it prints
`provision fetch warn` and builds from the checkout instead, so the bare command needs no flags. `-FromCheckout` is
the explicit form (`CGO_ENABLED=0`, into `build.claude/provision/`). A `-Version` that does not exist still fails. The
binary goes to `~\.atrium\bin` on Windows or `~/.local/bin` elsewhere.

**Auth and smoke.** After the runner checks, `auth` runs `claude auth status` on the remote and reads `loggedIn`. Not
signed in is a `warn` naming `ssh -t <target> claude auth login`, which prints a URL and so works over ssh. The
script never reads or carries a credential, and the room is fine without it. `smoke` is last: it launches a small
claude worker on the room through the hub (`-SmokeCwd`, `-SmokeTo`, `-SmokeTimeout` 180), waits for its report to
carry a nonce, exits the card and confirms it left. It runs in the clone `room-git.ps1 init` made, else the path from this
repository's git remote for the room, else `~/.atrium/smoke`, which it makes. Never the remote home. It is skipped when auth warned or with `-NoSmoke`, and a smoke that does not report is exit 8.
A smoke card that does not report is read through the hub before it is exited, and the last lines of its own screen are
printed under the `fail` line (`card: ...`), with the fix when it knows it: a card whose claude has no atrium-control
tools means the `mcp` step did not run (a provision that stopped early), so rerun without `-SmokeOnly`.
`-SmokeOnly` runs just `auth` and `smoke` against a room already provisioned. It stops before anything is written,
so it is the one form that is safe against a room in use.

**Windows without CIM.** Over ssh some Windows machines deny CIM, so every scheduled task action goes through
`schtasks.exe` (query by XML, `/End`, `/Run`, `/Delete`, and `/Create` from an XML file, which needs no admin for the
user's own logon task). **Linux PATH.** The user unit's ExecStart runs through a login shell, and
`atrium-service.sh` writes the login shell's PATH into the unit, so a runner in `~/.local/bin` is found.

**The join.** It mints a join string with `atrium rooms add` and `atrium rooms token`, and the remote spends it with
`atrium room join <string> --no-run`, which enrols and exits.

A hub may serve several transports (`--transport direct,ziti`), and a room joins over one. A room that already joined
keeps the transport its `room.json` names, so a rerun, `-SmokeOnly` and `-Restart` need no `-ZitiJwt`. Otherwise
`-ZitiJwt` or `-ZitiJwtCommand` picks ziti when the hub serves it, which is how a room on another subnet that cannot
dial the hub's direct link joins. Then the transport the manifest records, then direct, then the first. When the hub
already holds the room over another transport and it never connected, which a run that failed at the join leaves, the
script removes that entry and adds it again over the chosen one. A room that has connected is never touched.
`scripts/test-provision-transport.ps1` pins the choice.

- Direct: the string carries the one-time secret and the hub's fingerprint.
- Ziti: the operator gives an enrollment JWT for the remote from their own network, as `-ZitiJwt <file>` or as
  `-ZitiJwtCommand '<command that prints one>'`. It reaches the remote as a file (stdin on Unix, scp on Windows),
  `room join --openziti <file>` enrols it with a key made there, and the file is deleted. A remote with no `ziti` CLI
  is enrolled in process with the embedded SDK. With no JWT the script stops with exit 7 and names the command.
- zrok: a hub running over zrok writes its private share to `zrok-share` in its key folder, 0600, and removes it at
  shutdown, so `rooms token` can mint a zrok join string from beside it. The remote needs its own `zrok2 enable`,
  which takes the operator's account token, so when the remote has no environment the script stops with exit 7 and
  names that command.

**Running it.** A new provision installs autostart: the logon task, user unit or LaunchAgent, through the service
scripts with the `room` verb (`atrium-service.ps1 -Verb room`, `ATRIUM_SERVICE_VERB=room atrium-service.sh`), so the
room comes back after a reboot. On Windows the task's action is `room --detach`, run by Windows PowerShell after it
dot-sources `~\.atrium\toolchain\room-env.ps1` when that file exists, so a room started by hand, by provision or by a
logon is one path. `-NoAutostart` opts out: the room starts with `atrium room --detach` (through a login shell on Unix
so it has the PATH a terminal has), registers nothing, and runs until the machine restarts or the user logs out.
`-Autostart` is still accepted and does nothing on a new provision. **A rerun keeps the mode the manifest records**, so
a room provisioned without autostart stays that way, and only an explicit `-Autostart` on the rerun registers it.
`atrium-service.sh` leaves lingering off unless `ATRIUM_LINGER=1`, which `-Linger` passes. The package postinstall is
unchanged.

**A Windows machine nobody is logged in at.** The logon task is Interactive, so `schtasks /Run` does nothing while no
one is at the machine, and a box reached only over ssh is that (last result 267011, 0x41303). Provision then starts the
room with `room --detach`, which outlives the ssh session, and says `start warn` with the reason: the task starts the
room at the next logon. The run goes on to the git step, the room's tools, auth and the smoke. Only when `room --detach`
fails too is it `start fail` (exit 3). A start problem never skips the steps after it. The script is
`scripts/room-start.ps1`, tested in `scripts/test-room-start.ps1`.

**The account.** `-User agents` names the account the room must run as. It is checked over the ssh login and never
created, because making one needs admin. A missing account prints the command (`net user agents /add` on Windows,
`sysadminctl -addUser agents` on macOS, `sudo useradd -m agents` on Linux) and stops with exit 11 before anything is
changed. An account that exists but is not the ssh login is exit 1: target `agents@host`.

**Who the room runs as.** Provisioning does not create the account, so it is whatever the operator made, and atrium does
not recommend that it be an administrator or the operator's own everyday login. `provision-room.ps1` (as
`account-rights`), `room-toolchain.ps1` and `room-check.ps1` read the ssh login, read only, and say so when it is
elevated, in an admin group, able to use sudo with no password, or the operator's own. It is a warn,
`-IAcceptRunningAsMe` accepts it, and `-RequireDedicatedAccount` refuses it (exit 6 for provision).
`docs/room-accounts.md` has the reasoning and the commands for a standard account on Windows, macOS and Linux.

**Checking it.** It waits for the hub's live `/_hub/rooms` list to show a connection made after the start, and still
there five seconds later, then runs each runner's `--version` on the remote.

**Runners.** Report only by default. `-Install claude,codex` fetches from the vendor: `https://claude.ai/install.sh`
or `install.ps1` for claude. Codex needs its helpers beside it, so with node and npm on the login PATH it runs
`npm install -g --prefix ~/.local @openai/codex`, and without them it unpacks the whole `codex-package` release into
`~/.local/share/codex/<version>` with a `codex` wrapper in `~/.local/bin`. It prints a trust warning first. If
`~/.local/bin` is not on PATH it adds it: the user's Path in the registry on Windows, one marked line in the login
profile on Unix.

**One room per machine.** A remote that is already a room of any hub, or runs an atrium this did not install, is
refused with exit 6.

**Git.** A room gets its clone by PUSH from the hub's side, because a private repository cannot be cloned on a
machine that holds no GitHub credential. `scripts/room-git.ps1 init <room>` (run last by provision, unless `-Repo
none`) makes `~/git/github/<owner>/<repo>` there with `receive.denyCurrentBranch=updateInstead`, adds a git remote
named for the room here, pushes `claude/main` to `hub-main` and checks it out, and adopts a clone already there.
Then `push-base <room>` refreshes `hub-main`, `worktree <room> <name>` makes `claude/<name>` on the remote and prints
the path for `atrium_launch room=<room>`, and `fetch <room>` brings the room's `claude/*` branches back to
`<room>/claude/*` for the Release department to merge. The atrium binary does no git. See `docs/fabric/remote-launch.md`
section 6.

**Git on a bare Windows box.** A Windows room with no git has no winget and no admin over ssh, so `room-git.ps1 init`
installs MinGit itself, from provision or by hand: the latest git-for-windows release (or `-GitVersion 2.56.0`), the zip
for the remote's architecture downloaded on the hub's side, checked against the SHA256 the release publishes (its notes,
else the asset's digest), copied over, checked again there, unpacked to `~\.local\git`, with `~\.local\git\cmd` put on the
user's Path. A zip that does not match is never unpacked, and nothing is pinned silently. The step is `git done`, and a
rerun finds git and says `ok`. macOS and Linux still print the install command (`xcode-select --install`, or the
package manager), because those need sudo. `-Remove` leaves MinGit, since a git is useful to the account on its own.
The clone `init` makes carries `atrium.clone=made` in its config, so the room's git sync knows atrium made it and does
not ask the operator before adding its remotes (the clone has no origin: it is filled by push).

**Toolchain.** Before the join and the start, provision runs `room-toolchain.ps1 -Tools git,pwsh,go,node` on the remote: go at the
go.mod version, Git for Windows (PortableGit, with bash), pwsh 7 and node, in the remote user's home with no admin, so a
worker there can build atrium and run `test-touched` and `ci.sh`. MinGit has no bash, so `room-toolchain` counts it as
missing and installs PortableGit beside it (`~\.local\share\atrium-tools\git`, first on the room's PATH record). The room
reads PATH once at start: a room that was already up needs `atrium stop` and a start to see them. A failure is
`toolchain warn` with the rerun line; `-NoToolchain` skips the step.

**Allowed folders.** A room has a list of folders atrium may launch in (its `browse_roots` setting), and claude's folder
trust is written for each, so a launch never sits at "do you trust this folder" with nobody to answer. The `folders`
step runs `atrium room folders allow <dir>...` on the remote (sh on macOS and Linux, PowerShell on Windows) after the
clone and before `auth`. A new provision allows the clone, its `<clone>-worktrees` folder and `WORKTREE_ROOT` when the
room has one, and `-AllowedFolders /srv/work,C:/work` allows those instead (absolute paths, `~/` accepted). **A rerun
changes nothing** unless `-AllowedFolders` is given, and then adds to the list the manifest records as
`allowed_folders`. An atrium without the verb, or a folder the room skips (home, a filesystem root, missing), is a
`warn` carrying the command to run later, never a failure. `-Remove` leaves the list and the trust alone. When
`atrium room folders list --json` says the list is enforced, the smoke runs inside it and `smoke-outside` then launches
a card outside it and expects the room to refuse. `room-check.ps1` has an `allowed-folders` row: `ok` with the roots,
`warn` "no allowed folders set" for a room with none, and with `-Fix -Yes` it allows the clone and its worktrees.
`scripts/test-room-folders.ps1` tests the argument handling and the step with a fake `atrium`, with no ssh.

**The permission gate.** The gate that puts a worker's tool calls on the board as permission prompts is not one of
atrium's hooks. It is the operator's dotfiles script `~/.claude/hooks/atrium-perm-hook.ps1`, so a room has the badge and
the session open and close and no prompts until it is there. After the hooks step provision runs
`scripts/room-gate.ps1 <room>`, which reads that one script from the operator's machine (it is not in this repository),
copies it to the room when its SHA-256 differs, and registers it FIRST in the room's PreToolUse group with matcher
`""`, timeout 86400, after a `settings.json.atrium-<stamp>.bak`. The hook command uses the absolute pwsh found on the
room, since the gate runs under pwsh, and a room with none is told to run `room-toolchain.ps1`. It then probes the
room's listener on 7777 and reads the runner row for an `ATRIUM_PERM_GATE=off`. `-Check` writes nothing. Atrium's own
gate (backlog f-006) replaces this step.

ssh runs with `BatchMode=yes` and whatever the operator's ssh config and agent say. The script holds no key. The join
string is single-use, good for an hour, and not stored. `~/.atrium/provision/manifest.json` records what was on the
machine before the first run, so `-Remove` takes away only what this added. That covers runners it installed, the
PATH entry, and the room's row on the hub it joined, and it refuses to start if the hub found is a different one.
For ziti it says which identity to delete from the network. Every step prints
`provision <step> <ok|done|skip|warn|fail> <detail>` and the exit code says which class of step failed, which is
what the board dialog in backlog-2 item 46 will read.

What was proven on 2026-09-28, all with `-FromCheckout` since there is no release:

- Windows (claudevm, Windows PowerShell 5.1 over ssh): install, rerun, new build, detached room surviving the ssh
  session, `-Install claude` with the PATH entry, `-Remove` of all of it.
- Linux (WSL Ubuntu over `ssh localhost`): install, rerun, `-Autostart` taking over a detached room with lingering
  off, `-Remove`.
- macOS (m1mini, arm64): install, `-Install claude,codex` with a `.zprofile` line, `-Remove` of all of it, then
  install again.
- Ziti: a throwaway `ziti edge quickstart` network and a throwaway hub on its own ports. claudevm joined with
  `-ZitiJwtCommand` and in-process enrolment, and WSL with `-ZitiJwt` and the `ziti` CLI. Both attached over the
  service.
- zrok: a throwaway hub on the operator's zrok account reserved a share and wrote it down. `rooms token` minted from
  it, an isolated room on the hub machine joined and attached over the share after about 45 seconds, and the share
  was deleted afterwards. A remote with no zrok environment stopped at exit 7. No remote was attached over zrok,
  because none has an environment and enabling one is the operator's.

---

## Publishing for the first time, in order

There used to be six commands here, and six commands is six chances to run one out of order. There is now one,
and the order lives in `scripts/cut-release.sh` instead of in this document.

```bash
# 1. Say what would happen. This is the DEFAULT: it builds everything, proves
#    everything, writes the scoop manifest, and touches nothing remote.
bash scripts/cut-release.sh v0.1.0

# 2. Do it. The tag is created and pushed, and the release is published.
bash scripts/cut-release.sh v0.1.0 --execute
```

Step 1 is not a preview of step 2, it is the same run without the last stage. It compiles all five platforms,
builds the deb and the rpm, builds the MSI where pwsh is present and the .pkg where it is on a Mac, runs the
freshly built binary to check `atrium version` reports `v0.1.0` and not `dev`, rebuilds the commit in a clean
export to prove nothing outside it reached the compiler, re-hashes every artefact against `checksums.txt`, and
writes `build.claude/release/v0.1.0/scoop/atrium.json` with the version, the URL and the hash already filled in.
Then it prints the `gh` command it did not run.

`bash scripts/cut-release.sh v0.1.0 --preflight` is the cheaper question: it runs only the refusals and stops
before building anything. Useful before you have decided on a version.

**What it refuses, and none of these can be waived by a flag.** A dirty working tree, because a release nobody
can rebuild is a release with no source. A tag that already exists, because a tag is the only name a release
has. A binary whose stamped version is not the one being released, which is the `dev` failure that makes a
package manager never offer an upgrade. A build the tagged commit does not reproduce. A checksum that does not
match its artefact. `--skip-ci` is the one waiver, because CI is a gate that also runs elsewhere.

Pushing the tag in step 2 fires `.github/workflows/release.yml`, which runs **the same script** with
`--from-tag --skip-ci --execute` on a runner. So step 2 will race the workflow and one of the two will find the
release already exists. Pick one. Prefer the workflow once it has worked at least once, and until then use
`--execute` here where you can see it fail.

Then, and only then, the scoop bucket:

```bash
# In the bucket repository, not this one. The manifest is already filled in:
cp build.claude/release/v0.1.0/scoop/atrium.json <bucket>/bucket/atrium.json
git add bucket/atrium.json && git commit -m "atrium 0.1.0" && git push

# Then, on any Windows machine:
scoop bucket add dovholuknf https://github.com/dovholuknf/scoop-bucket
scoop install atrium
```

That last pair is the real test of the release shape. If the archive layout or the checksum file is wrong, this
is where it shows, and it shows to you rather than to a stranger.

### The toolchain for a room

A room needs go, node and, on Windows, a real Git for Windows and pwsh 7 before a worker there can build atrium and
run `go test`. `scripts/room-toolchain.ps1 <user@host|local> [-Check]` installs them into the remote home over ssh,
with no admin, checks each download against the publisher sha256, and records the folders to put in front of PATH.
It changes nothing that is already good enough and never restarts a room. See `docs/changes/fabric-1-toolchain.md`
for how a rooms start reads the record, including the one change `provision-room.ps1` needs on Windows.

`-Profile c` (default none, so nothing above changes) adds the C build toolchain for openziti/ziti-sdk-c on Windows: MSYS2
mingw with gcc, cmake, ninja, openssl and pkgconf, its `mingw64\bin` on the PATH record, git identity and Git Credential
Manager access, vcpkg with the `x64-mingw-static` triplet, a ziti-sdk-c checkout and a `CMakeUserPresets.json` with the
`cwdming` preset. A step that needs a person (admin icacls, an interactive GitHub login, a git identity) is `needs-human`
and the run ends with exit code 6 and the commands to run. The code is `scripts/room-toolchain-c.ps1`, the usage is in the
header of `room-toolchain.ps1`, and `scripts/test-room-toolchain-c.ps1` runs the pure functions, every payload and a
simulated Windows room on any machine with pwsh 7. See `docs/changes/f-c-toolchain.md` for what was and was not proven
off Windows.
