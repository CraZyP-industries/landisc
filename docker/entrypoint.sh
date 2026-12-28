#!/bin/sh
# LanDisc container entrypoint.
# Samba needs to bind ports 139/445, so by default landiscd runs as root inside
# an unprivileged container (no --privileged, no loop devices, no FUSE).
# Set LANDISC_RUN_AS=landisc to drop to the unprivileged landisc user; then
# disable SMB (smb.enabled: false) or publish only ports above 1024.
set -e
mkdir -p /var/lib/landisc /library
if [ "${LANDISC_RUN_AS:-root}" != "root" ] && [ "$(id -u)" = "0" ]; then
  chown -R "$LANDISC_RUN_AS" /var/lib/landisc
  exec setpriv --reuid="$LANDISC_RUN_AS" --regid="$LANDISC_RUN_AS" --init-groups /usr/local/bin/landiscd "$@"
fi
exec /usr/local/bin/landiscd "$@"
