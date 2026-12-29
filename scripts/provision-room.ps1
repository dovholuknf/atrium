# Make a machine an atrium room of this hub, over ssh, with no admin or sudo.
#
#   pwsh -File scripts\provision-room.ps1 user@host
#   pwsh -File scripts\provision-room.ps1 user@host -Name lab1 -Runners claude,codex
#   pwsh -File scripts\provision-room.ps1 user@host -Install claude
#   pwsh -File scripts\provision-room.ps1 user@host -Remove
#
# Run it on the machine that runs the hub. It finds the hub from the running `atrium run` process, detects the remote OS
# and arch, puts a matching atrium in the remote home folder, joins that machine's room to the hub over whatever the hub
# links over (direct, ziti or zrok), starts the room, and checks the runners asked for. Run it again and it changes only
# what is not already right. `-Remove` undoes what it did.
#
# One room per machine. A machine that is already a room, or that runs an atrium this script did not put there, is
# refused.
#
# The binary is the release on GitHub (dovholuknf/atrium) that matches the remote, checked against the release's
# checksums.txt. With no release, no -Version and a checkout around the script, it prints `fetch warn` and builds from
# the checkout.
# `-FromCheckout` is the explicit form. A named -Version that is missing fails.
#
# -Restart [-Yes] [-Force] stops the room and starts it again the way it was started: `room --detach`, or the platform's
# own verb for a logon task, systemd user unit or LaunchAgent. It prints the plan and changes nothing unless -Yes. It
# refuses (exit 9) while a card is mid-turn or waiting on a permission, unless -Force. Idle live cards are parked and
# resumed. It refuses (exit 10) when the supervisor has the room switched off. The stop is `atrium stop` and a wait of
# up to 40s for the room's ports (default 7781 and 7777, or `ports` in the manifest) to close, never a kill. The start
# is pinned to the state directory the join used (`statedir` in the manifest), so it comes back as the same room. Step
# lines: restart-mode, restart-cards, stop, start, attach.
#
# `auth` runs `claude auth status` on the remote. Not signed in is a `warn` carrying the command the operator runs once,
# `ssh -t <target> claude auth login`. It never reads or carries a credential. `smoke` then launches a small claude
# worker on the room through the hub (`-SmokeCwd`, `-SmokeTo`, `-SmokeTimeout` 180), waits for its report to hold a
# nonce, exits the card and confirms it left. It is skipped when auth warned, or with `-NoSmoke`. `-SmokeOnly` runs just
# these two against a room already provisioned, and changes nothing on it.
#
# Autostart is the default for a new provision: the logon task, systemd user unit or LaunchAgent. On Windows the task's
# action is `room --detach`, after ~\.atrium\toolchain\room-env.ps1 when it exists. `-NoAutostart` starts the room in
# the background and registers nothing, so it runs until the machine restarts or the user logs out. A rerun keeps the
# mode the manifest records, and `-Autostart` on a rerun registers it. `-Linger` (Linux, with autostart) keeps the room
# running after logout.
#
# The Windows logon task is Interactive, so `schtasks /Run` does nothing until someone is logged in (last result
# 267011). Then the room is started with `room --detach`, which outlives the ssh session, and the step is `start warn
# <reason>`. Only a failed `room --detach` too is `start fail` and exit 3. See scripts/room-start.ps1.
#
# The git step is room-git.ps1 init. A Windows remote with no git gets MinGit: the latest release or `-GitVersion
# 2.56.0`, SHA256 checked, unpacked to ~\.local\git with its cmd folder on the user Path. macOS and Linux print the
# install command. See
# scripts/room-git.ps1 and scripts/room-mingit.ps1.
#
# `toolchain` runs room-toolchain.ps1 -Tools git,pwsh,go,node before the join and the start, in the remote user's home
# with no admin. The room reads PATH once at start, so a room already up needs `atrium stop` and a start to see them. A
# failure is `toolchain warn` plus the rerun line. `-NoToolchain` skips it.
#
# A smoke that does not report prints the card's last screen lines under the fail line, and names the fix it knows. A
# claude with no atrium-control tools means the `mcp` step never ran: rerun without -SmokeOnly.
#
# `-User agents` says the account the room must run as. It is checked over the ssh login and never created, because that
# needs admin. A missing account prints the one command an administrator runs and stops with exit 11. An account that
# exists but is not the ssh login is exit 1: target `agents@host`.
#
# On a new machine, one with no manifest and no room.json, the account must be agents even with no -User. A machine that
# already is a room is left alone. `-KeepAccount` opts out. Then `shared-folder` makes C:\Users\Public\atrium,
# /Users/Shared/atrium or /srv/atrium, or fails with exit 12 and the one command an administrator runs, having changed
# nothing. Clones go under it (room-git.ps1 init -GitRoot). `-NoSharedFolder` keeps them in ~/git. After the join,
# `atrium room set git_root` on the remote points the room at it (`git-root`, a `warn` with the command when the room is
# already running). `-Check` runs the steps up to here read only and ends.
#
# `-WorkRoot V:\agents` keeps everything an agent writes on the work drive and takes the place of the shared folder:
# <work>\git (git_root, scm_root and the clones with their -worktrees folders), <work>\reviews (reviews_root),
# <work>\handoff (context_handoff_dir) and <work>\cache for npm, go (GOMODCACHE and GOCACHE), pip and cargo, written as
# each tool's own user file. The room's own atrium does all of it: this script writes a room.yaml
# (scripts/room-spec.ps1) and runs `atrium room setup --spec -
# --plan` on the remote before anything is changed and `--apply` after the join (internal/roomspec has the rules). The
# account must be able to examine every parent of the root, or Claude Code raises a prompt nothing can answer. When it
# cannot, or the root cannot be made or written, the step is `work-root fail` with the lines an administrator runs and
# the exit is 13. A rerun keeps the recorded root. -Check reports the same read only, and advises a work root on a
# Windows box with a second fixed drive. This machine's atrium refuses a bad root for the room's OS first (`room setup
# --validate`, no ssh). With no work root the room.yaml is the agent pack alone.
#
# The agent pack is installed only when -AgentPackRepo names one: its agents and skills (branch -AgentPackBranch main),
# claude/agents/*.md and claude/skills/<name>/, as real files in the account's ~/.claude, with the commit recorded in
# ~/.claude/atrium-agent-pack.json. They come from the hub's own mirror, cloned whole here and sent as a tarball
# (`--pack-dir`), because the room's /git/hub forwarder is tokenized per card and no card exists yet. A failed pack is a
# warn and never an exit code.
# -Remove leaves the work root and the pack.
#
# `account-rights` (a provision run only) says so when the ssh login, which is the account the room runs as, is an
# administrator or the operator's own everyday account (see scripts/room-account.ps1, -OperatorAccount). It is a `warn`
# naming the reason and docs/room-accounts.md. -IAcceptRunningAsMe makes it `ok accepted by the operator`.
# -RequireDedicatedAccount makes it a `fail` and exit 6, and so does a probe that cannot tell.
#
# On a Windows room, scripts/room-defender.ps1 runs after the clone: it sets GOTMPDIR inside the Go cache and excludes
# the build and room folders from real-time protection when the login is elevated, else it prints the one line an
# administrator pastes.
# `-NoDefender` skips it. -Remove does not undo it.
#
# The `folders` step runs `atrium room folders allow <dir>...` on the remote, after the clone and before `auth`. The
# room launches only in its allowed folders (`browse_roots`), and claude's folder trust is written for each, so no
# launch sits at the trust dialog. A new provision allows the room's clone, its `<clone>-worktrees` folder and
# WORKTREE_ROOT when the room has one. `-AllowedFolders /srv/work,C:/work` allows those instead, absolute paths only,
# `~/` accepted. A rerun changes nothing unless -AllowedFolders is given, and then adds to the list, recorded as
# `allowed_folders` in the manifest. An atrium without the verb, or a folder the room skips, is a `warn`. -Remove leaves
# the setting alone. After the smoke card, `smoke-outside` launches one outside the list and expects the room to refuse
# it, and says `skip` when the list is not enforced or the verb is missing.
#
# The smoke folder is the room's clone, else the path from this repository's git remote for the room, else
# `~/.atrium/smoke`. Never the home. When it is outside an enforced list, the smoke runs in the first allowed folder and
# says so. A -SmokeCwd outside the list is a `warn` and no smoke card.
#
# One line per step:
#
#   provision <step> <status> <detail>
#
# where status is `ok` (already right, nothing changed), `done` (changed now),
# `skip`, `warn` or `fail`. The last line is `provision done ok` or
# `provision done fail <code>`. Anything else on stdout is not a step line.
#
# EXIT CODES
#   0  provisioned, attached, every runner starts
#   1  a local problem: bad arguments, no hub found, no release, the build failed
#   2  ssh could not reach the target, or its OS is not one this covers
#   3  a remote install step failed: binary, autostart or start
#   4  the join failed, or the room did not attach to the hub
#   5  installed and attached, but a runner is missing, does not start, or would not install
#   6  refused: the remote is already a room, or runs an atrium this script did not install, or -RequireDedicatedAccount
#      and the room's account is an administrator or the operator's own
#   7  the overlay needs a credential only the operator can give: see the fail line
#   8  installed and attached, but the smoke card did not report
#   9  -Restart refused: a card is mid-turn or waiting on a permission, or the
#      cards could not be read. -Force goes ahead. Nothing was stopped
#  10  -Restart refused: the room's supervisor has it switched off (a sticky
#      stop), which a start would not undo. `service start` is the fix. Nothing
#      was stopped
#  11  -User names an account that does not exist on the remote. The line prints the
#      command to create it, which this never runs. Nothing was changed
#  12  the shared folder is missing or not writable for the ssh login. The line prints the command an administrator
#      runs. Nothing was changed
#  13  the work root is not usable by the room's account: a parent folder it cannot examine, or a root it cannot make or
#      write. The lines an administrator runs are printed. Nothing else was changed
#  (-Restart also uses 3 for a stop or start that did not work, 4 for a room
#  that did not come back attached, and 6 for a machine this did not provision)
#
# Credentials: atrium names the command that holds a credential and never holds somebody else's.
#   ssh    this names the ssh command and holds no key. ssh runs with BatchMode, so
#          a target that wants a password fails at once rather than at a prompt.
#   direct the room's single-use join string, minted for this run, good for an hour.
#   ziti   an enrollment JWT for the remote, from the operator's own network: a file
#          (-ZitiJwt) or a command the operator names (-ZitiJwtCommand). It goes to
#          the remote, is enrolled there with the key made there, and is deleted.
#   zrok   the remote needs its own `zrok2 enable`, which takes the operator's
#          account token. This never carries that token. It says what to run.
#
# What goes where on the remote:
#   Windows  ~\.atrium\bin\atrium.exe
#   Linux    ~/.local/bin/atrium
#   macOS    ~/.local/bin/atrium
#   all      ~/.atrium/room (key, certificate or ziti identity, room.log),
#            ~/.atrium/atrium.db, ~/.atrium/provision/manifest.json
#   autostart adds a logon task `atrium` (RunLevel Limited), a systemd user unit
#            atrium.service, or a LaunchAgent io.github.dovholuknf.atrium, and
#            their scripts under ~/.atrium/provision
#   -Install adds the runner where its own installer puts it, usually ~/.local.
#            codex needs codex-code-mode-host and codex-resources beside it. With node and npm on the login PATH:
#            `npm install -g --prefix ~/.local @openai/codex`. Without: the whole codex-package release in
#            ~/.local/share/codex/<version>, with a `codex` wrapper (a .cmd on Windows) in ~/.local/bin. -Remove deletes
#            only what the `installed=` lines named.
#
# A bare -SmokeTo (no @) gets `@<this side's room>` from $env:ATRIUM_ROOM, since the remote room cannot find a handle
# without one.
#
# The manifest records what was already there before the first run, so -Remove
# deletes only what this script created and leaves anything older alone.

param(
    # The ssh destination: user@host, or a Host alias from ssh config.
    [string] $Target,
    # What the hub calls the room. Default: the remote machine's hostname.
    [string] $Name,
    # The runners that must be present on the remote and answer --version.
    [string[]] $Runners = @('claude'),
    # Runners to fetch from their vendor and install on the remote, if missing.
    # Opt in only: see the trust warning it prints. Knows claude and codex.
    [string[]] $Install = @(),
    # Undo everything a previous run did, on the remote and on the hub.
    [switch] $Remove,
    # Stop the room tidily and start it again, the way it was started. Prints the
    # plan and changes nothing unless -Yes. -Force goes ahead over live cards.
    [switch] $Restart,
    [switch] $Yes,
    [switch] $Force,
    # The account the room must run as, for example agents. Checked, never created: see "the account".
    [string] $User,
    # A NEW machine must be provisioned as agents: see "the agents account". -KeepAccount is the explicit opt-out, for a
    # machine that runs under another account (sg3 on claude), and -NoSharedFolder keeps the clones in ~/git.
    [switch] $KeepAccount,
    [switch] $NoSharedFolder,
    # An absolute folder on the work drive, such as V:\agents: the clones, reviews, hand-offs and the tool caches all go under
    # it, nothing of them on the system drive. See "the work root". Takes the place of the shared folder.
    [string] $WorkRoot,
    # The operator's agents and skills are installed from the hub's mirror of -AgentPackRepo into the account's ~/.claude,
    # only when one is named and not -NoAgentPack. See "the agent pack".
    [switch] $NoAgentPack,
    [string] $AgentPackRepo = '',
    [string] $AgentPackBranch = 'main',
    # Read only: the account and shared folder steps say what they find and what they would do, then the run ends.
    [switch] $Check,
    # The account's rights, see "the account's rights". The operator's own accounts: name, DOMAIN\name or name@host.
    [string[]] $OperatorAccount = @(),
    [switch] $IAcceptRunningAsMe,
    [switch] $RequireDedicatedAccount,

    # Build the binary from this checkout instead of fetching a release.
    [switch] $FromCheckout,
    # The release to fetch. Default: the latest.
    [string] $Version,
    # A prebuilt atrium for the remote's OS and arch, instead of either.
    [string] $Binary,

    # Autostart is on by default for a new provision. -NoAutostart starts the room in the background and registers
    # nothing. -Autostart on a rerun registers it for a room that was provisioned without.
    [switch] $Autostart,
    [switch] $NoAutostart,
    # Linux with autostart: turn on lingering so the room survives logout.
    [switch] $Linger,

    # Ziti hubs: the remote's enrollment JWT, as a file, or as a command that
    # prints one. `{name}` in the command becomes the room's name.
    [string] $ZitiJwt,
    [string] $ZitiJwtCommand,

    # The ssh and scp commands and any extra options for both (-i, -J, -o ...).
    # A port goes as `-o Port=2222`, because scp reads -p as something else.
    [string] $Ssh = 'ssh',
    [string] $Scp = 'scp',
    [string[]] $SshOption = @(),

    # The hub. Default: read from the running `atrium run` process. -HubAddr
    # picks one hub when more than one is running.
    [string] $HubExe,
    [string] $HubDir,
    [string] $Link,
    [string] $LinkAdvertise,
    [string] $HubAddr,

    # 'none' skips the git clone that room-git.ps1 makes by push. Anything else makes it.
    [string] $Repo = 'atrium',
    # A Windows room with no git gets MinGit, with no admin: the latest release, or this one (2.56.0). See "git on a bare Windows box".
    [string] $GitVersion,
    # Skip the Defender step on a Windows room: no exclusions, and GOTMPDIR left alone. See room-defender.ps1.
    [switch] $NoDefender,
    # Skip the toolchain step (go, Git for Windows with bash, pwsh, node). See room-toolchain.ps1.
    [switch] $NoToolchain,
    # The folders atrium may launch in on the room, absolute paths on the remote. Default for a new provision: the clone,
    # its -worktrees folder and WORKTREE_ROOT. A rerun changes nothing unless this is given. See "allowed folders".
    [string[]] $AllowedFolders = @(),

    # How long to wait for the room to show as attached on the hub, in seconds.
    [int] $AttachTimeout = 120,

    # The smoke card, last: a small claude worker on the room that reports back. -SmokeTo is who it atrium_says "smoke
    # ok <room> <nonce>" to, default the card running this script. -SmokeCwd is where on the remote it runs, default the
    # clone room-git.ps1 made. -SmokeOnly runs only auth and smoke against a room already provisioned, and changes
    # nothing on it.
    [switch] $NoSmoke,
    [switch] $SmokeOnly,
    [string] $SmokeTo,
    [string] $SmokeCwd,
    [int] $SmokeTimeout = 180,
    # Which runners get a smoke card: claude and codex have a case. Default, every
    # runner in -Runners and -Install.
    [string[]] $SmokeRunners = @()
)

$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
# UTF-8 WITHOUT A BOM for what is piped to ssh. A profile that sets $OutputEncoding with one puts EF BB BF in front of
# the sh script, and its first line then fails (`sh: 1: A=...: not found`).
$OutputEncoding = [Text.UTF8Encoding]::new($false)
if ($SmokeOnly -and ($Remove -or $NoSmoke)) { Write-Host 'provision args fail -SmokeOnly goes with neither -Remove nor -NoSmoke'; exit 1 }
if ($Autostart -and $NoAutostart) { Write-Host 'provision args fail -Autostart and -NoAutostart say opposite things'; exit 1 }
if ($Restart -and ($Remove -or $SmokeOnly -or $Autostart -or $NoAutostart -or $Install.Count -or $Binary -or $FromCheckout -or $Version)) {
    Write-Host 'provision args fail -Restart changes nothing but the running room, so it goes with none of -Remove, -SmokeOnly, -Autostart, -NoAutostart, -Install, -Binary, -FromCheckout, -Version'; exit 1
}
if (($Yes -or $Force) -and -not $Restart) { Write-Host 'provision args fail -Yes and -Force belong to -Restart'; exit 1 }
if ($IAcceptRunningAsMe -and $RequireDedicatedAccount) { Write-Host 'provision args fail -IAcceptRunningAsMe and -RequireDedicatedAccount say opposite things'; exit 1 }
if ($KeepAccount -and $User) { Write-Host 'provision args fail -KeepAccount and -User say opposite things'; exit 1 }
if (($Check -or $KeepAccount -or $NoSharedFolder) -and ($Remove -or $Restart -or $SmokeOnly)) {
    Write-Host 'provision args fail -Check, -KeepAccount and -NoSharedFolder belong to a provision run, not -Remove, -Restart or -SmokeOnly'; exit 1
}
if (($WorkRoot -or $NoAgentPack) -and ($Remove -or $Restart -or $SmokeOnly)) {
    Write-Host 'provision args fail -WorkRoot and -NoAgentPack belong to a provision run, not -Remove, -Restart or -SmokeOnly'; exit 1
}
if ($WorkRoot -and $NoSharedFolder) { Write-Host 'provision args fail -WorkRoot takes the place of the shared folder, so it goes with no -NoSharedFolder'; exit 1 }
if ($AllowedFolders.Count -and ($Remove -or $Restart -or $SmokeOnly)) {
    Write-Host 'provision args fail -AllowedFolders changes the room, so it goes with none of -Remove, -Restart, -SmokeOnly'; exit 1
}
$checkout = Split-Path -Parent $PSScriptRoot
$inCheckout = Test-Path (Join-Path $checkout 'go.mod')
$work = if ($inCheckout) { Join-Path $checkout 'build.claude/provision' } else { Join-Path ([IO.Path]::GetTempPath()) 'atrium-provision' }

# `pwsh -File` hands `-Runners claude,codex` over as one string, so commas split.
function Split-List { param($v) @($v | ForEach-Object { "$_" -split ',' } | ForEach-Object { $_.Trim() } | Where-Object { $_ }) }
$Runners = Split-List $Runners
$Install = Split-List $Install
$AllowedFolders = Split-List $AllowedFolders
. (Join-Path $PSScriptRoot 'room-folders.ps1')
. (Join-Path $PSScriptRoot 'room-spec.ps1')
. (Join-Path $PSScriptRoot 'room-account.ps1')
. (Join-Path $PSScriptRoot 'room-start.ps1')
# A -WorkRoot is judged by the room's own `atrium room setup` (exit 1, with its reason, before anything is changed), so only
# what cannot be written into a spec is refused here.
if ($PSBoundParameters.ContainsKey('WorkRoot') -and (-not $WorkRoot -or $WorkRoot -match '[\x00-\x1f\x7f]')) {
    Write-Host "provision args fail -WorkRoot '$WorkRoot' is empty or holds a control character"; exit 1
}
if (-not $AgentPackRepo) { $NoAgentPack = [switch]$true }
if (-not $NoAgentPack) {
    $why = Test-PackArg $AgentPackRepo $AgentPackBranch
    if ($why) { Write-Host "provision args fail $why"; exit 1 }
}
$operators = @(Get-OperatorList (Split-List $OperatorAccount))
foreach ($o in $operators) { $why = Test-OperatorArg $o; if ($why) { Write-Host "provision args fail $why"; exit 1 } }
foreach ($f in $AllowedFolders) {
    $why = Test-FolderArg $f
    if ($why) { Write-Host "provision args fail -AllowedFolders '$f' $why"; exit 1 }
}

# ── output ──────────────────────────────────────────────────────────────────

function Step {
    param([string] $step, [string] $status, [string] $detail = '')
    $line = "provision $step $status"
    if ($detail) { $line += " $detail" }
    Write-Host $line
}

# Finish ends the run with the last line and the exit code.
function Finish {
    param([int] $code)
    if ($code -eq 0) { Step 'done' 'ok' } else { Step 'done' 'fail' "$code" }
    exit $code
}

# Fail prints the step's fail line, any output worth seeing indented under it,
# and ends the run.
function Fail {
    param([string] $step, [int] $code, [string] $detail, $output)
    Step $step 'fail' $detail
    if ($output) { $output | ForEach-Object { Write-Host "    $_" } }
    Finish $code
}

if (-not $Target) {
    Write-Host 'usage: provision-room.ps1 <user@host> [-Name room] [-Runners claude,codex] [-Install claude] [-NoAutostart] [-User name] [-Remove]'
    exit 1
}

# ── talking to the remote ───────────────────────────────────────────────────

$sshBase = @('-o', 'BatchMode=yes', '-o', 'ConnectTimeout=25') + $SshOption

# scp from beside ssh, when it was not named. On Windows the first scp on PATH is often Git's, which runs its own ssh
# with a different config and agent.
if (-not $PSBoundParameters.ContainsKey('Scp')) {
    $sshPath = (Get-Command $Ssh -CommandType Application -ErrorAction SilentlyContinue |
        Select-Object -First 1).Source
    if ($sshPath) {
        $sib = Get-ChildItem -LiteralPath (Split-Path -Parent $sshPath) -Filter 'scp*' -ErrorAction SilentlyContinue |
            Where-Object { $_.BaseName -eq 'scp' } | Select-Object -First 1
        if ($sib) { $Scp = $sib.FullName }
    }
}

# Remote results come back as key=value lines, so they are read the same way on every OS.
. (Join-Path $PSScriptRoot 'room-common.ps1')

# Invoke-Remote runs one script on the remote and returns its output and exit code.
#
# Windows gets -EncodedCommand, because the ssh server's default shell may be cmd, Windows PowerShell or pwsh, and each
# quotes differently. Progress is silenced inside, or Windows PowerShell writes CLIXML progress records to a redirected
# stderr.
#
# Unix gets the script on stdin to `sh -s`, so nothing in it meets the login shell's quoting or a command line.
#
# Windows scripts get Sch and Get-AT, because the ScheduledTask cmdlets go through CIM, which a session over ssh is
# denied. Get-AT is what the atrium logon task runs, or nothing.
$winHelpers = @'
function Sch { $ErrorActionPreference = 'Continue'; & schtasks.exe @args 2>&1 }
function Get-AT { $x = Sch /Query /TN atrium /XML; if ($LASTEXITCODE -eq 0) { $e = ([xml](($x | ForEach-Object { "$_" }) -join "`n")).Task.Actions.Exec; "$($e.Command) $($e.Arguments)".Trim() } }
'@
#
# $StopUrl is where `atrium stop` goes, in every script that stops the room. Get-StopUrl reads it from the manifest's
# `ports` (the first is the room's own board), else the default 7781. It is read on every call, since the manifest is
# loaded after the first.
function Get-StopUrl {
    $p = if ($script:manifest -and $script:manifest.ports) { @($script:manifest.ports)[0] } else { $null }
    if ("$p" -notmatch '^\d{1,5}$') { $p = 7781 }
    "http://127.0.0.1:$p"
}
function Invoke-Remote {
    param([string] $script)
    if ($script:remoteOS -eq 'windows') {
        $pre = "`n$(if ($script -match '\b(Sch|Get-AT)\b') { $winHelpers })`n" +
            "`$A = Join-Path `$HOME '.atrium'; `$Bin = Join-Path `$A 'bin\atrium.exe'; `$StopUrl = '$(Get-StopUrl)'`n" +
            "`$P = Join-Path `$A 'provision'; `$M = Join-Path `$P 'manifest.json'`n" +
            "`$L = Join-Path `$env:LOCALAPPDATA 'atrium'`n"
        Invoke-RemoteScript -Script $script -Target $Target -Os 'windows' -WinPrefix $pre
    } else {
        $pre = "A=`"`$HOME/.atrium`"; Bin=`"`$HOME/.local/bin/atrium`"; StopUrl='$(Get-StopUrl)'`n" +
            "P=`"`$A/provision`"; M=`"`$P/manifest.json`"`n" +
            # Where the room writes its address and lastdb.json. internal/daemon/whereami.go.
            "if [ `"`$(uname -s)`" = Darwin ]; then L=`"`$HOME/Library/Caches/atrium`"; " +
            "else L=`"`${XDG_RUNTIME_DIR:-`${XDG_STATE_HOME:-`$HOME/.local/state}}/atrium`"; fi"
        Invoke-RemoteScript -Script $script -Target $Target -Os 'unix' -UnixPrefix $pre
    }
}

function Copy-ToRemote {
    param([string] $local, [string] $remote)
    $out = & $Scp @sshBase -q $local "${Target}:$remote" 2>&1
    [pscustomobject]@{ Out = @($out | ForEach-Object { "$_" }); Code = $LASTEXITCODE }
}


# ── the hub, which is this machine ──────────────────────────────────────────

# Find-Hub reads the running hub's own command line, so the join string names the address rooms really dial and the
# store the hub really uses. A parameter overrides any of it.
function Find-Hub {
    $lines = @()
    if ($IsWindows -or $env:OS -eq 'Windows_NT') {
        $lines = @(Get-CimInstance Win32_Process -Filter "Name='atrium.exe'" |
            Where-Object { $_.CommandLine -match '\s+"?run"?(\s|$)' } |
            ForEach-Object { [pscustomobject]@{ Cmd = $_.CommandLine; Exe = $_.ExecutablePath } })
    } else {
        $lines = @(& ps -eo args 2>$null | Where-Object { $_ -match '(^|/)atrium\s+run(\s|$)' } |
            ForEach-Object { [pscustomobject]@{ Cmd = $_; Exe = ($_ -split '\s+')[0] } })
    }
    $flag = {
        param($cmd, $n)
        # A quoted value may hold spaces. An unquoted one ends at the first.
        if ($cmd -and $cmd -match "--$n[ =](?:`"([^`"]*)`"|(\S+))") {
            if ($Matches[1]) { $Matches[1] } else { $Matches[2] }
        } else { $null }
    }
    $hubs = @($lines | ForEach-Object {
        [pscustomobject]@{
            Exe       = $_.Exe
            Dir       = & $flag $_.Cmd 'atrium-dir'
            Link      = & $flag $_.Cmd 'link'
            Advertise = & $flag $_.Cmd 'link-advertise'
            Addr      = & $flag $_.Cmd 'addr'
            Transport = & $flag $_.Cmd 'transport'
            Service   = & $flag $_.Cmd 'atrium-service'
        }
    })
    if ($HubAddr) { $hubs = @($hubs | Where-Object { $_.Addr -eq $HubAddr }) }
    $hubs | Select-Object -First 1
}

function Invoke-Hub {
    param([string[]] $hubArgs)
    $all = $hubArgs
    if ($HubDir) { $all += @('--atrium-dir', $HubDir) }
    $out = & $HubExe @all 2>&1
    [pscustomobject]@{ Out = @($out | ForEach-Object { "$_" }); Code = $LASTEXITCODE }
}

# Get-HubRoom is this hub's line for one room, or $null.
function Get-HubRoom {
    param([string] $room)
    $r = Invoke-Hub @('rooms', 'ls')
    $r.Out | Where-Object { $_ -match "^$([regex]::Escape($room))\s" } | Select-Object -First 1
}

# Select-JoinTransport picks the one transport a room joins over. $served is the list on the hub's command line. In
# order:
#
#   1. a hub that serves one transport: that one.
#   2. what room.json says the remote joined over, when the hub serves it, so a rerun, -SmokeOnly and -Restart need no
#      -ZitiJwt again. Moving it takes -Remove first.
#   3. ziti, when the operator gave -ZitiJwt or -ZitiJwtCommand and the hub serves it. A room on another subnet cannot
#      dial the hub's direct link.
#   4. what the manifest records, when the hub serves it: a run that wrote the manifest and failed before the join.
#   5. direct when the hub serves it, else the first.
#
# It answers the transport and, when it was not plain rule 1 or 5, why, for the hub step's line.
function Select-JoinTransport {
    param([string] $served, [bool] $zitiAsked, [string] $joined, [string] $recorded)
    $tl = @("$served" -split ',' | ForEach-Object { $_.Trim() } | Where-Object { $_ })
    if ($tl.Count -eq 0) { return [pscustomobject]@{ Transport = 'direct'; Why = $null } }
    if ($tl.Count -eq 1) { return [pscustomobject]@{ Transport = $tl[0]; Why = $null } }
    $all = $tl -join ','
    if ($joined -and $joined -in $tl) {
        $why = "the hub serves $all, and the room already joined over $joined"
        if ($zitiAsked -and $joined -ne 'ziti') { $why += '. the JWT is not used: -Remove the room first to move it to ziti' }
        return [pscustomobject]@{ Transport = $joined; Why = $why }
    }
    if ($zitiAsked -and 'ziti' -in $tl) {
        return [pscustomobject]@{ Transport = 'ziti'; Why = "the hub serves $all, and a ziti JWT was given" }
    }
    if ($recorded -and $recorded -in $tl) {
        return [pscustomobject]@{ Transport = $recorded; Why = "the hub serves $all, and the manifest records $recorded" }
    }
    $t = if ('direct' -in $tl) { 'direct' } else { $tl[0] }
    [pscustomobject]@{ Transport = $t; Why = $null }
}

# Get-StaleHubTransport reads the hub's `rooms ls` line for a room. When the room never connected and the hub holds it
# over another transport than $transport, it answers that other transport, else $null. `rooms token` mints over the
# transport the hub holds, so such an entry has to be added again. A room that has connected is never answered here.
function Get-StaleHubTransport {
    param([string] $line, [string] $transport)
    if (-not $line -or $line -notmatch 'never connected') { return $null }
    $held = @($line.Trim() -split '\s+')[1]
    if ($held -and $held -ne $transport) { $held } else { $null }
}

# Get-HubLog names where the hub's log is, for an attach that did not happen. The hub's stderr goes wherever whoever
# started it sent it, so this is the live layout's `hub.err` beside the hub dir when there is one.
function Get-HubLog {
    if ($HubDir) {
        $f = Join-Path (Split-Path -Parent $HubDir) 'hub.err'
        if (Test-Path $f) { return "the hub's log is $f" }
    }
    "the hub's log is wherever its stderr goes"
}

# ── 1. reach the target and learn what it is ────────────────────────────────

# The probe has to work before the shell is known. `uname` answers on Linux and macOS, and on Windows only when Git for
# Windows put one on PATH, which says MINGW or MSYS. Anything else is tried as Windows.
$script:remoteOS = $null
$probe = & $Ssh @sshBase $Target 'uname -sm' 2>&1
$probeCode = $LASTEXITCODE
if ($probeCode -eq 255) {
    Fail 'ssh' 2 "cannot reach $Target over ssh" $probe
}
Step 'ssh' 'ok' $Target

$arch = $null
$os = $null
$probeText = ($probe | ForEach-Object { "$_" }) -join ' '
if ($probeCode -eq 0 -and $probeText -match '^(Linux|Darwin)\s+(\S+)') {
    $os = if ($Matches[1] -eq 'Linux') { 'linux' } else { 'darwin' }
    $arch = $Matches[2]
    $script:remoteOS = $os
    $hn = Invoke-Remote 'uname -n'
    $remoteHost = ($hn.Out | Select-Object -First 1)
} else {
    $script:remoteOS = 'windows'
    $os = 'windows'
    $r = Invoke-Remote @'
"arch=$(if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE })"
"host=$env:COMPUTERNAME"
'@
    if ($r.Code -ne 0) { Fail 'os' 2 'not Linux, macOS or Windows PowerShell' ($probe + $r.Out) }
    $kv = ConvertFrom-KeyValue $r.Out
    $arch = $kv.arch
    $remoteHost = $kv.host
}
$goarch = switch -Regex ($arch) {
    '^(x86_64|amd64|AMD64)$' { 'amd64' }
    '^(aarch64|arm64|ARM64)$' { 'arm64' }
    default { $null }
}
if (-not $goarch) { Fail 'os' 2 "$os on $arch, which atrium is not built for" }
Step 'os' 'ok' "$os $goarch $remoteHost"

# ── the account, when one was asked for ─────────────────────────────────────

# Never creates an account, because that needs admin. -User names the account the room must run as. When it is not there
# this prints the one command the operator runs and stops with 11. An account that exists but is not the ssh login is a
# mistake in the target.
function Get-CreateAccountCommand {
    param([string] $os, [string] $user)
    switch ($os) {
        'windows' { "net user $user /add" }
        'darwin'  { "sysadminctl -addUser $user" }
        default   { "sudo useradd -m $user" }
    }
}
function Test-Account {
    param([string] $User, [bool] $byDefault)
    $q = switch ($os) {
        'windows' { "net user $(Quote-Ps $User) 2>&1 | Out-Null; if (`$LASTEXITCODE -eq 0) { 'exists=True' } else { 'exists=False' }`n'login=' + `$env:USERNAME" }
        'darwin'  { "if dscl . -read /Users/$(Quote-Sh $User) >/dev/null 2>&1; then echo exists=True; else echo exists=False; fi; echo login=`$(id -un)" }
        default   { "if id $(Quote-Sh $User) >/dev/null 2>&1; then echo exists=True; else echo exists=False; fi; echo login=`$(id -un)" }
    }
    $acct = ConvertFrom-KeyValue (Invoke-Remote $q).Out
    if ($acct.exists -ne 'True') {
        Step 'account' 'fail' "$User does not exist on $remoteHost. this never creates an account. an administrator runs: $(Get-CreateAccountCommand $os $User)"
        Finish 11
    }
    if ($acct.login -and $acct.login -ne $User) {
        $or = if ($byDefault) { ", or pass -KeepAccount to run the room as $($acct.login)" } else { '' }
        Fail 'account' 1 "$User exists, and $Target logs in as $($acct.login). target $User@<host> so the room runs as $User$or"
    }
    Step 'account' 'ok' "$User, the account this room runs as"
}
if ($User) { Test-Account $User $false }

# A new machine, one with no manifest and no room.json, must be provisioned as agents: the same check as -User. A
# machine that already is a room is left alone, and -KeepAccount opts out. Returns $true for a new machine that is to
# get the shared folder.
function Invoke-LocalAiCheck {
    if ($User) { return -not ($manifest -or $state.joinedroom) }
    if ($KeepAccount) { Step 'account' 'skip' '-KeepAccount, so the room runs as the ssh login and agents is not checked'; return $false }
    if ($manifest -or $state.joinedroom) {
        $who = (ConvertFrom-KeyValue (Invoke-Remote $(if ($os -eq 'windows') { "'login=' + `$env:USERNAME" } else { 'echo login=$(id -un)' })).Out).login
        Step 'account' 'skip' "already provisioned$(if ($who) { " under $who" }), left alone. agents applies to new machines only"
        return $false
    }
    Test-Account 'agents' $true
    $true
}

# The rights of the account the room runs as, see "the account's rights". Read only.
if (-not ($Remove -or $Restart -or $SmokeOnly)) {
    $acctKind = switch ($os) { 'windows' { 'windows' } 'darwin' { 'mac' } default { 'linux' } }
    $ar = Invoke-AccountProbe $os $Ssh $sshBase $Target
    $av = Get-AccountResult $ar.Out $ar.Code $acctKind $remoteHost (Get-LocalIdentity) $operators $false ([bool]$IAcceptRunningAsMe) ([bool]$RequireDedicatedAccount)
    Step 'account-rights' $av.Status $av.Detail
    if ($av.Refuse) { Finish 6 }
}

# ── 2. the hub ──────────────────────────────────────────────────────────────

$hub = Find-Hub
if (-not $hub) { $hub = [pscustomobject]@{} }
if (-not $HubExe) { $HubExe = if ($hub.Exe) { $hub.Exe } else { (Get-Command atrium -ErrorAction SilentlyContinue).Source } }
if (-not $HubDir) { $HubDir = $hub.Dir }
if (-not $HubAddr) { $HubAddr = if ($hub.Addr) { $hub.Addr } else { '127.0.0.1:7778' } }
if (-not $HubExe) { Fail 'hub' 1 'no running hub and no atrium on PATH. pass -HubExe' }
$zitiService = if ($hub.Service) { $hub.Service } else { 'atrium-hub' }
if (-not $Link) { $Link = if ($hub.Link) { $hub.Link } else { '127.0.0.1:7779' } }
if (-not $LinkAdvertise) { $LinkAdvertise = $hub.Advertise }

# ── 3. what the remote already has ──────────────────────────────────────────

$stateScript = if ($os -eq 'windows') {
@'
if ($A) { 'preamble=ok' }
"atriumdir=$(Test-Path $A)"
"bindir=$(Test-Path (Split-Path -Parent $Bin))"
"locdir=$(Test-Path $L)"
"bin=$(Test-Path $Bin)"
if (Test-Path $Bin) { "binsha=$((Get-FileHash $Bin -Algorithm SHA256).Hash.ToLower())" }
"db=$(Test-Path (Join-Path $A 'atrium.db'))"
"roomdir=$(Test-Path (Join-Path $A 'room'))"
$rj = Join-Path $A 'room\room.json'
if (Test-Path $rj) {
    $j = Get-Content $rj -Raw | ConvertFrom-Json
    "joinedroom=$($j.room)"; "joinedhub=$($j.hub)"; "joinedtransport=$($j.transport)"; "joinedservice=$($j.service)"
}
$svc = Get-AT
if ($svc) { "service=$svc" }
if (Test-Path $M) { "manifest=$((Get-Content $M -Raw) -replace '\r?\n', ' ')" }
"zrokenv=$(Test-Path (Join-Path $HOME '.zrok2\environment.json'))"
foreach ($port in 7781, 7778) {
    try { $null = Invoke-RestMethod "http://127.0.0.1:$port/v1/health" -TimeoutSec 3; "up$port=True" } catch { "up$port=False" }
}
'@
} else {
@'
tf() { if [ -e "$1" ]; then echo True; else echo False; fi; }
if [ -n "$A" ]; then echo "preamble=ok"; fi
echo "atriumdir=$(tf "$A")"
echo "bindir=$(tf "$(dirname "$Bin")")"
echo "locdir=$(tf "$L")"
echo "bin=$(tf "$Bin")"
if [ -f "$Bin" ]; then
  if command -v sha256sum >/dev/null 2>&1; then s=$(sha256sum "$Bin"); else s=$(shasum -a 256 "$Bin"); fi
  echo "binsha=${s%% *}"
fi
echo "db=$(tf "$A/atrium.db")"
echo "roomdir=$(tf "$A/room")"
rj="$A/room/room.json"
if [ -f "$rj" ]; then
  for k in room hub transport service; do
    v=$(sed -n 's/.*"'"$k"'": *"\([^"]*\)".*/\1/p' "$rj")
    echo "joined$k=$v"
  done
fi
u="$HOME/.config/systemd/user/atrium.service"
p="$HOME/Library/LaunchAgents/io.github.dovholuknf.atrium.plist"
if [ -f "$u" ]; then echo "service=$(grep '^ExecStart=' "$u")"; fi
if [ -f "$p" ]; then echo "service=$(grep 'exec ' "$p" | head -1)"; fi
if [ -f "$M" ]; then echo "manifest=$(tr '\n' ' ' < "$M")"; fi
echo "zrokenv=$(tf "$HOME/.zrok2/environment.json")"
for port in 7781 7778; do
  if command -v curl >/dev/null 2>&1 && curl -fsS -m 3 "http://127.0.0.1:$port/v1/health" >/dev/null 2>&1; then
    echo "up$port=True"; else echo "up$port=False"; fi
done
'@
}
$st = Invoke-Remote $stateScript
if ($st.Code -ne 0) { Fail 'state' 3 'could not read what the remote has' $st.Out }
$state = ConvertFrom-KeyValue $st.Out
# The preamble has to have run, or a room this script made reads as one it did not put there.
if ($state.preamble -ne 'ok') {
    Fail 'state' 3 'the remote script lost its first lines, so what it read cannot be trusted. a BOM or a remote profile in the way? try pwsh -NoProfile' $st.Out
}
$manifest = if ($state.manifest) { $state.manifest | ConvertFrom-Json } else { $null }
# What the manifest records as already there before the first run.
$preKeys = @('atriumdir', 'bindir', 'bin', 'db', 'roomdir', 'locdir', 'service')

# What the remote's room.json says it joined, in the same form as $hubId.
$joinedId = $null
if ($state.joinedroom) {
    $jt = if ($state.joinedtransport) { $state.joinedtransport } else { 'direct' }
    $joinedId = switch ($jt) { 'direct' { "direct:$($state.joinedhub)" } 'ziti' { "ziti:$($state.joinedservice)" } default { $jt } }
}

# Chosen here and not with the hub above, because a rerun takes it from room.json, then the manifest. See
# Select-JoinTransport.
$joinedTransport = if ($state.joinedroom) { $jt } else { $null }
$pick = Select-JoinTransport $hub.Transport ([bool] ($ZitiJwt -or $ZitiJwtCommand)) $joinedTransport "$($manifest.transport)"
$transport = $pick.Transport

switch ($transport) {
    'direct' {
        if (-not $LinkAdvertise) {
            if ($Link -match '^(127\.|localhost|\[::1\])') {
                Fail 'hub' 1 "the hub's link is on loopback ($Link), which no other machine can dial. start it with --link and --link-advertise"
            }
            $LinkAdvertise = $Link
        }
        $hubId = "direct:$LinkAdvertise"
        $says = "direct, rooms dial $LinkAdvertise"
    }
    'ziti' { $hubId = "ziti:$zitiService"; $says = "ziti, rooms dial the service $zitiService" }
    'zrok' { $hubId = 'zrok'; $says = 'zrok, rooms dial its private share' }
    default { Fail 'hub' 1 "the hub links over $transport, which this script does not know" }
}
if ($pick.Why) { $says += " ($($pick.Why))" }
# zrok takes most of a minute to let a new access dial a share, so its default wait is longer.
if ($transport -eq 'zrok' -and -not $PSBoundParameters.ContainsKey('AttachTimeout')) { $AttachTimeout = 180 }
try {
    $h = Invoke-RestMethod -Uri "http://$HubAddr/_hub/health" -TimeoutSec 5
    Step 'hub' 'ok' "$says, $($h.rooms) attached now"
} catch {
    Step 'hub' 'warn' "$says, but http://$HubAddr/_hub/health did not answer"
}

# Save-Manifest writes the manifest as it now stands, and makes the folders
# every later step writes into.
function Save-Manifest {
    $json = $script:manifest | ConvertTo-Json -Compress -Depth 5
    $s = if ($os -eq 'windows') {
        "New-Item -ItemType Directory -Force -Path (Split-Path -Parent `$Bin), `$P | Out-Null`n" +
        "[IO.File]::WriteAllText(`$M, $(Quote-Ps $json))"
    } else {
        "mkdir -p `"`$(dirname `"`$Bin`")`" `"`$P`"`ncat > `"`$M`" <<'EOF'`n$json`nEOF"
    }
    $r = Invoke-Remote $s
    if ($r.Code -ne 0) { Fail 'state' 3 'could not write the manifest' $r.Out }
}

# Where the room keeps its state, which is where `room join` wrote room.json: $WORKTREE_ROOT/hub when WORKTREE_ROOT is
# set, else ~/.atrium (StateDir in internal/daemon/daemon.go). A start whose environment differs from the join's finds
# no room.json, so a restart has to say which to use. Get-StateDirs asks the remote which candidates hold a room.json,
# and what WORKTREE_ROOT a login shell there would give.
function Get-StateDirs {
    $ps = if ($os -eq 'windows') {
@'
$w = $env:WORKTREE_ROOT
if (-not $w) { $w = [Environment]::GetEnvironmentVariable('WORKTREE_ROOT', 'User') }
if (-not $w) { $w = [Environment]::GetEnvironmentVariable('WORKTREE_ROOT', 'Machine') }
$c = @{ a = $A }; if ($w) { $c.w = Join-Path $w 'hub' }
"wtr=$w"
foreach ($k in $c.Keys) {
    $j = Join-Path $c[$k] 'room\room.json'
    "dir_$k=$($c[$k])"; "has_$k=$(Test-Path $j)"
    if (Test-Path $j) { "room_$k=$((Get-Content $j -Raw | ConvertFrom-Json).room)" }
}
'@
    } else {
@'
w=$("${SHELL:-/bin/sh}" -lc 'printf %s "$WORKTREE_ROOT"' </dev/null 2>/dev/null)
echo "wtr=$w"
probe() {
  echo "dir_$1=$2"
  if [ -f "$2/room/room.json" ]; then
    echo "has_$1=True"; echo "room_$1=$(sed -n 's/.*"room": *"\([^"]*\)".*/\1/p' "$2/room/room.json" | head -1)"
  else echo "has_$1=False"; fi
}
probe a "$A"
if [ -n "$w" ]; then probe w "$w/hub"; fi
'@
    }
    ConvertFrom-KeyValue (Invoke-Remote $ps).Out
}

# Resolve-StateDir picks the one to pin. The manifest's own record wins when it still holds room.json. Otherwise the one
# directory that does. Two, or none, is not guessed at.
function Resolve-StateDir {
    param($sd)
    $found = @('a', 'w' | Where-Object { $sd["has_$_"] -eq 'True' } | ForEach-Object { $sd["dir_$_"] })
    $rec = $script:manifest.statedir
    if ($rec -and ($found | Where-Object { $_ -eq $rec })) { return [pscustomobject]@{ Dir = $rec; Why = $null } }
    if ($found.Count -eq 1) { return [pscustomobject]@{ Dir = $found[0]; Why = $null } }
    if ($found.Count -eq 0) { return [pscustomobject]@{ Dir = $null; Why = 'no room.json under ~/.atrium or under WORKTREE_ROOT/hub' } }
    [pscustomobject]@{ Dir = $null; Why = "room.json is under both $($found -join ' and '), so which one the room uses is not known" }
}

# Set-ManifestStateDir records the resolved state directory at join time, and
# backfills a manifest written before it existed. Never a failure.
function Set-ManifestStateDir {
    if ($script:manifest.statedir) { return }
    $r = Resolve-StateDir (Get-StateDirs)
    if ($r.Dir) {
        $script:manifest | Add-Member -NotePropertyName statedir -NotePropertyValue $r.Dir -Force
        Save-Manifest
    }
}

# The shared folder, for a new machine: a local path that holds the repository clones, readable by the operator's
# account and by agents. When the ssh login may not make it the step fails with the one command an administrator runs,
# exit 12, having changed nothing. -Check only reports. Returns the path, or $null when there is to be none.
function Invoke-SharedFolder {
    param([bool] $newMachine, [string] $account)
    if (-not $newMachine -or $NoSharedFolder) {
        Step 'shared-folder' 'skip' $(if ($NoSharedFolder) { '-NoSharedFolder, so clones stay under ~/git' } else { 'already provisioned or -KeepAccount, so its clones stay where they are' })
        return $null
    }
    $dir = switch ($os) { 'windows' { 'C:\Users\Public\atrium' } 'darwin' { '/Users/Shared/atrium' } default { '/srv/atrium' } }
    $make = -not $Check
    $q = if ($os -eq 'windows') {
        "`$d = $(Quote-Ps $dir); `$mk = `$$make`n" + @'
if (-not (Test-Path -LiteralPath $d)) {
    'exists=False'
    if ($mk) { try { New-Item -ItemType Directory -Force -Path $d | Out-Null; 'made=True' } catch { 'made=False' } }
}
if (Test-Path -LiteralPath $d) {
    $t = Join-Path $d ".atrium-probe-$PID"
    try { [IO.File]::WriteAllText($t, 'x'); Remove-Item -LiteralPath $t -Force; 'writable=True' } catch { 'writable=False' }
}
'@
    } else {
        "d=$(Quote-Sh $dir); mk=$(if ($make) { 1 } else { 0 })`n" + @'
if [ ! -d "$d" ]; then
  echo exists=False
  if [ "$mk" = 1 ]; then if mkdir -p "$d" 2>/dev/null; then chmod 2775 "$d" 2>/dev/null; echo made=True; else echo made=False; fi; fi
fi
if [ -d "$d" ]; then if [ -w "$d" ]; then echo writable=True; else echo writable=False; fi; fi
'@
    }
    $k = ConvertFrom-KeyValue (Invoke-Remote $q).Out
    $fix = switch ($os) {
        'windows' { "mkdir $dir" }
        'darwin'  { "sudo mkdir -p $dir && sudo chown ${account}:staff $dir && sudo chmod 2775 $dir" }
        default   { "sudo install -d -o $account -g $account -m 2775 $dir" }
    }
    if ($k.exists -eq 'False' -and $Check) {
        Step 'shared-folder' 'warn' "$dir is missing on $remoteHost. a run without -Check makes it, and prints this when it may not: $fix"
        return $dir
    }
    if ($k.made -eq 'False') {
        Step 'shared-folder' 'fail' "$dir is missing and $Target may not make it. this never needs admin itself. an administrator runs: $fix"
        Finish 12
    }
    if ($k.writable -ne 'True') {
        Step 'shared-folder' 'fail' "$dir exists and $Target cannot write to it. an administrator runs: $fix"
        Finish 12
    }
    if ($k.made -eq 'True') { Step 'shared-folder' 'done' "$dir made, the folder the room's clones go under" }
    else { Step 'shared-folder' 'ok' "$dir, the folder the room's clones go under" }
    $dir
}

# The room's own setup (`atrium room setup`, internal/roomspec). Get-SetupYaml is the room.yaml, Invoke-RoomSetup runs
# it on the remote with --plan (reads, cannot write) or --apply, and Show-SetupRows prints what it said as step lines,
# `todo` as a warn and `human` as a fail, followed by the lines an administrator runs.
function Get-SetupYaml {
    $n = if ($Name) { $Name } elseif ($manifest) { "$($manifest.name)" } else { ($remoteHost.ToLower() -replace '[^a-z0-9._-]', '-') -replace '^[^a-z0-9]+', '' }
    if (-not $n) { $n = 'room' }
    # every runner the room has a pack for: what this run found in the repository, else what the manifest recorded, else claude
    $runners = if ($script:packRunners) { @($script:packRunners) } elseif ($manifest -and $manifest.agentpack -and $manifest.agentpack.runners) { @($manifest.agentpack.runners) } else { @('claude') }
    try { New-RoomSpecYaml -Name $n -Os $os -WorkRoot $workRoot -PackRepo $(if ($NoAgentPack) { '' } else { $AgentPackRepo }) -PackBranch $AgentPackBranch -PackRunners $runners }
    catch { Fail 'work-root' 1 "$_" }
}
function Invoke-RoomSetup {
    param([string] $Mode, [switch] $UsePackDir)
    $r = Invoke-Remote (Get-RoomSetupScript -Os $os -Yaml (Get-SetupYaml) -Mode $Mode -UsePackDir:$UsePackDir)
    Limit-PackFailures (ConvertFrom-RoomSetup $r.Out $r.Code)
}
function Show-SetupRows {
    param($res)
    $rows = @($res.Rows)
    if ($Check -and -not $NoAgentPack) { $rows = @(Set-PackRowLatest $rows (Get-HubMirrorCommit $HubAddr $AgentPackRepo $AgentPackBranch)) }
    foreach ($r in $rows) { Step $r.Step (ConvertTo-StepStatus $r.Status) $r.Detail }
    foreach ($l in $res.AdminLines) { Write-Host "    $l" }
}

# Right after the state is read, on a provision run. A refusal here has changed nothing.
$sharedDir = $null
if (-not ($Remove -or $Restart -or $SmokeOnly)) {
    $newMachine = Invoke-LocalAiCheck
    $acctName = if ($User) { $User } else { 'agents' }
    # The work root, from -WorkRoot, else the one a first run recorded. It takes the place of the shared folder.
    $workRoot = if ($WorkRoot) { $WorkRoot } elseif ($manifest -and $manifest.workroot) { "$($manifest.workroot)" } else { $null }
    if ($workRoot) {
        # This machine's atrium judges the root for the room's operating system first, with no ssh and no disk, so a bad
        # one is refused before
        # anything on the room is changed. The room's own atrium judges what only its disk can tell (links, short names).
        $vAcct = if ($User) { $User } elseif ($Target -match '^([^@]+)@') { $Matches[1] } else { '' }
        # a Windows profile of a local account carries the machine's name (al.SG3), so the login is given with it
        if ($os -eq 'windows' -and $vAcct -and $vAcct -notmatch '\\') { $vAcct = "$remoteHost\$vAcct" }
        $why = Test-WorkRootLocal $HubExe $os $workRoot $vAcct
        if ($why) { Fail 'work-root' 1 "$workRoot is refused: $why" }
        Step 'shared-folder' 'skip' "the work root $workRoot holds the clones, so there is no shared folder"
        # The room's own atrium judges the work root with --plan, which cannot write, so an unusable root ends the run
        # with exit 13 before anything is changed. A machine with no atrium yet, or one with no `room setup`, is checked
        # after the install.
        $pl = if ($state.binsha) { Invoke-RoomSetup 'plan' } else { $null }
        if ($pl -and $pl.Kind -eq 'ok') {
            if ($Check -or $pl.Code -ne 0) { Show-SetupRows $pl }
            if ($pl.Code -ne 0) { Finish $pl.Code }
        } elseif ($pl -and $pl.Kind -eq 'error') {
            Step 'work-root' 'fail' "atrium room setup refused: $(($pl.Other | Select-Object -First 3) -join ' | ')"
            Finish $(if ($pl.Code -eq 1) { 1 } else { 3 })
        } else {
            Step 'work-root' 'warn' "$remoteHost has no atrium that runs 'room setup' yet, so $workRoot and the agent pack are checked by the first run, which installs one and then asks"
        }
        $sharedDir = (Format-WorkPath $workRoot) + '/git'
        if ($Check) { Step 'git-root' 'ok' "a run without -Check sets git_root and scm_root to $sharedDir, reviews_root and context_handoff_dir under $workRoot (atrium room setup)" }
    } else {
        # no work root: the agent pack is still installed and read, by a spec of the pack alone
        if (-not $NoAgentPack -and $Check) {
            $pl = if ($state.binsha) { Invoke-RoomSetup 'plan' } else { $null }
            if ($pl -and $pl.Kind -eq 'ok') { Show-SetupRows $pl }
            else { Step 'agent-pack' 'warn' "$remoteHost has no atrium that runs 'room setup' yet, so the agent pack is installed by the first run" }
        }
        $sharedDir = Invoke-SharedFolder $newMachine $acctName
        # git_root is written after the join, by `room set git_root` on the remote, while no room runs.
        if ($sharedDir -and $Check) { Step 'git-root' 'ok' "a run without -Check sets the room's git_root to $sharedDir (atrium room set git_root)" }
        if ($os -eq 'windows') {
            $hd = Get-WorkHintDetail (Invoke-Remote (Get-WorkHintScript)).Out
            if ($hd) { Step 'work-root' 'warn' $hd }
        }
    }
    if ($Check) { Step 'check' 'ok' 'read only: nothing was changed'; Finish 0 }
}

# ── -Remove ─────────────────────────────────────────────────────────────────

if ($Remove) {
    if (-not $manifest) {
        Step 'state' 'skip' 'this script never provisioned this machine. nothing to undo'
        Finish 0
    }
    $room = if ($Name) { $Name } else { $manifest.name }
    # The hub it joined, not just the first one found, checked before anything is removed. With two hubs running, the
    # wrong one could have a room of the same name.
    if ($manifest.hub -and $manifest.hub -ne $hubId) {
        Fail 'hub' 1 "$room is a room of $($manifest.hub), and the hub found is $hubId. rerun with -HubAddr for that hub"
    }
    Step 'state' 'ok' "provisioned as $room"

    # What was there before is kept. A flag the manifest does not have reads as "was there".
    $pre = $manifest.pre
    $was = @{}
    foreach ($k in $preKeys) { $was[$k] = if ($null -eq $pre.$k) { $true } else { [bool] $pre.$k } }
    # A manifest from before autostart was optional had it on.
    $hadAutostart = if ($null -eq $manifest.autostart) { $true } else { [bool] $manifest.autostart }
    $installed = @($manifest.installed | Where-Object { $_ })

    $rmScript = if ($os -eq 'windows') {
        (($preKeys | ForEach-Object { "`$pre_$_ = `$$($was[$_])" }) -join "`n") + "`n" +
        "`$auto = `$$hadAutostart`n" +
        "`$installed = @($((@($installed | ForEach-Object { Quote-Ps $_ })) -join ', '))`n" +
        "`$pathadded = $(Quote-Ps "$($manifest.pathadded)")`n" + @'
if ($pathadded -eq 'registry') {
    $d = Join-Path $HOME '.local\bin'
    $cur = [Environment]::GetEnvironmentVariable('Path', 'User')
    [Environment]::SetEnvironmentVariable('Path', ((@($cur -split ';') | Where-Object { $_ -and $_ -ne $d }) -join ';'), 'User')
    "path=removed ~\.local\bin from the user's Path"
}
if (Test-Path $Bin) { try { & $Bin stop --url $StopUrl 2>&1 | Out-Null } catch {} }
$deadline = (Get-Date).AddSeconds(20)
while ((Get-Process atrium -ErrorAction SilentlyContinue | Where-Object Path -eq $Bin) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 500 }
Get-Process atrium -ErrorAction SilentlyContinue | Where-Object Path -eq $Bin | Stop-Process -Force
Start-Sleep -Milliseconds 500
foreach ($i in $installed) {
    if ($i.StartsWith($HOME) -and (Test-Path -LiteralPath $i)) { Remove-Item -LiteralPath $i -Recurse -Force; "runner=removed $i" }
}
if (-not $pre_locdir) { Remove-Item -LiteralPath $L -Recurse -Force -ErrorAction SilentlyContinue }
if (-not $pre_atriumdir) { Remove-Item -LiteralPath $A -Recurse -Force; "files=removed $A" }
else {
    if (-not $pre_bin) { Remove-Item -LiteralPath $Bin -Force -ErrorAction SilentlyContinue }
    if (-not $pre_bindir) { Remove-Item -LiteralPath (Split-Path -Parent $Bin) -Recurse -Force -ErrorAction SilentlyContinue }
    # The ledger is a projection of the database, written beside it.
    if (-not $pre_db) { Get-ChildItem $A -Filter 'atrium.db*' | Remove-Item -Force; Remove-Item (Join-Path $A 'work-ledger.md') -Force -ErrorAction SilentlyContinue }
    if (-not $pre_roomdir) { Remove-Item -LiteralPath (Join-Path $A 'room') -Recurse -Force -ErrorAction SilentlyContinue }
    Remove-Item -LiteralPath $P -Recurse -Force -ErrorAction SilentlyContinue
    "files=removed what this script added under $A"
}
'@
    } else {
        (($preKeys | ForEach-Object { "pre_$_=$($was[$_])" }) -join "`n") + "`n" +
        "auto=$hadAutostart`n" +
        "installed=$(Quote-Sh (($installed) -join "`n"))`n" +
        "pathadded=$(Quote-Sh "$($manifest.pathadded)")`n" + @'
case "$pathadded" in "$HOME"/*)
  if [ -f "$pathadded" ]; then
    grep -v '# added by atrium provision-room$' "$pathadded" > "$pathadded.atrium-tmp" || true
    cat "$pathadded.atrium-tmp" > "$pathadded"; rm -f "$pathadded.atrium-tmp"
    # A profile holding nothing else was made by the line this added.
    if [ -z "$(tr -d ' \t\n' < "$pathadded")" ]; then rm -f "$pathadded"; fi
    echo "path=removed the line this added to $pathadded"
  fi;;
esac
if [ -x "$Bin" ]; then "$Bin" stop --url $StopUrl >/dev/null 2>&1 || true; fi
if [ "$auto" = True ] && [ "$pre_service" = False ] && [ -f "$P/scripts/atrium-service.sh" ]; then
  ATRIUM_EXE="$Bin" ATRIUM_SERVICE_VERB=room bash "$P/scripts/atrium-service.sh" uninstall >/dev/null 2>&1 || true
  echo "service=removed"
fi
n=0
while pgrep -f "$Bin room" >/dev/null 2>&1 && [ $n -lt 40 ]; do sleep 0.5; n=$((n+1)); done
pkill -9 -f "$Bin room" 2>/dev/null || true
printf '%s\n' "$installed" | while IFS= read -r i; do
  case "$i" in "$HOME"/*) if [ -e "$i" ] || [ -L "$i" ]; then rm -rf "$i"; echo "runner=removed $i"; fi;; esac
done
if [ "$pre_locdir" = False ]; then rm -rf "$L"; fi
if [ "$pre_atriumdir" = False ]; then rm -rf "$A"; echo "files=removed $A"
else
  if [ "$pre_db" = False ]; then rm -f "$A"/atrium.db* "$A/work-ledger.md"; fi
  if [ "$pre_roomdir" = False ]; then rm -rf "$A/room"; fi
  rm -rf "$P"
  echo "files=removed what this script added under $A"
fi
if [ "$pre_bin" = False ]; then rm -f "$Bin"; fi
if [ "$pre_bindir" = False ]; then rmdir "$(dirname "$Bin")" 2>/dev/null || true; fi
'@
    }
    # The control server this script registered goes first, while claude and the binary are both still there. Its own
    # call, because the clean-up script is near the length a Windows command line can carry.
    if ($manifest.mcpadded) {
        $mr = if ($os -eq 'windows') {
            "`$ErrorActionPreference = 'Continue'`nif (Get-Command claude -ErrorAction SilentlyContinue) { & claude mcp remove --scope user atrium-control 2>&1 | Out-Null; 'mcp=removed' }"
        } else {
            "lp=`$(`"`${SHELL:-/bin/sh}`" -lc 'printf %s `"`$PATH`"' 2>/dev/null); [ -n `"`$lp`" ] && PATH=`"`$lp:`$PATH`"`n" +
            "if command -v claude >/dev/null 2>&1; then claude mcp remove --scope user atrium-control >/dev/null 2>&1; echo mcp=removed; fi"
        }
        $mk = ConvertFrom-KeyValue (Invoke-Remote $mr).Out
        if ($mk.mcp) { Step 'mcp' 'done' 'removed atrium-control from claude' }
        else { Step 'mcp' 'skip' 'claude is not there to remove it from' }
    }
    # The MCP config file this script wrote, when there was none before it.
    if ($manifest.mcpfile) {
        $mf = if ($os -eq 'windows') { "Remove-Item -Force (Join-Path `$A 'mcp.json') -ErrorAction SilentlyContinue`n'mcp=removed'" }
              else { "rm -f `"`$A/mcp.json`"`necho mcp=removed" }
        $mk = ConvertFrom-KeyValue (Invoke-Remote $mf).Out
        if ($mk.mcp) { Step 'mcp' 'done' 'removed the mcp.json this script wrote' }
    }
    # The logon task, its own call, because of the length a Windows command line can carry.
    $svcGone = $false
    if ($os -eq 'windows' -and $hadAutostart -and -not $was['service']) {
        $sr = Invoke-Remote "if (Get-AT) { `$null = Sch /End /TN atrium; `$null = Sch /Delete /TN atrium /F; 'service=removed' }"
        $svcGone = [bool] (ConvertFrom-KeyValue $sr.Out).service
    }
    $rm = Invoke-Remote $rmScript
    if ($rm.Code -ne 0) { Fail 'remove' 3 'the remote clean-up failed' $rm.Out }
    if ($svcGone) { $rm.Out += 'service=removed' }
    $kv = ConvertFrom-KeyValue $rm.Out
    if ($kv.service) { Step 'autostart' 'done' 'removed' }
    elseif ($hadAutostart) { Step 'autostart' 'skip' 'it was there before this script' }
    else { Step 'autostart' 'skip' 'none was installed' }
    $gone = @($rm.Out | Where-Object { $_ -like 'runner=removed *' } | ForEach-Object { $_.Substring(15) })
    if ($gone) { Step 'runners' 'done' "removed $($gone -join ', ')" }
    if ($kv.path) { Step 'path' 'done' ($kv.path -replace '^removed', 'removed') }
    Step 'files' 'done' $kv.files
    # The folder list is not undone: it goes with the database when this script made it, and is the operator's own when
    # it did not. The trust is claude's, and removing it could hide a dialog the operator had answered.
    if (@($manifest.allowed_folders | Where-Object { $_ }).Count) {
        Step 'folders' 'skip' "left alone: $(@($manifest.allowed_folders) -join ', ') stay in the room's list if its database stays, and claude's trust for them stays in ~/.claude.json"
    }

    # WHAT room-git.ps1 init MADE, undone by room-git.ps1 rather than by knowing its layout: the clone on the remote,
    # ~\.room-git, and the git remote here. It keeps the clone, and says why, when it holds work this machine lacks.
    if ($Repo -ne 'none') {
        & pwsh -NoProfile -File (Join-Path $PSScriptRoot 'room-git.ps1') remove $room -Target $Target -Ssh $Ssh @(if ($SshOption) { '-SshOption'; $SshOption -join ',' }) *>&1 | ForEach-Object { Write-Host $_ }
        if ($LASTEXITCODE -ne 0) { Step 'git' 'warn' "room-git remove exited $LASTEXITCODE. rerun: room-git.ps1 remove $room -Target $Target" }
    }
    if ($manifest.workroot) { Step 'work-root' 'skip' "left alone: $($manifest.workroot) and the cache settings (.npmrc, go env, pip, CARGO_HOME) stay, they hold the account's work" }
    if ($manifest.agentpack) { Step 'agent-pack' 'skip' 'left alone: the agents and skills stay in each runner folder (~/.claude, ~/.codex, ~/.gemini), where the account may have added to them' }

    # The hub does not remove a room heard from in the last twenty seconds, even forced, so wait for it to stop hearing.
    if (Get-HubRoom $room) {
        $deadline = (Get-Date).AddSeconds(45)
        do {
            $r = Invoke-Hub @('rooms', 'rm', $room, '--force')
            if ($r.Code -eq 0) { break }
            Start-Sleep -Seconds 3
        } while ((Get-Date) -lt $deadline)
        if ($r.Code -ne 0) { Fail 'hub' 4 "the hub would not let go of $room" $r.Out }
        Step 'hub' 'done' "removed $room"
    } else {
        Step 'hub' 'skip' "the hub has no room called $room"
    }
    # The network's half is the operator's, the same way it was given.
    if ($manifest.transport -eq 'ziti') {
        Step 'overlay' 'warn' "the ziti identity for $room is still on your network. delete it there, for example: ziti edge delete identity $room"
    }
    Finish 0
}

# ── 12 and 13, the last two steps ───────────────────────────────────────────

# Defined ahead of step 4, so -SmokeOnly can run them against a room already provisioned without reaching the steps
# between, any of which can restart it.

# The allowed-folders helpers. Get-FolderScript (room-folders.ps1) builds the text and Invoke-Remote runs it.
function Invoke-RoomFolders {
    param([string[]] $verbArgs)
    Invoke-Remote (Get-FolderScript $os $verbArgs)
}

# What the room says its list is, read once and cached. Missing is an atrium without the verb, which is a thing to say
# and never a failure. Ok is false for any other trouble reading it, with the first line it said in Text.
function Get-RoomFolderList {
    if ($script:roomFolders) { return $script:roomFolders }
    $r = Invoke-RoomFolders @('list', '--json')
    $p = ConvertFrom-FolderList $r.Out
    $script:roomFolders = [pscustomobject]@{
        Missing  = [bool] (Test-FolderVerbMissing $r.Code $r.Out)
        Ok       = ($r.Code -eq 0 -and $p.Ok)
        Roots    = $p.Roots
        Enforced = $p.Enforced
        Text     = (@($r.Out | Where-Object { "$_".Trim() }) | Select-Object -First 1) -join ''
    }
    $script:roomFolders
}

# The command that sets the list later, from this side, for a warn line. The binary is named by its path, since the
# ssh login's PATH may not hold it.
function Get-FoldersCommand {
    param([string[]] $dirs)
    $sshCmd = (@($Ssh) + $SshOption + @($Target)) -join ' '
    $exe = if ($os -eq 'windows') { '.\.atrium\bin\atrium.exe' } else { '~/.local/bin/atrium' }
    $list = if ($dirs.Count) { ($dirs | ForEach-Object { if ($_ -match '\s') { "`"$_`"" } else { $_ } }) -join ' ' } else { '<dir>...' }
    "$sshCmd $exe room folders allow $list"
}

# Remote home as an absolute path with forward slashes, for expanding a leading ~ in -AllowedFolders.
function Get-FolderRemoteHome {
    $s = if ($os -eq 'windows') { '"home=$($HOME -replace ''\\'', ''/'')"' } else { 'echo "home=$HOME"' }
    $h = (ConvertFrom-KeyValue (Invoke-Remote $s).Out).home
    if ($h) { $h.TrimEnd('/') } else { $null }
}

# 11c. folders: the folders atrium may launch in
#
# The room's list and claude's trust for each, set by `atrium room folders allow`, so a launch never meets the trust
# dialog.
#
# Never a failure: a room with no list works, it just does not bound its launches. So everything that goes wrong is a
# `warn` that carries the command to run by hand.
#
# A rerun changes nothing unless -AllowedFolders is given, and then it adds to what the manifest records.
function Invoke-AllowedFolders {
    $explicit = $AllowedFolders.Count -gt 0
    if (-not $explicit -and -not $freshManifest) {
        $had = @($script:manifest.allowed_folders | Where-Object { $_ })
        $says = if ($had.Count) { "the manifest records $($had -join ', ')" } else { 'the manifest records none, so the room is not bounded' }
        Step 'folders' 'skip' "a rerun keeps the list as it is ($says). -AllowedFolders <dir,...> adds to it"
        return
    }
    $remoteHome = Get-FolderRemoteHome
    $dirs = @()
    if ($explicit) {
        $dirs = @($AllowedFolders | ForEach-Object { Expand-FolderArg $_ $remoteHome })
    } else {
        $wtr = $null
        try { $wtr = (Get-StateDirs).wtr } catch { }
        if ($wtr -and $os -eq 'windows') { $wtr = $wtr -replace '\\', '/' }
        $dirs = @(Get-DefaultFolders $clonePath $wtr)
        # The worktrees folder is made here, because the room skips a folder that is not there.
        if ($clonePath) {
            $wt = (Get-DefaultFolders $clonePath $null)[1]
            $mk = if ($os -eq 'windows') { "New-Item -ItemType Directory -Force -Path $(Quote-Ps ($wt -replace '/', '\')) | Out-Null" } else { "mkdir -p $(Quote-Sh $wt)" }
            $null = Invoke-Remote $mk
        }
    }
    if (-not $dirs.Count) {
        Step 'folders' 'warn' "no clone and no WORKTREE_ROOT on $Name, so there is no default list and the room is not bounded. set one: $(Get-FoldersCommand @())"
        return
    }

    $pre = Get-RoomFolderList
    if ($pre.Missing) {
        Step 'folders' 'warn' "this atrium has no room folders verb yet, so $Name has no allowed folders and launches are not bounded. when it has one, run: $(Get-FoldersCommand $dirs)"
        return
    }
    if (-not $pre.Ok) {
        Step 'folders' 'warn' "could not read $Name's folder list ($($pre.Text)). is the room answering on loopback? then run: $(Get-FoldersCommand $dirs)"
        return
    }

    $r = Invoke-RoomFolders (@('allow') + $dirs)
    $script:roomFolders = $null
    foreach ($l in $r.Out) { if ("$l".Trim()) { Write-Host "    $l" } }
    if (Test-FolderVerbMissing $r.Code $r.Out) {
        Step 'folders' 'warn' "this atrium has no room folders allow verb yet. when it has one, run: $(Get-FoldersCommand $dirs)"
        return
    }
    $res = @(ConvertFrom-FolderAllow $r.Out)
    $ended = @($res | Where-Object { $_.Kind -in 'allowed', 'trusted' } | ForEach-Object { $_.Dir } | Select-Object -Unique)
    $skipped = @($res | Where-Object { $_.Kind -eq 'skipped' })
    if (-not $res.Count) {
        Step 'folders' 'warn' "folders allow exited $($r.Code) and said nothing a dir line could be read from. run: $(Get-FoldersCommand $dirs)"
        return
    }
    if ($ended.Count) {
        $have = @($script:manifest.allowed_folders | Where-Object { $_ })
        # Compared as Format-FolderPath spells a folder, so /srv/a/ and /srv/a are one entry, and the first spelling stays.
        $seen = @{}
        $now = @(foreach ($d in @($have + $ended)) {
            $k = Format-FolderPath "$d"
            if ($k -and -not $seen.ContainsKey($k)) { $seen[$k] = $true; $d }
        })
        if (($now -join "`n") -ne ($have -join "`n")) {
            $script:manifest | Add-Member -NotePropertyName allowed_folders -NotePropertyValue $now -Force
            Save-Manifest
        }
    }
    foreach ($s in $skipped) {
        Step 'folders' 'warn' "$($s.Dir) was skipped: $($s.Reason). the room does not launch there until it is allowed: $(Get-FoldersCommand @($s.Dir))"
    }
    if ($r.Code -ne 0 -and -not $skipped.Count) {
        Step 'folders' 'warn' "folders allow exited $($r.Code), and only $($ended.Count) of $($dirs.Count) folders ended allowed. the lines above say why"
    }
    if ($ended.Count) {
        $was = @($pre.Roots | ForEach-Object { Format-FolderPath $_ })
        $new = @($ended | Where-Object { $was -notcontains (Format-FolderPath $_) })
        $word = if ($new.Count) { 'done' } else { 'ok' }
        $trusted = @($res | Where-Object { $_.Kind -eq 'trusted' } | ForEach-Object { $_.Dir } | Select-Object -Unique).Count
        Step 'folders' $word "$($ended -join ', ') allowed on $Name, claude's folder trust written for $trusted of $($ended.Count)$(if (-not $new.Count) { ' (all were already in the list)' })"
    }
}

# 12. is claude signed in
#
# `claude auth status` answers without a prompt, in JSON. It is run the way the room runs claude: through a login shell
# on Unix. Never a failure: this says the exact command and goes on. It never carries, copies or reads a credential.
function Test-ClaudeAuth {
    $authState = 'na'
    if (@($Runners + $Install) -contains 'claude') {
        $as = if ($os -eq 'windows') {
@'
$c = Get-Command claude -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $c) { 'auth=missing'; exit 0 }
$job = Start-Job { param($n) & $n auth status 2>&1 | Out-String } -ArgumentList $c.Source
if (Wait-Job $job -Timeout 30) { 'json=' + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes((Receive-Job $job | Out-String))) }
else { Stop-Job $job; 'auth=hung' }
'@
        } else {
@'
sh_=${SHELL:-/bin/sh}
if [ -z "$("$sh_" -lc 'command -v claude' 2>/dev/null)" ]; then echo auth=missing; exit 0; fi
o=$("$sh_" -lc 'claude auth status' </dev/null 2>&1)
echo "json=$(printf '%s' "$o" | base64 | tr -d '\n')"
'@
        }
        $kv = ConvertFrom-KeyValue (Invoke-Remote $as).Out
        $text = if ($kv.json) { try { [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($kv.json)) } catch { '' } } else { '' }
        $j = try { $text | ConvertFrom-Json } catch { $null }
        if ($kv.auth -eq 'missing') {
            $authState = 'unknown'
            Step 'auth' 'skip' 'claude is not on PATH there, so there is nothing to check'
        } elseif ($kv.auth -eq 'hung') {
            $authState = 'unknown'
            Step 'auth' 'warn' 'claude auth status did not answer in 30s, so whether it is signed in is not known'
        } elseif ($j -and $null -ne $j.loggedIn) {
            if ($j.loggedIn) {
                $authState = 'ok'
                $who = @($j.email, $j.orgName | Where-Object { $_ }) -join ', '
                Step 'auth' 'ok' "signed in with $($j.authMethod)$(if ($who) { ", $who" })"
            } else {
                $authState = 'no'
                $sshCmd = (@($Ssh) + $SshOption + @('-t', $Target)) -join ' '
                Step 'auth' 'warn' "claude on $Name is not signed in. the room works and needs you once: run `"$sshCmd claude auth login`" and follow the URL it prints"
                Write-Host "    why that one: it is the CLI's own sign-in. it prints a URL to open in any browser, here, and takes the code back,"
                Write-Host "    so it needs no browser on $Name and this never handles the credential. 'claude setup-token' would hand you a token to store, which is a credential to carry."
            }
        } else {
            $authState = 'unknown'
            $first = ($text -split "`n" | Where-Object { $_.Trim() } | Select-Object -First 1)
            Step 'auth' 'warn' "claude auth status did not answer with JSON, so whether it is signed in is not known. it said: $first"
        }
    }
    $authState
}

# 13. smoke: a claude worker on the room that talks back
#
# It starts a small, lean claude card on the new room through the hub, gives it a nonce, and reads the card back from
# the hub until its report holds that nonce. The card is then exited and checked to have left. The prompt asks for no
# gated tool, because a permission prompt would stall the card.
#
# Skipped when there is nothing it could prove: -NoSmoke, claude not a runner here, or claude not signed in.
function Invoke-Smoke {
    param([string] $authState)
    if ($NoSmoke) { Step 'smoke' 'skip' '-NoSmoke'; return }
    $want = @(@($Runners + $Install) | Where-Object { $_ } | Select-Object -Unique)
    # `-File x -SmokeRunners claude,codex` arrives as one string, so split it.
    $chosen = @($SmokeRunners | ForEach-Object { $_ -split ',' } | Where-Object { $_ })
    if ($chosen.Count) { $want = @($chosen | Select-Object -Unique) }
    $ran = 0
    $anyFail = $false
    foreach ($r in $want) {
        if (@($Runners + $Install) -notcontains $r) { Step "smoke:$r" 'skip' "$r is not a runner for this room"; continue }
        if ($r -eq 'claude') {
            $why = $null
            if ($authState -eq 'no') { $why = "claude is not signed in on $Name, so a worker there cannot answer. sign in, then rerun" }
            elseif ($authState -ne 'ok') { $why = 'whether claude is signed in is not known, so the smoke card would only guess' }
            if ($why) { Step 'smoke:claude' 'skip' $why; continue }
        } elseif ($r -eq 'codex') {
            $login = Test-CodexLogin
            if ($login -eq 'missing') { Step 'smoke:codex' 'skip' "codex is not on PATH on $Name, so there is nothing to run"; continue }
            if ($login -eq 'no') {
                $sshCmd = (@($Ssh) + $SshOption + @('-t', $Target)) -join ' '
                Step 'smoke:codex' 'warn' "codex on $Name is installed and not signed in. the room works and needs you once: run `"$sshCmd codex login --device-auth`""
                continue
            }
        } else {
            Step "smoke:$r" 'skip' 'no smoke case'
            continue
        }
        $ran++
        if (-not (Invoke-SmokeCase $r)) { $anyFail = $true }
    }
    if ($anyFail) { Finish 8 }
}

# One smoke card for one runner. True when it passed, false when a `fail` step
# was written. The card is exited whatever happened.
function Invoke-SmokeCase {
    param([string] $runner)
    $step = "smoke:$runner"
    function Get-SmokeCwd {
        if ($SmokeCwd) { return $SmokeCwd }
        if ($script:clonePath) { return $script:clonePath }
        # -SmokeOnly makes no clone, but room-git init left this repository a remote named for the room, and its url is
        # the clone's path there. The last resort is ~/.atrium/smoke, made when missing, because the room refuses to
        # start a card in the home.
        $url = & git -C (Split-Path $PSScriptRoot) remote get-url $Name 2>$null
        if ($LASTEXITCODE -eq 0 -and $url) {
            $url = "$url".Trim()
            if ($url -match '^[^/:]+:([A-Za-z]:/.*)$') { return $Matches[1] }
            if ($url -match '^ssh://[^/]+/([A-Za-z]:/.*)$') { return $Matches[1] }
            if ($url -match '^ssh://[^/]+(/.*)$') { return $Matches[1] }
        }
        $hs = if ($os -eq 'windows') { "`$d = Join-Path `$A 'smoke'; New-Item -ItemType Directory -Force -Path `$d | Out-Null; `"dir=`$(`$d -replace '\\', '/')`"" }
              else { 'd="$A/smoke"; mkdir -p "$d" && echo "dir=$d"' }
        (ConvertFrom-KeyValue (Invoke-Remote $hs).Out).dir
    }

    $nonce = -join ((1..8) | ForEach-Object { '{0:x}' -f (Get-Random -Maximum 16) })
    $me = $env:ATRIUM_AGENT_NAME; $myRoom = $env:ATRIUM_ROOM; $myCard = $env:ATRIUM_TASK_ID
    $to = $SmokeTo
    # The smoke worker runs on the remote, and only `name@room` reaches back across the hub to this side.
    if ($to -and $to -notmatch '@' -and $myRoom) { $to = "$to@$myRoom" }
    if (-not $to -and $me -and $myRoom) { $to = "$me@$myRoom" }
    $cwd = Get-SmokeCwd
    if (-not $cwd) { Step $step 'fail' "could not resolve a folder on $Name to run in. pass -SmokeCwd"; return $false }

    # Inside the room's list, or the room refuses the card. The default folder moves to the first allowed one, and a
    # -SmokeCwd outside the list is the operator's to fix. Only an enforced list counts, and the check is on the text of
    # the paths, so a symlink can make it wrong.
    $fl = Get-RoomFolderList
    if ($fl.Ok -and $fl.Enforced -and $fl.Roots.Count -and -not (Test-UnderFolders $cwd $fl.Roots ($os -ne 'linux'))) {
        $roots = $fl.Roots -join ', '
        if ($SmokeCwd) {
            Step $step 'warn' "-SmokeCwd $cwd is outside $Name's allowed folders ($roots), so the room would refuse the smoke card and none was launched. pass a folder inside them, or allow it: $(Get-FoldersCommand @($cwd))"
            return $true
        }
        Step $step 'warn' "the smoke folder $cwd is outside $Name's allowed folders ($roots), so the card runs in $($fl.Roots[0])"
        $cwd = $fl.Roots[0]
    }

    $said = "smoke ok $Name $nonce"
    # The title carries the nonce, because a card's wire name comes from its title and a launch onto a name that exists
    # re-prompts that card.
    if ($runner -eq 'codex') {
        # codex has no atrium-control tools, so it runs `atrium finish`, which lands the nonce in the card's recap. Not
        # lean (lean is claude only). Low effort and no named model, because an account may not have it.
        $prompt = "This is an automated smoke test of the room $Name. Run exactly this one shell command and then stop: atrium finish `"$nonce`""
        $body = [ordered]@{
            harness = 'codex'; cwd = $cwd; title = "smoke: $Name codex $nonce"; prompt = $prompt
            tags = @('atrium:smoke'); effort = 'low'
            args = @('-a', 'never', '-s', 'workspace-write', '-c', 'sandbox_workspace_write.network_access=true')
        }
    } else {
    $prompt = "This is an automated smoke test of the room $Name. Do exactly these steps and nothing else. " +
        "Use only the atrium-control tools: no Bash, no file reads, no edits.`n"
    $n = 1
    if ($to) { $prompt += "$n. Call atrium_say to $to with the text: $said`n"; $n++ }
    $prompt += "$n. Call atrium_done with artifact . and the line: $said`n" +
        "Then stop."
    $body = [ordered]@{
        harness = 'claude'; cwd = $cwd; title = "smoke: $Name claude $nonce"; prompt = $prompt
        tags = @('atrium:smoke'); lean = $true
        # Not Haiku: Claude Code's auto mode does not run on it, so the card would ask, and nobody answers.
        model = 'claude-sonnet-5-5'; effort = 'low'
        # Claude Code asks before an MCP tool's first call, at a prompt nobody is watching, so the two tools are allowed
        # for this card only.
        #
        # One argument, with =, because --allowedTools takes any number of values and would swallow the prompt that
        # follows it.
        args = @('--allowedTools=mcp__atrium-control__atrium_say,mcp__atrium-control__atrium_done')
    }
    }
    # Who launched it, so the report lands on the caller's card. A launcher on another room is `me@room`, and its card
    # `room~id`.
    if ($me -and $myRoom) { $body.spawned_by = "$me@$myRoom" }
    if ($myRoom -and $myCard) { $body.spawned_by_id = "$myRoom~$myCard" }

    $hdr = @{ 'X-Atrium-Room' = $Name }
    $card = $null
    $smokeErr = $null
    try {
        $card = Invoke-RestMethod -Method Post -Uri "http://$HubAddr/v1/launch" -Headers $hdr `
            -ContentType 'application/json' -Body ($body | ConvertTo-Json -Depth 5) -TimeoutSec 60
    } catch {
        # The room answers every launch failure 400 with the reason in the body.
        $why = "$($_.ErrorDetails.Message)".Trim()
        $smokeErr = "the hub would not launch it: $($_.Exception.Message)" + $(if ($why) { " $why" } else { '' })
    }
    if ($card -and -not $card.id) { $smokeErr = 'the hub answered the launch with no card'; $card = $null }

    $reported = $false
    if ($card) {
        $id = $card.id
        $t0 = Get-Date
        while (((Get-Date) - $t0).TotalSeconds -lt $SmokeTimeout) {
            Start-Sleep -Seconds 3
            try {
                $t = Invoke-RestMethod -Uri "http://$HubAddr/v1/tasks/$id" -Headers $hdr -TimeoutSec 10
                if ("$($t.recap)" -like "*$nonce*") { $reported = $true; break }
            } catch { }
        }
        $took = [int]((Get-Date) - $t0).TotalSeconds
        # What the card shows, read before it is exited, so a smoke that did not report says why.
        $screen = @()
        if (-not $reported) {
            try {
                $txt = Invoke-RestMethod -Uri "http://$HubAddr/v1/tasks/$id/scrollback/text" -Headers $hdr -TimeoutSec 15
                $screen = @("$txt" -split "`r?`n" | Where-Object { $_.Trim() } | Select-Object -Last 14)
            } catch { }
        }
        # Exited whatever happened, so a smoke card never lingers on the room.
        try { Invoke-RestMethod -Method Post -Uri "http://$HubAddr/v1/tasks/$id/exit" -Headers $hdr -TimeoutSec 15 | Out-Null } catch { }
        $left = $false
        $t1 = Get-Date
        while (((Get-Date) - $t1).TotalSeconds -lt 30) {
            try {
                $t = Invoke-RestMethod -Uri "http://$HubAddr/v1/tasks/$id" -Headers $hdr -TimeoutSec 10
                if (-not $t.supervised) { $left = $true; break }
            } catch { }
            Start-Sleep -Seconds 2
        }
        $leftWord = if ($left) { 'and it exited' } else { 'but it did not leave within 30s, so exit it yourself' }
        if ($reported) {
            Step $step 'ok' "a $runner worker on $Name reported $nonce in ${took}s, $leftWord$(if ($to -and $runner -eq 'claude') { ", and said it to $to" })"
            if (-not $left) { Step $step 'warn' "card $id is still running on $Name" }
            if (-not (Invoke-SmokeOutside $runner $body $hdr $nonce)) { return $false }
        } else {
            $smokeErr = "the smoke card $id did not report $nonce in ${SmokeTimeout}s ($leftWord). look at it on the board, it is on $Name"
            $screenText = $screen -join ' '
            $sshT = (@($Ssh) + $SshOption + @('-t', $Target)) -join ' '
            if ($screenText -match "(?i)(atrium_say|atrium_done|atrium-control)[^.]*(not available|aren.t available|unavailable|not found)|(not available|aren.t available)[^.]*(atrium_say|atrium_done)") {
                $smokeErr += ". the card's own screen says claude there has no atrium-control tools: rerun without -SmokeOnly, whose mcp step writes ~/.atrium/mcp.json and names it in the claude runner row"
            } elseif ($screenText -match '(?i)trust this folder|choose the text style|select login method|Welcome to Claude|dark mode|press enter to continue') {
                $smokeErr += ". the card is at a claude first-run screen nobody answers. run once: $sshT claude, answer its screens, then /exit"
            }
            $script:smokeScreen = $screen
        }
    }
    if ($smokeErr) {
        Step $step 'fail' $smokeErr
        foreach ($l in @($script:smokeScreen)) { if ($l) { Write-Host "    card: $l" } }
        $script:smokeScreen = $null
        return $false
    }
    $true
}

# The gate, from outside: a card whose cwd is outside the room's list must be refused, with an error that names the
# allowed folders. It runs once per run, after a smoke card has reported, and only when `folders list --json` says the
# list is enforced.
#
# The outside folder is the remote home, else the filesystem root when the home is inside the list. A card that is
# launched all the same is exited and fails the step. Anything else unexpected is a `warn`.
function Invoke-SmokeOutside {
    param([string] $runner, $body, $hdr, [string] $nonce)
    if ($script:smokeOutsideDone) { return $true }
    $script:smokeOutsideDone = $true
    $fl = Get-RoomFolderList
    if ($fl.Missing) { Step 'smoke-outside' 'skip' "this atrium has no room folders verb yet, so $Name has no list to launch outside of"; return $true }
    if (-not $fl.Ok) { Step 'smoke-outside' 'skip' "$Name's folder list could not be read ($($fl.Text))"; return $true }
    if (-not $fl.Enforced) { Step 'smoke-outside' 'skip' "$Name has no allowed folders set, so a launch anywhere is allowed. set them: $(Get-FoldersCommand @())"; return $true }

    $ic = $os -ne 'linux'
    $outside = Get-FolderRemoteHome
    if (-not $outside -or (Test-UnderFolders $outside $fl.Roots $ic)) { $outside = if ($os -eq 'windows') { 'C:/' } else { '/' } }
    $roots = $fl.Roots -join ', '

    $b = [ordered]@{}
    foreach ($k in $body.Keys) { $b[$k] = $body[$k] }
    $b.cwd = $outside
    $b.title = "smoke-outside: $Name $runner $nonce"
    $card = $null
    $status = 0
    $msg = ''
    try {
        $card = Invoke-RestMethod -Method Post -Uri "http://$HubAddr/v1/launch" -Headers $hdr `
            -ContentType 'application/json' -Body ($b | ConvertTo-Json -Depth 5) -TimeoutSec 60
    } catch {
        if ($_.Exception.Response) { $status = [int] $_.Exception.Response.StatusCode }
        $msg = "$($_.ErrorDetails.Message)".Trim()
        if (-not $msg) { $msg = $_.Exception.Message }
    }
    if ($card -and $card.id) {
        try { Invoke-RestMethod -Method Post -Uri "http://$HubAddr/v1/tasks/$($card.id)/exit" -Headers $hdr -TimeoutSec 15 | Out-Null } catch { }
        $left = $false
        $t1 = Get-Date
        while (((Get-Date) - $t1).TotalSeconds -lt 30) {
            try {
                $t = Invoke-RestMethod -Uri "http://$HubAddr/v1/tasks/$($card.id)" -Headers $hdr -TimeoutSec 10
                if (-not $t.supervised) { $left = $true; break }
            } catch { }
            Start-Sleep -Seconds 2
        }
        $leftWord = if ($left) { 'and it exited' } else { 'but it did not leave within 30s, so exit it yourself' }
        Step 'smoke-outside' 'fail' "$Name launched a card in $outside, which is outside its allowed folders ($roots), so the launch bound is not holding. card $($card.id) was asked to exit ($leftWord)"
        return $false
    }
    if ($status -ge 400 -and $status -lt 500) {
        if (Test-FolderRefusal $msg $fl.Roots) { Step 'smoke-outside' 'ok' "$Name refused a launch in $outside (HTTP $status): $msg" }
        else { Step 'smoke-outside' 'warn' "$Name refused a launch in $outside (HTTP $status), but the error does not name its allowed folders ($roots): $msg" }
    } else {
        Step 'smoke-outside' 'warn' "a launch in $outside got no clear answer from the hub, so whether $Name's launch bound holds is not known: $msg"
    }
    $true
}

# Is codex signed in there. `codex login status` answers without a prompt. Returns ok, no, missing or unknown. Unknown
# goes on to the smoke
# card, whose own outcome is then the answer.
function Test-CodexLogin {
    $cs = if ($os -eq 'windows') {
@'
$c = Get-Command codex -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $c) { 'codex=missing'; exit 0 }
$job = Start-Job { param($n) & $n login status 2>&1 | Out-String } -ArgumentList $c.Source
if (Wait-Job $job -Timeout 30) { 'json=' + [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes((Receive-Job $job | Out-String))) }
else { Stop-Job $job; 'codex=hung' }
'@
    } else {
@'
sh_=${SHELL:-/bin/sh}
if [ -z "$("$sh_" -lc 'command -v codex' 2>/dev/null)" ]; then echo codex=missing; exit 0; fi
o=$("$sh_" -lc 'codex login status' </dev/null 2>&1)
echo "json=$(printf '%s' "$o" | base64 | tr -d '\n')"
'@
    }
    $kv = ConvertFrom-KeyValue (Invoke-Remote $cs).Out
    if ($kv.codex -eq 'missing') { return 'missing' }
    if ($kv.codex -eq 'hung' -or -not $kv.json) { return 'unknown' }
    $text = try { [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($kv.json)) } catch { '' }
    if ($text -match '(?i)not logged in|not signed in') { return 'no' }
    if ($text -match '(?i)logged in') { return 'ok' }
    'unknown'
}

# ── 4. one room per machine ─────────────────────────────────────────────────

if (-not $Name) {
    $Name = if ($manifest) { $manifest.name } else { ($remoteHost.ToLower() -replace '[^a-z0-9._-]', '-') }
}
if (-not $manifest) {
    $what = @()
    if ($state.joinedroom) { $what += "it is already the room $($state.joinedroom)" }
    if ($state.service) { $what += "it has an atrium autostart ($($state.service))" }
    if ($state.up7781 -eq 'True') { $what += 'a room answers on 7781' }
    if ($state.up7778 -eq 'True') { $what += 'an atrium daemon answers on 7778' }
    if ($what) {
        Fail 'state' 6 "one room per machine, and $($what -join ', '), which this script did not put there. stop or remove that first"
    }
} elseif ($manifest.name -ne $Name -or ($joinedId -and $joinedId -ne $hubId)) {
    $was = if ($joinedId) { "$($manifest.name) of $joinedId" } else { $manifest.name }
    Fail 'state' 6 "one room per machine, and this one is already the room $was. -Remove it first to make it $Name of $hubId"
}

# -SmokeOnly stops here, because every step below could restart the room.
if ($SmokeOnly) {
    if (-not $manifest) { Fail 'state' 6 "-SmokeOnly is for a room this script provisioned, and $Target has no manifest" }
    Step 'state' 'ok' "provisioned before as $($manifest.name). -SmokeOnly, so nothing on it is changed"
    Invoke-Smoke (Test-ClaudeAuth)
    Finish 0
}

# ── -Restart ────────────────────────────────────────────────────────────────
#
# `atrium stop`, then start, never a kill, because a kill would take every runner's pseudo terminal with it. Without
# -Yes this prints what it would do and exits 0. It never registers, enables or disables anything.
#
#   restart-mode   how the room was started, and the state directory it pins
#   restart-cards  the live cards, and which of them block
#   stop           atrium stop, then the room's ports closing
#   start          the same way it was started
#   attach         the hub shows it again under the same name, runner rows intact
if ($Restart) {
    if (-not $manifest) { Fail 'state' 6 "-Restart is for a room this script provisioned, and $Target has no manifest" }
    Step 'state' 'ok' "provisioned before as $($manifest.name)"
    $ports = if ($manifest.ports) { @($manifest.ports) } else { @(7781, 7777) }
    $hdr = @{ 'X-Atrium-Room' = $Name }

    # -- mode: the registration says how the room is started, and whether it is
    # a STICKY stop (registered but switched off, which a start would not undo).
    $ms = if ($os -eq 'windows') {
@'
$x = Sch /Query /TN atrium /XML
if ($LASTEXITCODE -eq 0) {
    'reg=task-logon'
    if (($x | Out-String) -match '<Enabled>false</Enabled>') { 'sticky=True' }
}
'@
    } else {
@'
export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
if [ -f "$HOME/.config/systemd/user/atrium.service" ]; then
  echo reg=systemd-user
  if [ "$(systemctl --user is-enabled atrium 2>/dev/null)" = disabled ]; then echo sticky=True; fi
fi
if [ -f "$HOME/Library/LaunchAgents/io.github.dovholuknf.atrium.plist" ]; then
  echo reg=launchagent
  if launchctl print-disabled "gui/$(id -u)" 2>/dev/null | grep -Eq '"io.github.dovholuknf.atrium" => (disabled|true)'; then echo sticky=True; fi
fi
'@
    }
    $mk = ConvertFrom-KeyValue (Invoke-Remote $ms).Out
    $kind = if ($mk.reg) { $mk.reg } else { 'detached' }
    if ($kind -eq 'detached' -and $manifest.autostart -eq $true) {
        Fail 'restart-mode' 3 'the manifest says autostart was installed, and the registration is not there any more. rerun with -Autostart to register it again, this never does'
    }

    # -- the state directory the room was joined with, pinned for the start.
    $sd = Get-StateDirs
    if ($sd.room_a -and $sd.room_a -ne $Name -and -not $sd.has_w) { Fail 'restart-mode' 6 "room.json under $($sd.dir_a) says $($sd.room_a), and the manifest says $Name" }
    $pin = Resolve-StateDir $sd
    if (-not $pin.Dir) { Fail 'restart-mode' 3 "cannot tell which state directory the room uses: $($pin.Why)" }
    $wtrValue = $null
    $normA = ($sd.dir_a -replace '\\', '/').TrimEnd('/')
    $normP = ($pin.Dir -replace '\\', '/').TrimEnd('/')
    if ($normP -ine $normA) {
        if ($normP -match '^(.+)/hub$') { $wtrValue = $pin.Dir.Substring(0, $pin.Dir.Length - 4) }
        else { Fail 'restart-mode' 3 "the state directory is $($pin.Dir), which is neither ~/.atrium nor WORKTREE_ROOT/hub, so it cannot be pinned" }
    }
    $pinSays = if ($wtrValue) { "state $($pin.Dir), started with WORKTREE_ROOT=$wtrValue" } else { "state $($pin.Dir), started with WORKTREE_ROOT cleared" }
    if ($mk.sticky) {
        Step 'restart-mode' 'fail' "$kind, and it is switched off, so it stays down until it is switched on: run `"$(if ($os -eq 'windows') { 'atrium-service.ps1 start' } else { 'atrium-service.sh start' })`" on $Target (service start). $pinSays"
        Finish 10
    }
    Step 'restart-mode' 'ok' "$kind, $pinSays"

    # -- cards: which are live, and which would be lost mid-thought.
    $cards = $null
    try {
        $tr = Invoke-RestMethod -Uri "http://$HubAddr/v1/tasks" -Headers $hdr -TimeoutSec 15
        $cards = @(@($tr) + @($tr.tasks) | Where-Object { $_ -and $_.id -and $_.status })
    } catch { }
    $blocking = @()
    if ($null -eq $cards) {
        Step 'restart-cards' 'warn' "the hub would not list the cards of $Name, so whether any is mid-turn is not known"
        if (-not $Force) { Step 'restart-cards' 'fail' 'refusing without -Force'; Finish 9 }
    } else {
        $live = @($cards | Where-Object { $_.supervised -eq $true -and $_.status -notin @('done', 'dead', 'shelved', 'backlog') })
        $blocking = @($live | Where-Object { $_.status -eq 'needs-permission' -or ($_.status -eq 'running' -and [int64] $_.idle_seconds -lt 60) })
        $parked = @($live | Where-Object { $blocking -notcontains $_ })
        $name1 = { param($c) "$($c.id) `"$($c.display_title)`" ($($c.status))" }
        $detail = "$($live.Count) live"
        if ($blocking) { $detail += ", mid-turn or waiting on a permission: $((@($blocking | ForEach-Object { & $name1 $_ })) -join '; ')" }
        if ($parked) { $detail += ", will be parked and resumed: $((@($parked | ForEach-Object { & $name1 $_ })) -join '; ')" }
        if ($blocking -and -not $Force) { Step 'restart-cards' 'fail' "$detail. wait, or -Force"; Finish 9 }
        Step 'restart-cards' $(if ($blocking) { 'warn' } else { 'ok' }) $(if ($blocking) { "$detail. -Force given" } else { $detail })
    }
    # The runner rows as they stand, to compare once it is back.
    $rowsBefore = $null
    try {
        $hr = Invoke-RestMethod -Uri "http://$HubAddr/v1/harnesses" -Headers $hdr -TimeoutSec 10
        $rowsBefore = @(@($hr) + @($hr.harnesses) | Where-Object { $_ -and $_.id } | ForEach-Object { "$($_.id)" } | Sort-Object)
    } catch { }

    $portsText = $ports -join ', '
    $startSays = switch -Wildcard ($kind) {
        'detached'     { 'room --detach, through a login shell, pinned to the state above' }
        'task-logon'   { 'schtasks /Run /TN atrium, once the task reads Ready or Queued' }
        'systemd-user' { 'systemctl --user start atrium' }
        'launchagent'  { 'launchctl kickstart gui/<uid>/io.github.dovholuknf.atrium' }
    }
    if (-not $Yes) {
        Step 'stop' 'skip' "would run atrium stop --url $(Get-StopUrl), then wait up to 40s for ports $portsText to close. never a kill"
        Step 'start' 'skip' "would start it with $startSays"
        Step 'attach' 'skip' "would wait up to ${AttachTimeout}s for $Name on the hub, and compare its runner rows$(if ($rowsBefore) { " ($($rowsBefore -join ', '))" })"
        Step 'restart' 'ok' 'plan only. nothing was changed. add -Yes to do it'
        Finish 0
    }

    # -- stop.
    $sp = $(if ($os -eq 'windows') { "`$ports = @($($ports -join ', '))`n" } else { "ports='$($ports -join ' ')'`n" }) + $(if ($os -eq 'windows') {
@'
$ErrorActionPreference = 'Continue'
if (Test-Path $Bin) { & $Bin stop --url $StopUrl 2>&1 | Out-Null }
$end = (Get-Date).AddSeconds(40)
do {
    $open = @($ports | Where-Object { try { $c = New-Object Net.Sockets.TcpClient; $c.Connect('127.0.0.1', $_); $c.Close(); $true } catch { $false } })
    if (-not $open) { break }
    Start-Sleep -Seconds 1
} while ((Get-Date) -lt $end)
if ($open) { "open=$($open -join ',')"; exit 1 }
'closed=1'
'@
    } else {
@'
if [ -x "$Bin" ]; then "$Bin" stop --url $StopUrl >/dev/null 2>&1; fi
n=0
while :; do
  open=""
  for p in $ports; do curl -s -m 2 -o /dev/null "http://127.0.0.1:$p/"; if [ $? -ne 7 ]; then open="$open $p"; fi; done
  if [ -z "$open" ]; then break; fi
  n=$((n+1)); if [ $n -ge 40 ]; then break; fi
  sleep 1
done
if [ -n "$open" ]; then echo "open=$open"; exit 1; fi
echo closed=1
'@
    })
    $r = Invoke-Remote $sp
    $ok = (ConvertFrom-KeyValue $r.Out).closed
    if (-not $ok) { Fail 'stop' 3 "the room's ports $portsText did not all close in 40s. it was not killed: look at ~/.atrium/room/room.log, then stop it by hand" $r.Out }
    Step 'stop' 'done' "atrium stop, ports $portsText closed"

    # A task still reading Running ignores /Run (IgnoreNew), so wait for it.
    if ($kind -eq 'task-logon') {
        $tw = @'
$end = (Get-Date).AddSeconds(30)
do {
    $s = (Sch /Query /TN atrium /V /FO LIST | Where-Object { "$_" -match '^Status:\s*(.+)$' } | ForEach-Object { $Matches[1].Trim() } | Select-Object -First 1)
    if ($s -ne 'Running') { break }
    Start-Sleep -Seconds 1
} while ((Get-Date) -lt $end)
"task=$s"
'@
        $tk = (ConvertFrom-KeyValue (Invoke-Remote $tw).Out).task
        if ($tk -eq 'Running') { Fail 'stop' 3 'the ports closed, but the task still reads Running after 30s, so a /Run would be ignored. it was not killed' }
    }

    # -- start.
    $beforeStart = Get-Date
    $needSince = $beforeStart
    switch ($kind) {
        'detached' {
            $pinW = if ($wtrValue) { $wtrValue } else { '' }
            # TODO: pass --state-dir instead of the environment once `atrium room` has it (@runtime).
            $ds = if ($os -eq 'windows') {
                "`$ErrorActionPreference = 'Continue'`n`$e = Join-Path `$HOME '.atrium\toolchain\room-env.ps1'; if (Test-Path `$e) { . `$e }`n" +
                $(if ($pinW) { "`$env:WORKTREE_ROOT = $(Quote-Ps $pinW)`n" } else { "Remove-Item Env:WORKTREE_ROOT -ErrorAction SilentlyContinue`n" }) +
                "& `$Bin room --detach 2>&1`nexit `$LASTEXITCODE"
            } else {
                "`"`${SHELL:-/bin/sh}`" -lc 'if [ -n `"`$1`" ]; then WORKTREE_ROOT=`"`$1`"; export WORKTREE_ROOT; else unset WORKTREE_ROOT; fi; exec `"`$0`" room --detach' `"`$Bin`" $(Quote-Sh $pinW) 2>&1"
            }
            $r = Invoke-Remote $ds
            if ($r.Code -ne 0) { Fail 'start' 3 'the room would not start' $r.Out }
            Step 'start' 'done' 'room --detach, in the background, pinned to the same state directory'
        }
        'task-logon' {
            $st = @'
$null = Sch /Run /TN atrium
$up = $false
$end = (Get-Date).AddSeconds(30)
while (-not $up -and (Get-Date) -lt $end) {
    Start-Sleep -Seconds 1
    try { $null = Invoke-RestMethod http://127.0.0.1:7781/v1/health -TimeoutSec 2; $up = $true } catch {}
}
if ($up) { 'start=done' } else { 'start=fail the task did not bring the room up in 30s. an Interactive task needs the user logged in at the machine' }
'@
            $kv = ConvertFrom-KeyValue (Invoke-Remote $st).Out
            $w = ($kv.start -split ' ', 2)
            if ($w[0] -ne 'done') { Fail 'start' 3 $(if ($w.Count -gt 1) { $w[1] } else { 'the task did not start' }) }
            Step 'start' 'done' 'schtasks /Run /TN atrium'
        }
        default {
            $vs = if ($kind -eq 'systemd-user') {
                "export XDG_RUNTIME_DIR=`"`${XDG_RUNTIME_DIR:-/run/user/`$(id -u)}`"`nsystemctl --user start atrium 2>&1"
            } else {
                "launchctl kickstart `"gui/`$(id -u)/io.github.dovholuknf.atrium`" 2>&1"
            }
            $r = Invoke-Remote $vs
            if ($r.Code -ne 0) { Fail 'start' 3 "the supervisor would not start the room ($kind)" $r.Out }
            Step 'start' 'done' $startSays
        }
    }

    # -- attach, under the same name, and the runner rows still there.
    function Get-LiveNow {
        try {
            $live = Invoke-RestMethod -Uri "http://$HubAddr/_hub/rooms" -TimeoutSec 5
            $live.rooms | Where-Object { $_.name -eq $Name -and ([datetime] $_.since) -ge $needSince } | Select-Object -First 1
        } catch { $null }
    }
    $deadline = (Get-Date).AddSeconds($AttachTimeout)
    $seen = $null
    do {
        $seen = Get-LiveNow
        if ($seen) { break }
        Start-Sleep -Seconds 2
    } while ((Get-Date) -lt $deadline)
    if ($seen) {
        Start-Sleep -Seconds 5
        $still = Get-LiveNow
        if (-not $still -or $still.since -ne $seen.since) { $seen = $null }
    }
    if (-not $seen) { Fail 'attach' 4 "the hub has no lasting connection from $Name after ${AttachTimeout}s. $(Get-HubLog)" @(Get-HubRoom $Name) }
    $rowsNote = 'runner rows not compared'
    if ($null -ne $rowsBefore) {
        $rowsAfter = $null
        try {
            $hr = Invoke-RestMethod -Uri "http://$HubAddr/v1/harnesses" -Headers $hdr -TimeoutSec 10
            $rowsAfter = @(@($hr) + @($hr.harnesses) | Where-Object { $_ -and $_.id } | ForEach-Object { "$($_.id)" } | Sort-Object)
        } catch { }
        $lost = @($rowsBefore | Where-Object { $rowsAfter -notcontains $_ })
        if ($null -eq $rowsAfter) { $rowsNote = 'runner rows could not be read after the restart' }
        elseif ($lost) { Fail 'attach' 4 "$Name is back, but the runner rows $($lost -join ', ') are gone" }
        else { $rowsNote = "runner rows intact ($($rowsAfter -join ', '))" }
    }
    Step 'attach' 'ok' "$Name on the hub since $(([datetime] $seen.since).ToString('HH:mm:ss')), host $($seen.host), build $($seen.version). $rowsNote"
    # The one write, and only after a restart that worked: the state directory this resolved, for a manifest that did
    # not have it.
    if (-not $manifest.statedir) {
        $manifest | Add-Member -NotePropertyName statedir -NotePropertyValue $pin.Dir -Force
        Save-Manifest
    }
    Finish 0
}

$freshManifest = -not $manifest
if (-not $manifest) {
    $pre = [ordered]@{}
    foreach ($k in $preKeys) { $pre[$k] = if ($k -eq 'service') { [bool] $state.service } else { $state.$k -eq 'True' } }
    $manifest = [pscustomobject]@{
        name = $Name; hub = $hubId; transport = $transport; autostart = $false
        installed = @(); pre = [pscustomobject] $pre
    }
    Step 'state' 'ok' "fresh, will be room $Name"
} else {
    foreach ($f in 'autostart', 'installed', 'transport') {
        if ($null -eq $manifest.$f) {
            $v = switch ($f) { 'autostart' { $true } 'installed' { @() } 'transport' { $transport } }
            $manifest | Add-Member -NotePropertyName $f -NotePropertyValue $v
        }
    }
    Step 'state' 'ok' "provisioned before as $($manifest.name)"
}
$manifest.hub = $hubId
$manifest.transport = $transport
# Autostart, once installed, stays until -Remove. The default applies to a new provision only: a machine with a manifest
# keeps the mode it records, unless -Autostart is given.
$hadAutostartBefore = [bool] $manifest.autostart
$useAutostart = $Autostart -or $hadAutostartBefore -or ($freshManifest -and -not $NoAutostart)
$manifest.autostart = $useAutostart
Save-Manifest

# ── 5. the binary ───────────────────────────────────────────────────────────

$ext = if ($os -eq 'windows') { '.exe' } else { '' }
New-Item -ItemType Directory -Force -Path $work | Out-Null

# Get-Release fetches the release archive for the remote, checks it against
# the release's own checksums.txt, and returns the binary inside it.
function Get-Release {
    $api = if ($Version) { "https://api.github.com/repos/dovholuknf/atrium/releases/tags/$Version" }
           else { 'https://api.github.com/repos/dovholuknf/atrium/releases/latest' }
    try {
        $rel = Invoke-RestMethod -Uri $api -Headers @{ 'User-Agent' = 'atrium-provision' } -TimeoutSec 30
    } catch {
        $code = $_.Exception.Response.StatusCode.value__
        if ($code -eq 404) {
            # No release, and a checkout around the script: build from it. A named -Version is never swapped for it.
            if ($inCheckout -and -not $Version) {
                Step 'fetch' 'warn' 'dovholuknf/atrium has no release on GitHub, so this builds atrium from the checkout the script is in'
                return $null
            }
            $which = if ($Version) { "no release called $Version" } else { 'no release yet' }
            Fail 'fetch' 1 "dovholuknf/atrium has $which on GitHub. -FromCheckout builds the binary from this checkout instead"
        }
        Fail 'fetch' 1 "could not ask GitHub for the release: $($_.Exception.Message)"
    }
    $v = $rel.tag_name
    $base = "atrium_${v}_${os}_$goarch"
    $file = if ($os -eq 'windows') { "$base.zip" } else { "$base.tar.gz" }
    $asset = $rel.assets | Where-Object name -eq $file | Select-Object -First 1
    $sums = $rel.assets | Where-Object name -eq 'checksums.txt' | Select-Object -First 1
    if (-not $asset) { Fail 'fetch' 1 "release $v has no $file for this machine" }
    if (-not $sums) { Fail 'fetch' 1 "release $v has no checksums.txt, so $file cannot be checked" }
    $dir = Join-Path $work "release/$v"
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $archive = Join-Path $dir $file
    Invoke-WebRequest -Uri $asset.browser_download_url -OutFile $archive -UseBasicParsing
    $sumText = (Invoke-WebRequest -Uri $sums.browser_download_url -UseBasicParsing).Content
    if ($sumText -is [byte[]]) { $sumText = [Text.Encoding]::UTF8.GetString($sumText) }
    $want = ($sumText -split "`n" | Where-Object { $_ -match "\s\*?$([regex]::Escape($file))\s*$" } |
        ForEach-Object { ($_ -split '\s+')[0] } | Select-Object -First 1)
    $got = (Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash.ToLower()
    if (-not $want -or $want.ToLower() -ne $got) { Fail 'fetch' 1 "$file does not match the release's checksums.txt" }
    $out = Join-Path $dir $base
    if (Test-Path $out) { Remove-Item -Recurse -Force $out }
    if ($os -eq 'windows') { Expand-Archive -LiteralPath $archive -DestinationPath $dir -Force }
    else { & tar -xzf $archive -C $dir; if ($LASTEXITCODE -ne 0) { Fail 'fetch' 1 "could not unpack $file" } }
    $bin = Join-Path $out "atrium$ext"
    if (-not (Test-Path $bin)) { Fail 'fetch' 1 "$file has no atrium$ext in it" }
    Step 'fetch' 'ok' "release $v, $file, checksum matches"
    $bin
}

function Build-Checkout {
    if (-not $inCheckout) { Fail 'build' 1 '-FromCheckout needs an atrium checkout around this script' }
    $outDir = Join-Path $work "${os}_$goarch"
    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
    $Binary = Join-Path $outDir "atrium$ext"
    $ver = (& "$checkout/scripts/version.ps1")
    $commit = (git -C $checkout rev-parse HEAD 2>$null)
    # Tracked files only, as the Makefile does. See `Tree` in internal/cli/version.go.
    $tree = if (git -C $checkout status --porcelain --untracked-files=no 2>$null) { 'modified' } else { 'clean' }
    $codeId = (& go -C $checkout run ./tools/codeid 2>$null)
    $env:CGO_ENABLED = '0'; $env:GOOS = $os; $env:GOARCH = $goarch
    try {
        $b = & go -C $checkout build -trimpath -ldflags "-s -w -X github.com/dovholuknf/atrium/internal/api.CodeID=$codeId -X github.com/dovholuknf/atrium/internal/cli.Version=$ver -X github.com/dovholuknf/atrium/internal/cli.Commit=$commit -X github.com/dovholuknf/atrium/internal/cli.Tree=$tree" -o $Binary ./cmd/atrium 2>&1
        $bc = $LASTEXITCODE
    } finally {
        Remove-Item Env:CGO_ENABLED, Env:GOOS, Env:GOARCH -ErrorAction SilentlyContinue
    }
    if ($bc -ne 0) { Fail 'build' 1 "go build for $os/$goarch failed" $b }
    $Binary
}

$built = $false
if ($Binary) {
    if (-not (Test-Path -LiteralPath $Binary)) { Fail 'build' 1 "no binary at $Binary" }
} elseif ($FromCheckout) {
    $Binary = Build-Checkout; $built = $true
} else {
    $Binary = Get-Release
    if (-not $Binary) { $Binary = Build-Checkout; $built = $true }
}
$sha = (Get-FileHash -LiteralPath $Binary -Algorithm SHA256).Hash.ToLower()
if ($built -or $PSBoundParameters.ContainsKey('Binary')) { Step 'build' 'ok' "$os/$goarch $($sha.Substring(0, 12))" }

$binChanged = $false
if ($state.binsha -eq $sha) {
    Step 'binary' 'ok' 'same build already there'
} else {
    $remoteNew = if ($os -eq 'windows') { '.atrium/bin/atrium.exe.new' } else { '.local/bin/atrium.new' }
    $c = Copy-ToRemote $Binary $remoteNew
    if ($c.Code -ne 0) { Fail 'binary' 3 'scp failed' $c.Out }
    # A running room is wound down first, because a running exe on Windows cannot be replaced. Step 7 starts it.
    $swap = if ($os -eq 'windows') {
@'
if (Test-Path $Bin) {
    try { & $Bin stop --url $StopUrl 2>&1 | Out-Null } catch {}
    $null = Sch /End /TN atrium
    # A card's atrium-control (`control`, or `mcp-relay`) runs this exe for the life of its session, so it is never waited on or killed.
    function Get-Wound { Get-CimInstance Win32_Process -Filter "Name='atrium.exe'" -ErrorAction SilentlyContinue | Where-Object { $_.ExecutablePath -eq $Bin -and $_.CommandLine -notmatch ' "?(control|mcp-relay)"?( |$)' } }
    $deadline = (Get-Date).AddSeconds(20)
    while ((Get-Wound) -and (Get-Date) -lt $deadline) { Start-Sleep -Milliseconds 500 }
    Get-Wound | ForEach-Object { Stop-Process -Id $_.ProcessId -Force }
    Start-Sleep -Milliseconds 500
    Remove-Item -Force "$Bin.old" -ErrorAction SilentlyContinue
    Move-Item -Force $Bin "$Bin.old"
}
Move-Item -Force "$Bin.new" $Bin
& $Bin version
'@
    } else {
@'
if [ -x "$Bin" ]; then
  "$Bin" stop --url $StopUrl >/dev/null 2>&1 || true
  n=0; while pgrep -f "$Bin room" >/dev/null 2>&1 && [ $n -lt 40 ]; do sleep 0.5; n=$((n+1)); done
  pkill -9 -f "$Bin room" 2>/dev/null || true
fi
chmod +x "$Bin.new" && mv -f "$Bin.new" "$Bin" && "$Bin" version
'@
    }
    $r = Invoke-Remote $swap
    if ($r.Code -ne 0) { Fail 'binary' 3 'could not put the binary in place' $r.Out }
    $binChanged = $true
    $where = if ($os -eq 'windows') { '~\.atrium\bin\atrium.exe' } else { '~/.local/bin/atrium' }
    Step 'binary' 'done' "$where, $((($r.Out | Select-Object -First 1) -replace '\s+', ' ').Trim())"
}

# The toolchain: go (the version in go.mod), Git for Windows with its bash, pwsh and node, into the remote user's home.
# The room reads PATH once at start, so it runs before the join and the start.
if ($NoToolchain) {
    Step 'toolchain' 'skip' '-NoToolchain'
} else {
    & pwsh -NoProfile -File (Join-Path $PSScriptRoot 'room-toolchain.ps1') $Target -Tools git,pwsh,go,node -Ssh $Ssh @(if ($GitVersion) { '-GitVersion'; $GitVersion }) @(if ($SshOption) { '-SshOption'; $SshOption -join ',' }) *>&1 | ForEach-Object { Write-Host $_ }
    if ($LASTEXITCODE -ne 0) { Step 'toolchain' 'warn' "room-toolchain exited $LASTEXITCODE. rerun: room-toolchain.ps1 $Target -Tools git,pwsh,go,node" }
}

# ── 6. join this hub ────────────────────────────────────────────────────────

if ($state.joinedroom -eq $Name -and $joinedId -eq $hubId) {
    Step 'join' 'ok' "already joined as $Name over $transport"
} else {
    # The overlay's credential first, before anything is minted, because it is the one thing this script cannot make.
    $jwt = $null
    if ($transport -eq 'ziti') {
        if ($ZitiJwt) {
            if (-not (Test-Path -LiteralPath $ZitiJwt)) { Fail 'overlay' 7 "no JWT at $ZitiJwt" }
            $jwt = (Get-Content -LiteralPath $ZitiJwt -Raw).Trim()
            $from = $ZitiJwt
        } elseif ($ZitiJwtCommand) {
            $cmd = $ZitiJwtCommand.Replace('{name}', $Name)
            $o = & pwsh -NoProfile -NonInteractive -Command $cmd 2>&1
            $jwt = $o | ForEach-Object { "$_".Trim() } |
                Where-Object { $_ -match '^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$' } | Select-Object -Last 1
            if (-not $jwt) { Fail 'overlay' 7 'the -ZitiJwtCommand printed no JWT' $o }
            $from = 'the -ZitiJwtCommand'
        } else {
            Fail 'overlay' 7 ("the hub links over ziti, so $Name needs its own identity on your network. " +
                "issue an enrollment JWT for it, for example ``ziti edge create identity $Name -a atrium-rooms -o $Name.jwt``, " +
                "then pass -ZitiJwt $Name.jwt, or name that command with -ZitiJwtCommand")
        }
        Step 'overlay' 'ok' "an enrollment JWT for $Name from $from"
    }
    if ($transport -eq 'zrok') {
        if ($state.zrokenv -ne 'True') {
            Fail 'overlay' 7 ("the hub links over zrok, and $Target has no zrok environment. " +
                "zrok is an account before it is a share, and enabling one takes your account token, which this does not carry. " +
                "run it there yourself: ssh $Target zrok2 enable <your account token>")
        }
        Step 'overlay' 'ok' "$Target has a zrok environment"
    }

    # A name already in use on the hub is reused only when nothing ever joined with it. One that has connected belongs
    # to some machine.
    $line = Get-HubRoom $Name
    if ($line -and $line -notmatch 'never connected') {
        Fail 'join' 4 "the hub already has a room called $Name that has connected before. pass -Name, or remove it: atrium rooms rm $Name --force" @($line)
    }
    $mintFlags = @('--link', $Link)
    if ($LinkAdvertise) { $mintFlags += @('--link-advertise', $LinkAdvertise) }
    if ($transport -eq 'ziti') { $mintFlags += @('--service', $zitiService) }
    $replaced = $null
    $stale = Get-StaleHubTransport $line $transport
    if ($stale) {
        $rm = Invoke-Hub @('rooms', 'rm', $Name)
        if ($rm.Code -ne 0) { Fail 'join' 4 "the hub holds $Name over $stale, it never connected, and it would not remove it to add it over $transport" $rm.Out }
        $replaced = $stale
        $line = $null
    }
    if (-not $line) {
        $a = Invoke-Hub (@('rooms', 'add', $Name, '--transport', $transport) + $mintFlags)
        if ($a.Code -ne 0) { Fail 'join' 4 "the hub would not add $Name" $a.Out }
    }
    # `rooms token` prints the string alone, so it is what is read. The one
    # `rooms add` printed is retired by it.
    $t = Invoke-Hub (@('rooms', 'token', $Name) + $mintFlags)
    $token = ($t.Out | Where-Object { $_.Trim() } | Select-Object -Last 1).Trim()
    if ($t.Code -ne 0 -or -not $token) { Fail 'join' 4 "the hub would not mint a join string for $Name" $t.Out }

    # The JWT travels as a file, never as an argument. On Unix it goes on the script's stdin into a 0600 file, and on
    # Windows it is copied with scp. It is deleted there whatever happened.
    if ($os -eq 'windows') {
        $zflag = ''
        if ($jwt) {
            $tmp = Join-Path ([IO.Path]::GetTempPath()) ("atrium-" + [guid]::NewGuid().ToString('N') + '.jwt')
            try {
                [IO.File]::WriteAllText($tmp, $jwt)
                $c = Copy-ToRemote $tmp '.atrium/provision/enroll.jwt'
            } finally { Remove-Item -LiteralPath $tmp -Force -ErrorAction SilentlyContinue }
            if ($c.Code -ne 0) { Fail 'join' 4 'could not copy the JWT over' $c.Out }
            $zflag = " --openziti (Join-Path `$P 'enroll.jwt')"
        }
        # Continue, because Windows PowerShell with Stop turns the first line a native command writes to stderr into a
        # terminating error.
        $js = "`$ErrorActionPreference = 'Continue'`n" +
              "`$rc = 1`n" +
              "try { & `$Bin room join $(Quote-Ps $token)$zflag --no-run 2>&1 | ForEach-Object { `"`$_`" }; `$rc = `$LASTEXITCODE } " +
              "finally { Remove-Item (Join-Path `$P 'enroll.jwt') -Force -ErrorAction SilentlyContinue }`n" +
              # The binary's own exit code. Windows PowerShell would otherwise exit 1 for any stderr line, which is
              # where the join logs.
              "exit `$rc"
    } else {
        $js = ''
        $zflag = ''
        if ($jwt) {
            $js = "( umask 077; cat > `"`$P/enroll.jwt`" <<'EOF'`n$jwt`nEOF`n)`n"
            $zflag = " --openziti `"`$P/enroll.jwt`""
        }
        $js += "`"`$Bin`" room join $(Quote-Sh $token)$zflag --no-run 2>&1`nrc=`$?`nrm -f `"`$P/enroll.jwt`"`nexit `$rc"
    }
    $j = Invoke-Remote $js
    $token = $null
    $jwt = $null
    if ($j.Code -ne 0) { Fail 'join' 4 "the remote could not join as $Name" $j.Out }
    $detail = "joined as $Name over $transport"
    if ($transport -eq 'direct') { $detail += " to $LinkAdvertise" }
    if ($transport -eq 'ziti') { $detail += ", identity enrolled on the remote" }
    if ($replaced) { $detail += ". the hub's entry for it over $replaced, which never connected, was added again over $transport" }
    Step 'join' 'done' $detail
}
# Where the join wrote room.json, kept for -Restart (see Get-StateDirs).
Set-ManifestStateDir

# git_root, so the room's clones are looked for under the shared folder. Before any start, because `room set` refuses a
# database a running room holds. A rerun that finds the room up reads the settings it serves instead, and git_root,
# which the room does not serve, is compared with the manifest. A difference is a warn carrying the command to run once
# the room is stopped.
#
# scm_root, so a pasted link has somewhere to clone to: a room with none answers no_scm_root and is passed over. The
# shared folder or the work root's git folder when there is one, else ~/git. A work root also sets reviews_root and
# context_handoff_dir.
$scm = if ($sharedDir) { $sharedDir } else { '~/git' }
$want = [ordered]@{}
if ($sharedDir) { $want['git_root'] = $sharedDir }
$want['scm_root'] = $scm
if ($workRoot) { $want['reviews_root'] = (Format-WorkPath $workRoot) + '/reviews'; $want['context_handoff_dir'] = (Format-WorkPath $workRoot) + '/handoff' }
$served = @{ scm_root = 'git_scm_root'; reviews_root = 'reviews_root'; context_handoff_dir = 'context_handoff_dir' }
$stepOf = @{ git_root = 'git-root'; scm_root = 'scm-root'; reviews_root = 'reviews-root'; context_handoff_dir = 'handoff-dir' }
$have = $null; $setNow = @()
# With a work root the room's own `atrium room setup --apply` does it all, after the join and before any start: the root
# and its folders, the tool caches, the four settings above, and the agent pack. The pack's source is this machine's
# clone of the hub's mirror, sent as a tarball, because the room's /git/hub forwarder is tokenized per card.
$packSent = $false; $packCommit = $null; $script:packRunners = $null
if ($workRoot -or -not $NoAgentPack) {
    if (-not $NoAgentPack) {
        $pk = New-PackSource -HubAddr $HubAddr -Repo $AgentPackRepo -Branch $AgentPackBranch -OutDir $work
        if (-not $pk.Ok) { Step 'agent-pack' 'warn' "$($pk.Why). the hub mirrors $AgentPackRepo only when it is watched there. rerun when it is" }
        else {
            $c = Copy-ToRemote $pk.Tgz '.atrium/provision/pack-src.tgz'
            if ($c.Code -ne 0) { Step 'agent-pack' 'warn' "could not copy the pack to $remoteHost ($(($c.Out | Select-Object -Last 1)))" }
            else {
                $u = Invoke-Remote (Get-PackUnpackScript $os)
                if ($u.Code -ne 0) { Step 'agent-pack' 'warn' "$remoteHost could not unpack the pack ($(($u.Out | Select-Object -Last 1)))" }
                else { $packSent = $true; $packCommit = $pk.Commit; $script:packRunners = @($pk.Runners) }
            }
        }
    }
    $ap = Invoke-RoomSetup 'apply' -UsePackDir:$packSent
    switch ($ap.Kind) {
        'ok' { Show-SetupRows $ap }
        default {
            if ($packSent) { Invoke-Remote $(if ($os -eq 'windows') { 'Remove-Item -LiteralPath (Join-Path $HOME ''.atrium\provision\pack-src''), (Join-Path $HOME ''.atrium\provision\pack-src.tgz'') -Recurse -Force -ErrorAction SilentlyContinue' } else { 'rm -rf "$HOME/.atrium/provision/pack-src" "$HOME/.atrium/provision/pack-src.tgz"' }) | Out-Null }
            if ($workRoot) { Step 'work-root' 'fail' "atrium room setup did not answer on ${remoteHost}: $(($ap.Other | Select-Object -First 3) -join ' | ')"; Finish 3 }
            Step 'agent-pack' 'warn' "atrium room setup did not answer on ${remoteHost}, so the agent pack was not installed: $(($ap.Other | Select-Object -First 3) -join ' | ')"
        }
    }
    foreach ($k in $want.Keys) { if (@($ap.Rows | Where-Object { $_.Step -eq $stepOf[$k] -and $_.Status -eq 'done' }).Count) { $setNow += $k } }
    # recorded once the pack is really there, and a run that was told -NoAgentPack records that as its own choice
    if ($packCommit -and @($ap.Rows | Where-Object { $_.Step -eq 'agent-pack' -and $_.Status -in 'ok', 'done' }).Count) { $manifest | Add-Member -NotePropertyName agentpack -NotePropertyValue ([pscustomobject]@{ repo = $AgentPackRepo; branch = $AgentPackBranch; commit = $packCommit; runners = @($script:packRunners) }) -Force }
    if ($ap.Kind -eq 'ok' -and $ap.Code -ne 0) {
        # an administrator's lines were printed. The root is recorded so the rerun after they ran is the same run
        if ($workRoot) { $manifest | Add-Member -NotePropertyName workroot -NotePropertyValue $workRoot -Force }
        Save-Manifest
        Finish $ap.Code
    }
}
if ($state.up7781 -eq 'True' -and -not $workRoot) {
    $rq = if ($os -eq 'windows') {
@'
try { $j = Invoke-RestMethod 'http://127.0.0.1:7781/v1/settings' -TimeoutSec 5
  "git_scm_root=$($j.git_scm_root)"; "reviews_root=$($j.reviews_root)"; "context_handoff_dir=$($j.context_handoff_dir)"; 'read=ok' } catch { 'read=fail' }
'@
    } else {
@'
j=$(curl -fsS -m 5 http://127.0.0.1:7781/v1/settings 2>/dev/null) || { echo read=fail; exit 0; }
for k in git_scm_root reviews_root context_handoff_dir; do echo "$k=$(printf '%s' "$j" | sed -n 's/.*"'"$k"'": *"\([^"]*\)".*/\1/p' | head -1)"; done
echo read=ok
'@
    }
    $have = ConvertFrom-KeyValue (Invoke-Remote $rq).Out
}
foreach ($k in @(if (-not $workRoot) { $want.Keys })) {
    $v = $want[$k]
    $rcmd = "$(if ($os -eq 'windows') { '.\.atrium\bin\atrium.exe' } else { '~/.local/bin/atrium' }) room set $k $v"
    $stop = "stop the room and run: $((@($Ssh) + $SshOption + @($Target)) -join ' ') $rcmd"
    if ($state.up7781 -eq 'True') {
        if ($k -eq 'git_root') {
            if ($manifest -and $manifest.settings -and "$($manifest.settings.git_root)" -and (Format-WorkPath "$($manifest.settings.git_root)") -ieq (Format-WorkPath $v)) { Step $stepOf[$k] 'ok' "the room's git_root is $v (as the first run recorded it)" }
            elseif ($manifest -and $manifest.settings -and "$($manifest.settings.git_root)") { Step $stepOf[$k] 'warn' "the room's git_root was set to $($manifest.settings.git_root), not $v. $stop" }
            else { Step $stepOf[$k] 'warn' "the room is running, so git_root cannot be read or set. $stop" }
            continue
        }
        if ($have.read -ne 'ok') { Step $stepOf[$k] 'warn' "the room is running and its settings could not be read, so $k was not checked. $stop"; continue }
        $cur = "$($have[$served[$k]])"
        $same = if ($v -eq '~/git') { $true } else { (Format-WorkPath $cur) -ieq (Format-WorkPath $v) }
        if ($same) { Step $stepOf[$k] 'ok' "the room's $k is $v" } else { Step $stepOf[$k] 'warn' "the room's $k is '$cur', not $v. $stop" }
        continue
    }
    $sr = if ($os -eq 'windows') {
        "& `$Bin room set $k $(Quote-Ps $v) 2>&1 | ForEach-Object { `"`$_`" }`nexit `$LASTEXITCODE"
    } else {
        "`"`$Bin`" room set $k $(Quote-Sh $v) 2>&1`nexit `$?"
    }
    $sx = Invoke-Remote $sr
    if ($sx.Code -eq 0) { $setNow += $k; Step $stepOf[$k] 'done' "the room's $k is $v" }
    else { Step $stepOf[$k] 'warn' "could not set the room's $k to $v ($(($sx.Out | Select-Object -Last 1))). $stop" }
}
if ($workRoot -or $sharedDir -or $packCommit -or $NoAgentPack) {
    $rec = [ordered]@{}
    if ($manifest.settings) { foreach ($p in $manifest.settings.PSObject.Properties) { $rec[$p.Name] = $p.Value } }
    foreach ($k in $setNow) { $rec[$k] = $want[$k] }
    $manifest | Add-Member -NotePropertyName settings -NotePropertyValue ([pscustomobject]$rec) -Force
    if ($workRoot) { $manifest | Add-Member -NotePropertyName workroot -NotePropertyValue $workRoot -Force }
    if ($NoAgentPack) { $manifest | Add-Member -NotePropertyName agentpack -NotePropertyValue ([pscustomobject]@{ none = $true }) -Force }
    Save-Manifest
}

# ── 7. install the runners asked for ────────────────────────────────────────

# Where each runner comes from: its vendor's own published installer or
# release, nothing else. A runner not listed here is not installed by this.
$triple = switch ("$os/$goarch") {
    'windows/amd64' { 'x86_64-pc-windows-msvc' }  'windows/arm64' { 'aarch64-pc-windows-msvc' }
    'linux/amd64'   { 'x86_64-unknown-linux-musl' } 'linux/arm64' { 'aarch64-unknown-linux-musl' }
    'darwin/amd64'  { 'x86_64-apple-darwin' }     'darwin/arm64'  { 'aarch64-apple-darwin' }
}
$sources = @{
    claude = if ($os -eq 'windows') { 'https://claude.ai/install.ps1' } else { 'https://claude.ai/install.sh' }
    # The package and not the bare binary, because codex needs codex-code-mode-host, codex-resources and codex-path
    # beside it.
    codex  = "https://github.com/openai/codex/releases/latest/download/codex-package-$triple.tar.gz"
    opencode = 'https://registry.npmjs.org/opencode-ai'
    crush    = 'https://registry.npmjs.org/@charmland/crush'
    qwen     = 'https://registry.npmjs.org/@qwen-code/qwen-code'
    pi       = 'https://registry.npmjs.org/@earendil-works/pi-coding-agent'
    copilot  = 'https://registry.npmjs.org/@github/copilot'
    gemini   = 'https://registry.npmjs.org/@google/gemini-cli'
}
# These come from npm alone: node and npm must already be on the room's PATH.
$npmPackage = @{ opencode = 'opencode-ai'; crush = '@charmland/crush'; qwen = '@qwen-code/qwen-code'; pi = '@earendil-works/pi-coding-agent'; copilot = '@github/copilot'; gemini = '@google/gemini-cli' }
function Get-InstallScript {
    param([string] $runner)
    $url = $sources[$runner]
    if ($npmPackage.ContainsKey($runner)) {
        $pkg = $npmPackage[$runner]
        if ($os -eq 'windows') { return (@'
$ErrorActionPreference = 'Continue'; $ProgressPreference = 'SilentlyContinue'
$d = Join-Path $HOME '.local\bin'; New-Item -ItemType Directory -Force $d | Out-Null
$b = Join-Path $d '__RUNNER__.cmd'; $preb = Test-Path $b
if (-not ((Get-Command node -ErrorAction SilentlyContinue) -and (Get-Command npm -ErrorAction SilentlyContinue))) { 'node and npm are not on the PATH'; exit 1 }
$o = & npm install -g --prefix $d --allow-scripts='__PKG__' '__PKG__' 2>&1 | Out-String
if (-not (Test-Path $b)) { $o; 'npm finished but __RUNNER__.cmd is not there'; exit 1 }
if (-not $preb) { "installed=$b" }
"path=$b"; 'via=npm'
'@) -replace '__RUNNER__', $runner -replace '__PKG__', $pkg }
        return (@'
d="$HOME/.local/bin"; b="$d/__RUNNER__"; mkdir -p "$d"
if [ -e "$b" ] || [ -L "$b" ]; then preb=1; else preb=0; fi
sh_=${SHELL:-/bin/sh}
if ! "$sh_" -lc 'command -v node && command -v npm' </dev/null >/dev/null 2>&1; then echo "node and npm are not on the PATH"; exit 1; fi
o=$("$sh_" -lc 'npm install -g --prefix "$HOME/.local" --allow-scripts="__PKG__" "__PKG__"' </dev/null 2>&1) || { echo "$o"; exit 1; }
if [ ! -e "$b" ]; then echo "$o"; echo "npm finished but $b is not there"; exit 1; fi
if [ $preb = 0 ]; then echo "installed=$b"; fi
echo "path=$b"; echo "via=npm"
'@) -replace '__RUNNER__', $runner -replace '__PKG__', $pkg
    }
    if ($os -eq 'windows') {
        switch ($runner) {
            'claude' { return @"
`$b = Join-Path `$HOME '.local\bin\claude.exe'; `$s = Join-Path `$HOME '.local\share\claude'
`$preb = Test-Path `$b; `$pres = Test-Path `$s
`$o = powershell -NoProfile -ExecutionPolicy Bypass -Command "```$ProgressPreference='SilentlyContinue'; irm $url | iex" *>&1
if (-not (Test-Path `$b)) { `$o; exit 1 }
if (-not `$preb) { "installed=`$b" }; if (-not `$pres -and (Test-Path `$s)) { "installed=`$s" }
"path=`$b"
"@ }
            # codex needs its helpers beside it (see $sources). With node and npm on the PATH, npm's own package puts
            # them in the user's own folder (the prefix is ~\.local\bin). Without, the whole package goes to
            # ~\.local\share\codex\<version> and codex.cmd in ~\.local\bin calls into it, because codex finds its
            # resources relative to its own exe.
            'codex' { return ((@'
$ErrorActionPreference = 'Continue'; $ProgressPreference = 'SilentlyContinue'
$d = Join-Path $HOME '.local\bin'; New-Item -ItemType Directory -Force $d | Out-Null
$b = Join-Path $d 'codex.cmd'; $preb = Test-Path $b
$shims = @('codex', 'codex.cmd', 'codex.ps1') | ForEach-Object { Join-Path $d $_ }
$pre = @{}; foreach ($s in $shims) { $pre[$s] = Test-Path $s }
if ((Get-Command node -ErrorAction SilentlyContinue) -and (Get-Command npm -ErrorAction SilentlyContinue)) {
    $nm = Join-Path $d 'node_modules'; $prem = Test-Path $nm
    $o = & npm install -g --prefix $d '@openai/codex' 2>&1 | Out-String
    if (-not (Test-Path $b)) { $o; 'npm finished but codex.cmd is not there'; exit 1 }
    foreach ($s in $shims) { if (-not $pre[$s] -and (Test-Path $s)) { "installed=$s" } }
    if (-not $prem) { "installed=$nm" } else { "installed=$(Join-Path $nm '@openai\codex')" }
    "path=$b"; 'via=npm'; exit 0
}
$share = Join-Path $HOME '.local\share\codex'; $pres = Test-Path $share
$t = Join-Path $env:TEMP ('codex-' + [guid]::NewGuid().ToString('N')); New-Item -ItemType Directory -Force $t | Out-Null
$tgz = "$t.tgz"
try {
    Invoke-WebRequest '__URL__' -OutFile $tgz -UseBasicParsing
    $o = & tar -xzf $tgz -C $t 2>&1 | Out-String
    if (-not (Test-Path (Join-Path $t 'bin\codex.exe'))) { $o; 'the package had no bin\codex.exe'; exit 1 }
    $v = try { (Get-Content (Join-Path $t 'codex-package.json') -Raw | ConvertFrom-Json).version } catch { $null }
    if (-not $v) { $v = 'latest' }
    New-Item -ItemType Directory -Force $share | Out-Null
    $dest = Join-Path $share $v; $predest = Test-Path $dest
    if (-not $predest) { Move-Item $t $dest }
} finally {
    Remove-Item $tgz -Force -ErrorAction SilentlyContinue
    if (Test-Path $t) { Remove-Item $t -Recurse -Force -ErrorAction SilentlyContinue }
}
$exe = Join-Path $dest 'bin\codex.exe'
Set-Content -Path $b -Encoding ASCII -Value @('@echo off', ('"' + $exe + '" %*'))
if (-not $preb) { "installed=$b" }
if (-not $pres) { "installed=$share" } elseif (-not $predest) { "installed=$dest" }
"path=$b"; 'via=package'
'@) -replace '__URL__', $url) }
        }
    } else {
        switch ($runner) {
            'claude' { return @"
b="`$HOME/.local/bin/claude"; s="`$HOME/.local/share/claude"
if [ -e "`$b" ]; then preb=1; else preb=0; fi; if [ -e "`$s" ]; then pres=1; else pres=0; fi
if command -v curl >/dev/null 2>&1; then o=`$(curl -fsSL '$url' | bash 2>&1); else o=`$(wget -qO- '$url' | bash 2>&1); fi
if [ ! -e "`$b" ]; then echo "`$o"; exit 1; fi
if [ `$preb = 0 ]; then echo "installed=`$b"; fi
if [ `$pres = 0 ] && [ -e "`$s" ]; then echo "installed=`$s"; fi
echo "path=`$b"
"@ }
            # codex needs its helpers beside it (see $sources). With node and npm on a login shell's PATH, npm installs
            # @openai/codex into ~/.local, never with sudo. Without, the whole release package goes to
            # ~/.local/share/codex/<version> and ~/.local/bin/codex is a wrapper that execs into it, because codex finds
            # its resources relative to its own executable. HOME comes from the environment, so a test can point it at a
            # throwaway folder.
            'codex' { return (@'
d="$HOME/.local/bin"; b="$d/codex"; mkdir -p "$d"
if [ -e "$b" ] || [ -L "$b" ]; then preb=1; else preb=0; fi
sh_=${SHELL:-/bin/sh}
if "$sh_" -lc 'command -v node && command -v npm' </dev/null >/dev/null 2>&1; then
  nm="$HOME/.local/lib/node_modules/@openai/codex"
  if [ -e "$nm" ]; then pren=1; else pren=0; fi
  o=$("$sh_" -lc 'npm install -g --prefix "$HOME/.local" @openai/codex' </dev/null 2>&1) || { echo "$o"; exit 1; }
  if [ ! -e "$b" ]; then echo "$o"; echo "npm finished but $b is not there"; exit 1; fi
  if [ $preb = 0 ]; then echo "installed=$b"; fi
  if [ $pren = 0 ]; then echo "installed=$nm"; fi
  echo "path=$b"; echo "via=npm"; exit 0
fi
share="$HOME/.local/share/codex"
if [ -e "$share" ]; then pres=1; else pres=0; fi
t=$(mktemp -d)
if command -v curl >/dev/null 2>&1; then curl -fsSL '__URL__' | tar -xz -C "$t" || { rm -rf "$t"; exit 1; }
else wget -qO- '__URL__' | tar -xz -C "$t" || { rm -rf "$t"; exit 1; }; fi
if [ ! -x "$t/bin/codex" ]; then echo "the package had no bin/codex"; rm -rf "$t"; exit 1; fi
v=$(sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' "$t/codex-package.json" 2>/dev/null | head -1)
[ -n "$v" ] || v=latest
mkdir -p "$share"
if [ -d "$share/$v" ]; then predest=1; rm -rf "$t"; else predest=0; chmod 755 "$t"; mv "$t" "$share/$v" || exit 1; fi
printf '#!/bin/sh\nexec "%s" "$@"\n' "$share/$v/bin/codex" > "$b.tmp" && chmod +x "$b.tmp" && mv -f "$b.tmp" "$b" || exit 1
if [ $preb = 0 ]; then echo "installed=$b"; fi
if [ $pres = 0 ]; then echo "installed=$share"; elif [ $predest = 0 ]; then echo "installed=$share/$v"; fi
echo "path=$b"; echo "via=package"
'@ -replace '__URL__', $url) }
        }
    }
    $null
}

# Test-Runner finds a runner the way the room will: on Windows the user's PATH, and elsewhere a login shell's PATH.
function Test-Runner {
    param([string] $runner)
    $rs = if ($os -eq 'windows') {
@"
`$c = Get-Command '$runner' -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not `$c) { `$c = Get-Command '$runner' -ErrorAction SilentlyContinue | Select-Object -First 1 }
if (-not `$c) {
    foreach (`$x in '.exe', '.cmd') {
        `$h = Join-Path `$HOME ".local\bin\$runner`$x"
        if (Test-Path `$h) { "home=`$h"; break }
    }
    'runner=missing'; exit 0
}
"path=`$(`$c.Source)"
`$job = Start-Job { param(`$n) & `$n --version 2>&1 } -ArgumentList `$c.Source
if (Wait-Job `$job -Timeout 30) { "version=`$((Receive-Job `$job | Select-Object -First 1))"; 'runner=ok' }
else { Stop-Job `$job; 'runner=hung' }
"@
    } else {
@"
sh_=`${SHELL:-/bin/sh}
out=`$("`$sh_" -lc 'command -v $runner' 2>/dev/null)
if [ -z "`$out" ]; then
  if [ -x "`$HOME/.local/bin/$runner" ]; then echo "home=`$HOME/.local/bin/$runner"; fi
  echo runner=missing; exit 0
fi
echo "path=`$out"
v=`$("`$sh_" -lc '$runner --version' </dev/null 2>&1)
rc=`$?
echo "version=`$(printf '%s\n' "`$v" | head -1)"
if [ "`$rc" = 0 ]; then echo runner=ok; else echo runner=broken; fi
"@
    }
    ConvertFrom-KeyValue (Invoke-Remote $rs).Out
}

$bad = 0
foreach ($runner in $Install) {
    if (-not $sources.ContainsKey($runner)) {
        Step "install:$runner" 'fail' "no vendor installer this script knows for $runner. install it yourself"
        $bad++; continue
    }
    $have = Test-Runner $runner
    if ($have.runner -eq 'ok') { Step "install:$runner" 'ok' "already there at $($have.path)"; continue }
    if ($have.home) { Step "install:$runner" 'ok' "already there at $($have.home)"; $installedNow = $true; continue }
    # The trust warning, before anything is fetched. -Install is the consent, and this says what it was consent to.
    $via = if ($runner -eq 'codex') { "(or, when node and npm are there, npm's @openai/codex into ~/.local) " } else { '' }
    if ($npmPackage.ContainsKey($runner)) { $via = "with npm's $($npmPackage[$runner]) into ~/.local, running its install script " }
    Step "install:$runner" 'warn' ("trusting atrium to fetch $($sources[$runner]) $via" + "and run it on $Target. " +
        "if you do not trust that, install $runner yourself and leave -Install off")
    $r = Invoke-Remote (Get-InstallScript $runner)
    $got = @($r.Out | Where-Object { $_ -like 'installed=*' } | ForEach-Object { $_.Substring(10) })
    if ($got) {
        $script:manifest.installed = @(@($script:manifest.installed) + $got | Where-Object { $_ } | Select-Object -Unique)
        Save-Manifest
    }
    if ($r.Code -ne 0) { Fail "install:$runner" 5 "the $runner installer failed" $r.Out }
    Step "install:$runner" 'done' ((ConvertFrom-KeyValue $r.Out).path)
    $installedNow = $true
}

# ~/.local/bin on the user's PATH, when -Install put something there and it is not: the user's own Path in the registry
# on Windows, one marked line in the login profile on Unix. -Remove takes either back out. A room already running is
# restarted, because it read its PATH at start.
$pathChanged = $false
if ($installedNow -and -not $script:manifest.pathadded) {
    $ps = if ($os -eq 'windows') {
@'
$d = Join-Path $HOME '.local\bin'
$cur = [Environment]::GetEnvironmentVariable('Path', 'User')
if (@($cur -split ';') -contains $d) { 'pathadded=' } else {
    $new = if ($cur) { "$cur;$d" } else { $d }
    [Environment]::SetEnvironmentVariable('Path', $new, 'User')
    'pathadded=registry'
}
'@
    } else {
@'
d="$HOME/.local/bin"
lp=$("${SHELL:-/bin/sh}" -lc 'printf %s "$PATH"' 2>/dev/null)
case ":$lp:" in *":$d:"*) echo pathadded=; exit 0;; esac
case "${SHELL##*/}" in
  zsh) f="$HOME/.zprofile";;
  bash) if [ -f "$HOME/.bash_profile" ]; then f="$HOME/.bash_profile"; else f="$HOME/.profile"; fi;;
  *) f="$HOME/.profile";;
esac
printf '\n%s\n' 'export PATH="$HOME/.local/bin:$PATH" # added by atrium provision-room' >> "$f"
echo "pathadded=$f"
'@
    }
    $r = Invoke-Remote $ps
    $kv = ConvertFrom-KeyValue $r.Out
    if ($r.Code -ne 0) { Fail 'path' 5 'could not put ~/.local/bin on PATH' $r.Out }
    if ($kv.pathadded) {
        $script:manifest | Add-Member -NotePropertyName pathadded -NotePropertyValue $kv.pathadded -Force
        Save-Manifest
        $where = if ($kv.pathadded -eq 'registry') { "the user's Path" } else { $kv.pathadded }
        Step 'path' 'done' "~/.local/bin added to $where"
        $pathChanged = $true
    } else {
        Step 'path' 'ok' '~/.local/bin is already on PATH'
    }
}
# A room started with --detach is stopped before autostart takes over, or the service's room would find the ports taken
# and exit.
if (($pathChanged -or ($useAutostart -and -not $hadAutostartBefore)) -and -not $binChanged) {
    $stop = if ($os -eq 'windows') {
        "`$ErrorActionPreference = 'Continue'; if (Test-Path `$Bin) { & `$Bin stop --url `$StopUrl 2>&1 | Out-Null }; Start-Sleep -Seconds 3"
    } else {
        "if [ -x `"`$Bin`" ]; then `"`$Bin`" stop --url `$StopUrl >/dev/null 2>&1; sleep 3; fi"
    }
    $null = Invoke-Remote $stop
}

# ── 8. run it: in the background, or through autostart ───────────────────────

$startedAt = Get-Date
$startedNow = $false
if (-not $useAutostart) {
    # Through a login shell on Unix, so the room gets the PATH a person's terminal has. On Windows the toolchain's
    # room-env.ps1 goes first when there is one, because the machine Path alone can put a Cygwin git ahead of Git for
    # Windows.
    $ds = if ($os -eq 'windows') { "`$ErrorActionPreference = 'Continue'`n`$e = Join-Path `$HOME '.atrium\toolchain\room-env.ps1'; if (Test-Path `$e) { . `$e }`n& `$Bin room --detach 2>&1`nexit `$LASTEXITCODE" }
          else { "`"`${SHELL:-/bin/sh}`" -lc 'exec `"`$0`" room --detach' `"`$Bin`" 2>&1" }
    $r = Invoke-Remote $ds
    if ($r.Code -ne 0) { Fail 'start' 3 'the room would not start' $r.Out }
    $said = ($r.Out -join ' ')
    if ($said -match 'already answers') { $startWord = 'ok'; Step 'start' 'ok' 'already running, no autostart' }
    else { $startWord = 'done'; Step 'start' 'done' 'in the background with room --detach, no autostart. it stops at restart or logout' }
} else {
    # The service scripts go over first, with LF endings for Unix, because a shell script with carriage returns does not
    # run.
    $files = if ($os -eq 'windows') {
        @(@('scripts/atrium-service.ps1', 'scripts'), @('scripts/atrium-autostart.ps1', 'scripts'))
    } else {
        @(@('scripts/atrium-service.sh', 'scripts'), @('packaging/atrium.service', 'packaging'),
          @('packaging/atrium.plist', 'packaging'))
    }
    $stage = Join-Path $work "${os}_$goarch/files"
    New-Item -ItemType Directory -Force -Path $stage | Out-Null
    $mk = if ($os -eq 'windows') { "New-Item -ItemType Directory -Force -Path (Join-Path `$P 'scripts') | Out-Null" }
          else { "mkdir -p `"`$P/scripts`" `"`$P/packaging`"" }
    $null = Invoke-Remote $mk
    foreach ($f in $files) {
        $src = Join-Path $PSScriptRoot "../$($f[0])"
        if (-not (Test-Path $src)) { Fail 'autostart' 3 "$($f[0]) is not beside this script" }
        $dst = Join-Path $stage (Split-Path -Leaf $f[0])
        $text = [IO.File]::ReadAllText($src)
        if ($os -ne 'windows') { $text = $text -replace "`r`n", "`n" }
        [IO.File]::WriteAllText($dst, $text)
        $c = Copy-ToRemote $dst ".atrium/provision/$($f[1])/$(Split-Path -Leaf $f[0])"
        if ($c.Code -ne 0) { Fail 'autostart' 3 "scp of $($f[0]) failed" $c.Out }
    }

    if ($os -eq 'windows') {
        $as = Get-WindowsAutostartScript
    } else {
        $as = "LINGER=$(if ($Linger) { '1' } else { '' })`n" + @'
S="$P/scripts/atrium-service.sh"
u="$HOME/.config/systemd/user/atrium.service"
p="$HOME/Library/LaunchAgents/io.github.dovholuknf.atrium.plist"
if { [ -f "$u" ] && grep -q "^ExecStart=$Bin room" "$u"; } || { [ -f "$p" ] && grep -q "$Bin\" room" "$p"; }; then
  echo autostart=ok
else
  o=$(ATRIUM_EXE="$Bin" ATRIUM_SERVICE_VERB=room ATRIUM_LINGER="$LINGER" bash "$S" install 2>&1) || { echo "$o"; exit 1; }
  echo autostart=done
  case "$o" in *"not loaded now"*) echo "start=warn the LaunchAgent loads at the next desktop login, there is no GUI session now";; esac
fi
if [ "$(uname -s)" = Linux ]; then
  if systemctl --user is-active --quiet atrium; then echo start=ok; else
    systemctl --user start atrium 2>&1 && echo start=done || echo "start=fail systemctl --user start atrium failed"
  fi
elif launchctl print "gui/$(id -u)/io.github.dovholuknf.atrium" >/dev/null 2>&1; then echo start=ok
elif curl -fs --max-time 3 http://127.0.0.1:7781/v1/health >/dev/null 2>&1; then
  echo "start=ok the room answers. the LaunchAgent loads at a desktop login, so a reboot with nobody logged in leaves it down until auto-login is on"
else
  last=$(/bin/zsh -l -c 'exec "$0" room --detach --db "$HOME/.atrium/atrium.db"' "$Bin" 2>&1 | tail -n 1)
  if curl -fs --max-time 3 http://127.0.0.1:7781/v1/health >/dev/null 2>&1; then
    echo "start=done started detached, since the LaunchAgent needs a desktop login. a reboot with nobody logged in leaves the room down until auto-login is on, and a later login loads the LaunchAgent, whose room finds the port taken and is restarted every 10s while this one runs"
  else echo "start=warn the LaunchAgent is not loaded (it needs a desktop login) and a detached start did not answer: $last"
  fi
fi
'@
    }
    $r = Invoke-Remote $as
    $kv = ConvertFrom-KeyValue $r.Out
    if ($r.Code -ne 0 -or -not $kv.autostart) { Fail 'autostart' 3 'the service install failed' $r.Out }
    Step 'autostart' $kv.autostart $(if ($os -eq 'windows') { 'logon task atrium, RunLevel Limited' } elseif ($os -eq 'linux') { 'systemd user unit atrium.service' } else { 'LaunchAgent io.github.dovholuknf.atrium' })
    $startStatus = ($kv.start -split ' ', 2)
    $startWord = $startStatus[0]
    # A start the logon task could not make and `room --detach` did (a warn) is still a room started NOW, so the attach
    # wait wants a connection made after it.
    if ($kv.started -eq '1') { $startedNow = $true }
    Step 'start' $startWord $(if ($startStatus.Count -gt 1) { $startStatus[1] } else { '' })
    if ($startWord -eq 'fail') { Finish 3 }
}

# ── 9. attached to the hub ──────────────────────────────────────────────────

# The hub's own connection list and not `rooms ls`, which infers "attached" from the last twenty seconds. A room started
# by this run has to show a connection made after it started, and still be there a few seconds later, which catches a
# room that died with the ssh session.
$needSince = if ($startWord -eq 'done' -or $startedNow) { $startedAt } else { [datetime]::MinValue }
function Get-Live {
    try {
        $live = Invoke-RestMethod -Uri "http://$HubAddr/_hub/rooms" -TimeoutSec 5
        $live.rooms | Where-Object { $_.name -eq $Name -and ([datetime] $_.since) -ge $needSince } |
            Select-Object -First 1
    } catch { $null }
}
$deadline = (Get-Date).AddSeconds($AttachTimeout)
$seen = $null
do {
    $seen = Get-Live
    if ($seen) { break }
    Start-Sleep -Seconds 2
} while ((Get-Date) -lt $deadline)
if ($seen) {
    Start-Sleep -Seconds 5
    $still = Get-Live
    if (-not $still -or $still.since -ne $seen.since) { $seen = $null; $dropped = $true }
}
if (-not $seen) {
    $why = if ($dropped) { "$Name attached and then went away. it may have died with the ssh session: try -Autostart" }
           else { "the hub has no live connection from $Name after ${AttachTimeout}s. $(Get-HubLog)" }
    Fail 'attached' 4 $why @(Get-HubRoom $Name)
}
Step 'attached' 'ok' "$Name on the hub since $(([datetime] $seen.since).ToString('HH:mm:ss')), host $($seen.host), build $($seen.version)"

# ── 10. the runners ─────────────────────────────────────────────────────────

foreach ($runner in @($Runners + $Install | Select-Object -Unique)) {
    if ($runner -notmatch '^[A-Za-z0-9._-]+$') { Step "runner:$runner" 'fail' 'not a command name'; $bad++; continue }
    $kv = Test-Runner $runner
    switch ($kv.runner) {
        'ok'      { Step "runner:$runner" 'ok' "$($kv.version) at $($kv.path)" }
        'missing' {
            if ($kv.home) { Step "runner:$runner" 'fail' "installed at $($kv.home), but that folder is not on PATH" }
            else { Step "runner:$runner" 'fail' 'not on PATH. -Install fetches it from its vendor, if you trust that' }
            $bad++
        }
        'hung'    { Step "runner:$runner" 'fail' "found at $($kv.path), --version did not return in 30s"; $bad++ }
        default   { Step "runner:$runner" 'fail' "found at $($kv.path), --version failed"; $bad++ }
    }
}

# ── 11. atrium-control for the room's claude sessions ──────────────────────

# The stdio control server, in an MCP config file the room's claude runner row names, so a claude session on this room
# can call atrium_say, atrium_done and atrium_peers. The hub's own control MCP is loopback only. See
# docs/fabric/cross-room-say-design.md.
#
# Not `claude mcp add --scope user`, because the claude row passes --strict-mcp-config, so a session reads only the
# servers an --mcp-config file lists. Strict stays, because a user-scope server that prompts for authentication blocks a
# supervised launch.
#
# One registered by somebody else is left alone. Never a failure: the room works without it.
if (@($Runners + $Install) -contains 'claude') {
    $ms = if ($os -eq 'windows') {
@'
"home=$HOME"
"bin=$Bin"
$f = Join-Path $A 'mcp.json'
if (Test-Path $f) { 'file=' + [Convert]::ToBase64String([IO.File]::ReadAllBytes($f)) }
'@
    } else {
@'
echo "home=$HOME"
echo "bin=$Bin"
[ -f "$A/mcp.json" ] && echo "file=$(base64 < "$A/mcp.json" | tr -d '\n')"
'@
    }
    $kv = ConvertFrom-KeyValue (Invoke-Remote $ms).Out
    $sep = if ($os -eq 'windows') { '\' } else { '/' }
    $mcpPath = ("$($kv.home)" + $sep + '.atrium' + $sep + 'mcp.json')
    if ($os -eq 'windows') { $mcpPath = $mcpPath -replace '\\', '/' }
    $want = [ordered]@{ type = 'stdio'; command = "$($kv.bin)"; args = @('control') }
    $doc = $null
    if ($kv.file) {
        try { $doc = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($kv.file)) | ConvertFrom-Json -AsHashtable }
        catch { $doc = $null }
    }
    $fileWord = $null
    if ($kv.file -and -not $doc) {
        $fileWord = 'bad'
    } else {
        if (-not $doc) { $doc = [ordered]@{} }
        if (-not $doc.Contains('mcpServers')) { $doc['mcpServers'] = [ordered]@{} }
        $have = $doc['mcpServers']['atrium-control']
        if ($have -and "$($have.command)" -eq "$($kv.bin)") { $fileWord = 'ok' }
        elseif ($have) { $fileWord = 'other' }
        else {
            if (-not $doc.Contains('_comment')) {
                $doc['_comment'] = 'The MCP servers an atrium-launched claude session gets. Named by an ABSOLUTE path ' +
                    'in the claude runner row, which passes --strict-mcp-config --mcp-config <this file>. Written by ' +
                    'scripts/provision-room.ps1.'
            }
            $doc['mcpServers']['atrium-control'] = $want
            $tmp = Join-Path $work 'mcp.json'
            New-Item -ItemType Directory -Force (Split-Path $tmp) | Out-Null
            [IO.File]::WriteAllText($tmp, ($doc | ConvertTo-Json -Depth 8))
            $c = Copy-ToRemote $tmp '.atrium/mcp.json'
            if ($c.Code -ne 0) { $fileWord = 'fail' }
            else {
                $fileWord = 'done'
                if (-not $kv.file) {
                    $script:manifest | Add-Member -NotePropertyName mcpfile -NotePropertyValue $true -Force
                    Save-Manifest
                }
            }
        }
    }

    # The runner row, through the hub, because PowerShell here can edit JSON on any remote without jq or python there.
    $rowWord = 'skip'
    if ($fileWord -in @('ok', 'done')) {
        try {
            $hdr = @{ 'X-Atrium-Room' = $Name }
            $rows = Invoke-RestMethod -Uri "http://$HubAddr/v1/harnesses" -Headers $hdr -TimeoutSec 10
            $row = @($rows) + @($rows.harnesses) | Where-Object { $_ -and $_.id -eq 'claude' } | Select-Object -First 1
            if (-not $row) { $rowWord = 'norow' }
            else {
                $args0 = @($row.args | Where-Object { $_ -ne $null })
                $i = [Array]::IndexOf($args0, '--mcp-config')
                if ($i -ge 0 -and $i + 1 -lt $args0.Count -and $args0[$i + 1] -eq $mcpPath) { $rowWord = 'ok' }
                elseif ($i -ge 0) { $rowWord = 'otherrow' }
                else {
                    $row.args = @('--mcp-config', $mcpPath) + $args0
                    $res0 = @($row.resume_args | Where-Object { $_ -ne $null })
                    if ([Array]::IndexOf($res0, '--mcp-config') -lt 0) { $row.resume_args = $res0 + @('--mcp-config', $mcpPath) }
                    $body = $row | ConvertTo-Json -Depth 8
                    Invoke-RestMethod -Method Put -Uri "http://$HubAddr/v1/harnesses/claude" -Headers $hdr `
                        -ContentType 'application/json' -Body $body -TimeoutSec 10 | Out-Null
                    $rowWord = 'done'
                }
            }
        } catch { $rowWord = 'fail' }
    }

    switch ("$fileWord/$rowWord") {
        'ok/ok'   { Step 'mcp' 'ok' "atrium-control is in $mcpPath and the claude runner row names it" }
        { $_ -in 'done/done', 'done/ok', 'ok/done' } {
            Step 'mcp' 'done' "atrium-control in $mcpPath, named by the claude runner row with --mcp-config"
        }
        { $_ -like 'other/*' } { Step 'mcp' 'warn' "$mcpPath already has an atrium-control that runs something else. left as it is" }
        { $_ -like 'bad/*' }   { Step 'mcp' 'warn' "$mcpPath is not JSON. left as it is. its sessions cannot answer other rooms" }
        { $_ -like 'fail/*' }  { Step 'mcp' 'warn' "could not copy $mcpPath. its sessions cannot answer other rooms" }
        { $_ -like '*/norow' } { Step 'mcp' 'warn' "wrote $mcpPath, but the room has no claude runner row to name it" }
        { $_ -like '*/otherrow' } { Step 'mcp' 'warn' "wrote $mcpPath, but the claude runner row already names another --mcp-config. left as it is" }
        default   { Step 'mcp' 'warn' "wrote $mcpPath, but could not set the claude runner row. its sessions cannot answer other rooms" }
    }
}

# ── 11b. the status line ────────────────────────────────────────────────────

# The status line on every room is `atrium statusline`. Only the `statusLine` key of the account's settings.json is
# merged in, a settings.json.statusline-<stamp>.bak is written first, and nothing is touched when the key already holds
# the wanted value. Never a failure: the room works without it, and room-check.ps1 flags the gap.
#
# settings.json is round-tripped through ConvertFrom-Json and ConvertTo-Json, so the whole file may be reformatted and
# an ISO date string may change form.
if (@($Runners + $Install) -contains 'claude') {
    $slProbe = if ($os -eq 'windows') {
@'
"home=$($HOME -replace '\\', '/')"
New-Item -ItemType Directory -Force (Join-Path $HOME '.claude') | Out-Null
$f = Join-Path $HOME '.claude\settings.json'
if (Test-Path -LiteralPath $f) { 'file=' + [Convert]::ToBase64String([IO.File]::ReadAllBytes($f)) }
'@
    } else {
@'
echo "home=$HOME"
mkdir -p "$HOME/.claude"
[ -f "$HOME/.claude/settings.json" ] && echo "file=$(base64 < "$HOME/.claude/settings.json" | tr -d '\n')"
'@
    }
    $slk = ConvertFrom-KeyValue (Invoke-Remote $slProbe).Out
    if (-not $slk.home) {
        Step 'statusline' 'warn' "could not read the home folder on $Name, so no status line was set. rerun"
    } else {
        $slExe = "$($slk.home.TrimEnd('/'))/$(if ($os -eq 'windows') { '.atrium/bin/atrium.exe' } else { '.local/bin/atrium' })"
        # Quoted only when a space needs it: Claude Code on Windows draws nothing for a quoted program path.
        $slCmd = if ($slExe -match ' ') { '"' + $slExe + '" statusline' } else { "$slExe statusline" }

        $slSettings = 'ok'
        $slDoc = $null
        if ($slk.file) {
            try { $slDoc = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($slk.file)) | ConvertFrom-Json }
            catch { $slDoc = $null }
        }
        if ($slk.file -and -not $slDoc) { $slSettings = 'bad' }
        else {
            if (-not $slDoc) { $slDoc = [pscustomobject]@{} }
            $slWant = [pscustomobject]@{ type = 'command'; command = $slCmd }
            $slHave = $slDoc.PSObject.Properties['statusLine']
            if ($slHave -and "$($slHave.Value.type)" -eq 'command' -and "$($slHave.Value.command)" -eq $slCmd) { $slSettings = 'ok' }
            else {
                $stamp = Get-Date -Format 'yyyyMMdd-HHmmss'
                $bak = if ($os -eq 'windows') {
                    "`$f = Join-Path `$HOME '.claude\settings.json'`nif (Test-Path -LiteralPath `$f) { Copy-Item -LiteralPath `$f `"`$f.statusline-$stamp.bak`"; 'bak=1' }"
                } else {
                    "f=`"`$HOME/.claude/settings.json`"; if [ -f `"`$f`" ]; then cp `"`$f`" `"`$f.statusline-$stamp.bak`" && echo bak=1; fi"
                }
                $bk = ConvertFrom-KeyValue (Invoke-Remote $bak).Out
                if ($slk.file -and -not $bk.bak) {
                    # An existing file with no backup is not rewritten.
                    $slSettings = 'nobak'
                } else {
                    $slDoc | Add-Member -NotePropertyName statusLine -NotePropertyValue $slWant -Force
                    $slTmpJ = Join-Path $work 'settings.json'
                    New-Item -ItemType Directory -Force (Split-Path $slTmpJ) | Out-Null
                    [IO.File]::WriteAllText($slTmpJ, ($slDoc | ConvertTo-Json -Depth 20), [Text.UTF8Encoding]::new($false))
                    $c = Copy-ToRemote $slTmpJ '.claude/settings.json'
                    $slSettings = if ($c.Code -eq 0) { 'done' } else { 'fail' }
                }
            }
        }

        switch ($slSettings) {
            'ok'    { Step 'statusline' 'ok' "$slCmd is the status line" }
            'done'  { Step 'statusline' 'done' "status line set to $slCmd, settings.json backed up first" }
            'nobak' { Step 'statusline' 'warn' "could not back up settings.json on $Name, so it was not changed and has no status line. rerun" }
            'bad'   { Step 'statusline' 'warn' "$($slk.home)/.claude/settings.json is not JSON. left as it is, so no status line" }
            default { Step 'statusline' 'warn' "could not copy settings.json to $Name. rerun" }
        }
    }
}

# The clone, made by room-git.ps1 init. Its `room-git cwd ok <path>` line is
# where the smoke card below runs, when init succeeded.
$clonePath = $null
if ($Repo -ne 'none') { & pwsh -NoProfile -File (Join-Path $PSScriptRoot 'room-git.ps1') init $Name -Target $Target -Ssh $Ssh -Scp $Scp @(if ($sharedDir) { '-GitRoot'; $sharedDir }) @(if ($GitVersion) { '-GitVersion'; $GitVersion }) @(if ($SshOption) { '-SshOption'; $SshOption -join ',' }) *>&1 | ForEach-Object { Write-Host $_; if ("$_" -match '^room-git cwd ok (.+)$') { $clonePath = $Matches[1].Trim() } }; if ($LASTEXITCODE -ne 0) { $clonePath = $null; Step 'git' 'warn' "room-git init exited $LASTEXITCODE. rerun: room-git.ps1 init $Name -Target $Target" } }

# The permission gate, after the hooks: room-gate.ps1 keeps only atrium's own (hook --event permission) and takes the old
# atrium-perm-hook.ps1 entry and file out. It copies nothing to the room.
& pwsh -NoProfile -File (Join-Path $PSScriptRoot 'room-gate.ps1') $Name -Target $Target -Ssh $Ssh -Scp $Scp @(if ($SshOption) { '-SshOption'; $SshOption -join ',' }) *>&1 | ForEach-Object { Write-Host $_ }; if ($LASTEXITCODE -ne 0) { Step 'gate' 'warn' "room-gate exited $LASTEXITCODE. rerun: room-gate.ps1 $Name -Target $Target" }

# Defender, on a Windows room, after the clone so its build folder and worktrees are known. See room-defender.ps1.
if ($os -eq 'windows') {
    if ($NoDefender) {
        Step 'defender' 'skip' '-NoDefender'
    } else {
        & pwsh -NoProfile -File (Join-Path $PSScriptRoot 'room-defender.ps1') $Name -Target $Target -Ssh $Ssh @(if ($clonePath) { '-Clone'; $clonePath }) @(if ($User) { '-Runner'; $User }) @(if ($SshOption) { '-SshOption'; $SshOption -join ',' }) *>&1 | ForEach-Object { Write-Host $_ }
        if ($LASTEXITCODE -ne 0) { Step 'defender' 'warn' "room-defender exited $LASTEXITCODE. rerun: room-defender.ps1 $Name -Target $Target" }
    }
}

# The folders the room may launch in, once the room is up and the clone is there, and before the smoke launches a card.
Invoke-AllowedFolders

$authState = Test-ClaudeAuth

if ($bad -gt 0) { Finish 5 }

Invoke-Smoke $authState

# The project's requirements, last and read only. -NoSmoke, because the smoke has just run. What it finds is a warn, and
# each unmet line names its fix and who runs it.
$req = Join-Path $checkout 'atrium.requirements.yaml'
if ($Repo -eq 'none') {
    Step 'requirements' 'skip' '-Repo none'
} elseif (-not (Test-Path $req)) {
    Step 'requirements' 'skip' "no atrium.requirements.yaml beside this script. run room-check.ps1 $Name from a checkout"
} else {
    & pwsh -NoProfile -File (Join-Path $PSScriptRoot 'room-check.ps1') $Name -Target $Target -NoSmoke -Ssh $Ssh @(if ($SshOption) { '-SshOption'; $SshOption -join ',' }) *>&1 | ForEach-Object { Write-Host $_ }
    $rc = $LASTEXITCODE
    if ($rc -eq 0) { Step 'requirements' 'ok' "$Name meets atrium.requirements.yaml" }
    else { Step 'requirements' 'warn' "room-check exited ${rc}: the room works, and the lines above say what is unmet and who fixes it. rerun: room-check.ps1 $Name -Target $Target" }
}
Finish 0
