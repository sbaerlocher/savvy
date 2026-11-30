#!/usr/bin/env bash
# @command db:ensure
# @description Create the app database on the dde stock postgres if it doesn't exist yet
set -euo pipefail

# Anchor docker compose to this project regardless of the caller's cwd
# (COMPOSE_PROJECT_NAME / checkout-dir overrides stay safe).
plugin_dir=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
cd "$plugin_dir/../.."

# shellcheck source=.dde/lib/postgres.sh
. "$plugin_dir/../lib/postgres.sh"
# dde derives the db name per worktree (savvy vs savvy_<suffix>), so read it
# from the api container instead of hardcoding it.
db_name=$(dde_app_db_name db:ensure) || exit 1
postgres_container=$(dde_postgres db:ensure) || exit 1

# CREATE DATABASE has no IF NOT EXISTS, so guard on pg_database. The name goes
# in as a psql variable (:'name' literal, :"name" identifier) so quotes in it
# cannot break the SQL; psql only interpolates those on stdin, not with -c.
exists=$(docker exec -i "$postgres_container" psql -U postgres -tA -v name="$db_name" <<'SQL'
SELECT 1 FROM pg_database WHERE datname = :'name';
SQL
)
if [ "$exists" = "1" ]; then
	echo "db:ensure: ${db_name} already exists"
	exit 0
fi

docker exec -i "$postgres_container" psql -U postgres -v ON_ERROR_STOP=1 -v name="$db_name" <<'SQL'
CREATE DATABASE :"name" OWNER postgres;
SQL
echo "db:ensure: ${db_name} created"
