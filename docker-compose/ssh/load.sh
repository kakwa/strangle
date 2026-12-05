#!/bin/sh
# Load the shared test SSH key and the demo internal secret into the SQLite
# database of the default server configuration (config/server.yml).
#
# Splices the private key from id_ed25519 into the __SSH_PRIVATE_KEY__
# placeholder of load-keys.sqlite.sql and applies the result. The key and
# secret are per-project rows, resolved by project name, so run this after
# the server has started once with the stack-multi/stack-single projects.
#
# Usage:
#   ./load.sh [db-file-or-dsn]
#
# The argument defaults to $STRANGLE_SQLITE_DSN, then to
# sqlite:///tmp/strangle-demo.db (the DSN in config/server.yml). A
# sqlite://, sqlite3:// or file: scheme is stripped to the file path.

set -eu

DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
DB=${1:-${STRANGLE_SQLITE_DSN:-sqlite:///tmp/strangle-demo.db}}

case $DB in
  sqlite://* | sqlite3://*) DB=${DB#*://} ;;
  file://*) DB=${DB#file://} ;;
esac

if [ ! -f "$DB" ]; then
  echo "error: database file $DB not found" >&2
  echo "start the server once (bin/strangle-server) so it creates the" >&2
  echo "database with the projects, then re-run this script" >&2
  exit 1
fi

KEY=$(cat "$DIR/id_ed25519")
SQL=$(sed "s|__SSH_PRIVATE_KEY__|${KEY}|" "$DIR/load-keys.sqlite.sql")

sqlite3 "$DB" <<SQL
$SQL
SQL

echo "loaded ssh key 'deploy' (stack-multi, stack-single) and secret" >&2
echo "'marker_secret' (stack-multi) into $DB" >&2
