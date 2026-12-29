#!/bin/sh
# Stop and disable atrium before the files go away, and not on an upgrade. Both packaging systems run this script for
# both:
#
#   deb  prerm gets `remove`, or `upgrade <version>` when a newer one is coming
#   rpm  preun gets `0` for the last copy going away, `1` when one is replacing another
#
# Disabling on an upgrade would turn atrium off without a word, so an upgrade returns at once.

set -e

case "${1:-}" in
    upgrade|failed-upgrade|deconfigure|1)
        exit 0
        ;;
esac

say() { echo "atrium: $*"; }

command -v systemctl >/dev/null 2>&1 || exit 0

# Which accounts to clean up. There may have been several installs, so this reads the linger directory and the symlink
# in each account's .wants directory, and adds the account that ran this command. Best effort: a stale home directory
# must not fail the removal.
users=""
if [ -d /var/lib/systemd/linger ]; then
    for f in /var/lib/systemd/linger/*; do
        [ -e "$f" ] || continue
        users="$users $(basename "$f")"
    done
fi
[ -n "${SUDO_USER:-}" ] && users="$users $SUDO_USER"

for u in $users; do
    [ "$u" = "root" ] && continue
    uid="$(id -u "$u" 2>/dev/null || true)"
    home="$(getent passwd "$u" | cut -d: -f6)"
    [ -n "$uid" ] || continue
    [ -n "$home" ] || continue

    link="$home/.config/systemd/user/default.target.wants/atrium.service"

    if [ -d "/run/user/$uid" ] && command -v runuser >/dev/null 2>&1; then
        # `disable --now` stops it with SIGTERM, the daemon's own wind-down, and removes the symlink. KillMode=mixed in
        # the unit stops systemd killing the whole cgroup.
        runuser -u "$u" -- \
            env XDG_RUNTIME_DIR="/run/user/$uid" \
                DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" \
                systemctl --user disable --now atrium.service 2>/dev/null || true
    fi

    # A dangling symlink makes every later `systemctl --user` call print a warning.
    [ -L "$link" ] && rm -f "$link"
done

say "stopped and disabled where it was enabled. lingering was left alone:"
say "it may have been on before atrium, and turning it off is not ours to do."
exit 0
