#!/bin/sh
# Enable atrium for the person who ran the install, and explain it when it cannot.
#
# The unit is a user unit and this script runs as root. A plain `systemctl enable` looks for a system unit, `--user`
# talks to root's own manager, and `--global` enables it for every user. So this finds the one human who typed the
# install command and enables it for them.
#
# ATRIUM_NO_ENABLE=1   install the files and touch nothing else.
# ATRIUM_NO_LINGER=1   enable it, but do not survive logout.
#
# deb calls this with `configure <old-version>`, and rpm with `1` for an install or `2` for an upgrade. Neither is read,
# because everything below is idempotent.

set -e

UNIT=atrium.service
UNIT_PATH=/usr/lib/systemd/user/atrium.service

say() { echo "atrium: $*"; }

if [ "${ATRIUM_NO_ENABLE:-}" = "1" ]; then
    say "ATRIUM_NO_ENABLE=1, so nothing was enabled."
    say "when you want it:  systemctl --user enable --now atrium"
    exit 0
fi

if ! command -v systemctl >/dev/null 2>&1; then
    say "no systemctl on this machine, so there is nothing to enable."
    say "run it yourself:  atrium run --db \$HOME/.atrium/atrium.db"
    exit 0
fi

# Who installed this. SUDO_USER is set by sudo, PKEXEC_UID by polkit, and DOAS_USER by doas.
#
# A bare `root` is an unattended install, such as a container build, and nothing is enabled for it.
target_user="${SUDO_USER:-}"
if [ -z "$target_user" ] && [ -n "${PKEXEC_UID:-}" ]; then
    target_user="$(getent passwd "$PKEXEC_UID" | cut -d: -f1)"
fi
if [ -z "$target_user" ]; then
    target_user="${DOAS_USER:-}"
fi

if [ -z "$target_user" ] || [ "$target_user" = "root" ]; then
    say "installed to /usr/bin/atrium."
    say "this looks like an unattended install, so nothing was enabled: there is"
    say "no logged-in person here whose session a runner could belong to."
    say ""
    say "as the person who will use it, not as root:"
    say "  systemctl --user enable --now atrium"
    say "  loginctl enable-linger \$USER    # to survive logging out"
    exit 0
fi

target_uid="$(id -u "$target_user" 2>/dev/null || true)"
target_home="$(getent passwd "$target_user" | cut -d: -f6)"
if [ -z "$target_uid" ] || [ -z "$target_home" ]; then
    say "cannot resolve the account '$target_user', so nothing was enabled."
    exit 0
fi

# The database directory. The unit names the database, and with the directory missing it would fail at logon, where
# nobody sees it.
if [ ! -d "$target_home/.atrium" ]; then
    mkdir -p "$target_home/.atrium"
    chown "$target_user" "$target_home/.atrium" 2>/dev/null || true
fi

# Lingering keeps atrium running after logout. First, because `enable-linger` starts the user's systemd manager, which
# creates the /run/user/$uid that everything below talks to.
if [ "${ATRIUM_NO_LINGER:-}" = "1" ]; then
    say "ATRIUM_NO_LINGER=1: atrium will stop when $target_user logs out."
else
    loginctl enable-linger "$target_user" 2>/dev/null || \
        say "could not enable lingering for $target_user (continuing)."
fi

# Talk to somebody else's user manager. Root has neither XDG_RUNTIME_DIR nor the session bus for another account, so
# both are named. runuser and not `su -`, because it reads none of that account's shell configuration.
run_as_user() {
    runuser -u "$target_user" -- \
        env XDG_RUNTIME_DIR="/run/user/$target_uid" \
            DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$target_uid/bus" \
            "$@"
}

enabled=no
if [ -d "/run/user/$target_uid" ] && command -v runuser >/dev/null 2>&1; then
    if run_as_user systemctl --user daemon-reload 2>/dev/null; then
        if run_as_user systemctl --user enable --now "$UNIT" 2>/dev/null; then
            enabled=yes
        fi
    fi
fi

if [ "$enabled" = "no" ]; then
    # The fallback writes the symlink that `systemctl --user enable` would, which needs no running manager. Atrium then
    # starts at their next login and not now.
    wants="$target_home/.config/systemd/user/default.target.wants"
    mkdir -p "$wants"
    ln -sf "$UNIT_PATH" "$wants/$UNIT"
    chown -R "$target_user" "$target_home/.config/systemd" 2>/dev/null || true
    say "enabled atrium for $target_user at their next login."
    say "there was no running user manager to start it in right now."
    say "to start it without waiting:  systemctl --user start atrium"
    say "next: open the board at http://127.0.0.1:7778, then run  atrium hook install"
    exit 0
fi

say "atrium is enabled and running for $target_user."
say "  systemctl --user status atrium"
say "  journalctl --user -u atrium -f"
say "next: open the board at http://127.0.0.1:7778, then run  atrium hook install"
exit 0
