#!/bin/sh
# Starts the server as an unprivileged user.
#
# The image runs as uid 1000. A data directory that the container engine
# created on the host for a bind mount belongs to root; start the container as
# root (--user 0) in that case, and the entrypoint hands the directory to
# PUID:PGID and switches to that user before the server starts.
set -eu

data_dir=/aiproxy
puid=${PUID:-1000}
pgid=${PGID:-1000}

uid=$(id -u)
if [ "$uid" -ne 0 ]; then
  if [ ! -w "$data_dir" ]; then
    echo "aiproxy: $data_dir is not writable by uid $uid." >&2
    echo "aiproxy: make it writable on the host, or start the container as root (--user 0) to have it handed over to uid $puid." >&2
  fi
  exec aiproxy "$@"
fi

case "$puid$pgid" in
  *[!0-9]*)
    echo "aiproxy: PUID and PGID must be numbers, got '$puid' and '$pgid'." >&2
    exit 1
    ;;
esac

# Root is kept only when it is asked for.
if [ "$puid" -eq 0 ]; then
  exec aiproxy "$@"
fi

if [ "$(stat -c '%u:%g' "$data_dir")" != "$puid:$pgid" ]; then
  chown -R "$puid:$pgid" "$data_dir"
fi

umask "${UMASK:-022}"
exec su-exec "$puid:$pgid" aiproxy "$@"
