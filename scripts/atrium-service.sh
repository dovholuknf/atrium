#!/usr/bin/env bash
# Install, remove, start, stop and inspect atrium as a managed service.
#
#   scripts/atrium-service.sh install
#   scripts/atrium-service.sh status
#   scripts/atrium-service.sh stop
#   scripts/atrium-service.sh start
#   scripts/atrium-service.sh restart
#   scripts/atrium-service.sh uninstall
#
# On Linux it is a systemd user unit, and on macOS a launchd LaunchAgent. Both run as you, because a system service has
# none of your PATH, ssh agent, keychain or Claude Code configuration, and its runners would inherit none.
#
# The Windows half is `scripts/atrium-service.ps1`. Change them together.
#
# Every verb is idempotent, so installing twice never gives two daemons on one database.

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

LABEL="io.github.dovholuknf.atrium"
UNIT="atrium.service"

# --- what we are working with -----------------------------------------------

# ATRIUM_EXE, ATRIUM_DB and ATRIUM_SERVICE_ARGS move the binary, the database and the arguments. They are environment
# and not flags, so they need not be repeated on every verb.
db="${ATRIUM_DB:-$HOME/.atrium/atrium.db}"
extra_args="${ATRIUM_SERVICE_ARGS:-}"

# ATRIUM_SERVICE_VERB=room runs `atrium room`, the daemon attached to the hub this machine joined, and not `atrium run`.
# scripts/provision-room.ps1 installs that. `daemon` runs the standalone daemon, which a hub on the same port refuses.
# Anything else is refused.
verb_run="${ATRIUM_SERVICE_VERB:-run}"
case "$verb_run" in
    run|daemon|room) ;;
    *) echo "ATRIUM_SERVICE_VERB must be run, daemon or room, not $verb_run" >&2
       exit 2 ;;
esac

find_exe() {
    if [ -n "${ATRIUM_EXE:-}" ]; then
        printf '%s' "$ATRIUM_EXE"
        return
    fi
    # PATH first, where a package manager's copy lands. Not the build in this checkout, which moves with the repo.
    if command -v atrium >/dev/null 2>&1; then
        command -v atrium
        return
    fi
    printf ''
}

exe="$(find_exe)"

require_exe() {
    if [ -z "$exe" ] || [ ! -x "$exe" ]; then
        cat >&2 <<EOF
no atrium on PATH, and ATRIUM_EXE is not set.

install one, or say where it is:
  ATRIUM_EXE=/usr/bin/atrium scripts/atrium-service.sh install

a build in this checkout is deliberately not the default: a service pointing at
build.claude/ breaks the moment the repository moves or is rebuilt.
EOF
        exit 1
    fi
}

case "$(uname -s)" in
    Darwin) platform=macos ;;
    Linux)  platform=linux ;;
    *)      echo "this script covers Linux and macOS. on Windows use scripts/atrium-service.ps1." >&2
            exit 1 ;;
esac

say() { echo "atrium: $*"; }

# --- linux, systemd user unit ------------------------------------------------

linux_unit_dir="$HOME/.config/systemd/user"

linux_install() {
    require_exe
    mkdir -p "$linux_unit_dir" "$(dirname "$db")"

    # A packaged atrium already has the vendor unit in /usr/lib/systemd/user, and a second copy in the home directory
    # would hide its upgrades. Otherwise a unit is written into the user directory, with ExecStart pointed at the binary
    # found.
    #
    # A room always gets its own unit, because the vendor unit runs `run`.
    if [ "$verb_run" = run ] && { [ -f /usr/lib/systemd/user/$UNIT ] || [ -f /lib/systemd/user/$UNIT ]; }; then
        say "using the packaged unit in /usr/lib/systemd/user."
    else
        # %h is systemd's own expansion for the user's home.
        #
        # The login shell's PATH is written into the unit, because systemd's bare PATH lacks ~/.local/bin, where claude
        # and codex install. % is doubled because systemd reads it as a specifier. Installing again refreshes it.
        lp="$("${SHELL:-/bin/sh}" -lc 'printf %s "$PATH"' 2>/dev/null || true)"
        lp="${lp//%/%%}"
        tmp_unit="$(mktemp)"
        sed -e "s#^ExecStart=.*#ExecStart=$exe $verb_run --db $db $extra_args#" \
            "$here/packaging/atrium.service" > "$tmp_unit"
        : > "$linux_unit_dir/$UNIT"
        while IFS= read -r line; do
            case "$line" in
                ExecStart=*)
                    if [ -n "$lp" ]; then printf 'Environment="PATH=%s"\n' "$lp" >> "$linux_unit_dir/$UNIT"; fi ;;
            esac
            printf '%s\n' "$line" >> "$linux_unit_dir/$UNIT"
        done < "$tmp_unit"
        rm -f "$tmp_unit"
        say "wrote $linux_unit_dir/$UNIT"
    fi

    systemctl --user daemon-reload

    # Linger is off unless ATRIUM_LINGER=1 asks for it. It goes first, because it starts the user manager, which
    # everything after this needs. The package postinstall makes its own choice.
    if [ "${ATRIUM_LINGER:-}" = "1" ]; then
        loginctl enable-linger "$USER" 2>/dev/null || \
            say "could not enable lingering (continuing). atrium will stop at logout."
    else
        say "lingering is off: atrium stops when you log out. ATRIUM_LINGER=1 keeps it running."
    fi

    # `enable --now` is idempotent in both halves: enabling an enabled unit
    # rewrites the same symlink, and starting a started one is a no-op.
    systemctl --user enable --now "$UNIT"
    say "enabled and running."
    linux_status
}

linux_uninstall() {
    if systemctl --user list-unit-files "$UNIT" >/dev/null 2>&1; then
        # `disable --now` stops it with SIGTERM, the daemon's own wind-down.
        systemctl --user disable --now "$UNIT" 2>/dev/null || true
    fi
    if [ -f "$linux_unit_dir/$UNIT" ]; then
        rm -f "$linux_unit_dir/$UNIT"
        say "removed $linux_unit_dir/$UNIT"
    else
        say "no unit of ours in $linux_unit_dir. nothing to remove there."
    fi
    systemctl --user daemon-reload 2>/dev/null || true

    # Lingering is left on, because it may have been on before atrium.
    say "lingering was left as it is. turn it off yourself if atrium set it:"
    say "  loginctl disable-linger $USER"
}

linux_status() {
    systemctl --user status "$UNIT" --no-pager --lines=0 || true
}

# --- macos, launchd LaunchAgent ----------------------------------------------

macos_plist="$HOME/Library/LaunchAgents/$LABEL.plist"
macos_logdir="$HOME/Library/Logs/atrium"
macos_target="gui/$(id -u)/$LABEL"

macos_install() {
    require_exe
    mkdir -p "$HOME/Library/LaunchAgents" "$macos_logdir" "$(dirname "$db")"

    # The template is rendered, because launchd expands nothing in a plist and every path has to be absolute.
    sed -e "s#@SHELL@#${SHELL:-/bin/zsh}#g" \
        -e "s#@EXE@#$exe#g" \
        -e "s#\" run --db#\" $verb_run --db#" \
        -e "s#@DB@#$db#g" \
        -e "s#@LOGDIR@#$macos_logdir#g" \
        -e "s#@HOME@#$HOME#g" \
        "$here/packaging/atrium.plist" > "$macos_plist"
    say "wrote $macos_plist"

    # `bootstrap` on a label that is already loaded fails and keeps the old plist, so it is booted out first. That may
    # fail, because on a first install there is nothing to boot out.
    launchctl bootout "$macos_target" 2>/dev/null || true

    # `launchctl bootstrap gui/$uid` needs a GUI login session, which ssh or a headless Mac does not have. The plist is
    # already in ~/Library/LaunchAgents, so launchd loads it at the next login, and a failed bootstrap says so.
    if launchctl bootstrap "gui/$(id -u)" "$macos_plist" 2>/dev/null; then
        launchctl enable "$macos_target"
        say "loaded and running."
        macos_status
    else
        say "the agent is written but not loaded now: there is no GUI login session"
        say "(headless, or over ssh). it loads by itself at your next desktop login."
        say "  log in at the screen, or:  launchctl bootstrap gui/$(id -u) $macos_plist"
    fi
}

macos_uninstall() {
    if [ -f "$macos_plist" ]; then
        launchctl bootout "$macos_target" 2>/dev/null || true
        rm -f "$macos_plist"
        say "removed $macos_plist"
    else
        say "no LaunchAgent at $macos_plist. nothing to remove."
    fi
}

macos_status() {
    if [ ! -f "$macos_plist" ]; then
        say "not installed: no $macos_plist"
        return 0
    fi
    # `print` gives the state, the last exit status and the pid.
    launchctl print "$macos_target" 2>/dev/null | \
        grep -E '^\s*(state|pid|last exit code|path) ' || \
        say "loaded but launchctl would not describe it."
    say "log: $macos_logdir/atrium.log"
}

# --- the graceful stop, which is the same on both -----------------------------

# `atrium stop` first, and the init system second. Closing a runner's pseudo terminal takes the runner with it, so the
# wind-down has to come from atrium, and `atrium stop` returns only when it is done.
graceful_stop() {
    if [ -n "$exe" ] && [ -x "$exe" ]; then
        if [ "$verb_run" = room ]; then
            # A room serves its own board on 7781 unless told otherwise.
            "$exe" stop --url "${ATRIUM_ROOM_URL:-http://127.0.0.1:7781}" 2>/dev/null || true
        else
            "$exe" stop 2>/dev/null || true
        fi
    fi
}

# --- verbs -------------------------------------------------------------------

verb="${1:-status}"

case "$verb" in
    install)
        # `if`, not `a && b || c`, which would run the macOS branch when the Linux one fails.
        if [ "$platform" = linux ]; then linux_install; else macos_install; fi
        ;;
    uninstall|remove)
        graceful_stop
        if [ "$platform" = linux ]; then linux_uninstall; else macos_uninstall; fi
        ;;
    start)
        if [ "$platform" = linux ]; then
            systemctl --user start "$UNIT"
        else
            launchctl kickstart "$macos_target"
        fi
        say "started."
        ;;
    stop)
        graceful_stop
        if [ "$platform" = linux ]; then
            systemctl --user stop "$UNIT" 2>/dev/null || true
        else
            # TERM is what the daemon listens for.
            launchctl kill TERM "$macos_target" 2>/dev/null || true
        fi
        say "stopped."
        ;;
    restart)
        graceful_stop
        if [ "$platform" = linux ]; then
            systemctl --user restart "$UNIT"
        else
            launchctl kickstart -k "$macos_target"
        fi
        say "restarted."
        ;;
    status)
        if [ "$platform" = linux ]; then linux_status; else macos_status; fi
        ;;
    *)
        echo "usage: $0 {install|uninstall|start|stop|restart|status}" >&2
        exit 2
        ;;
esac
