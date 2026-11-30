#!/usr/bin/env bash
# @command structure:reset-db
# @description Drop, recreate and re-seed the dev database for a clean structural run
set -euo pipefail

plugin_dir="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
project_root="$(CDPATH='' cd -- "$plugin_dir/../.." && pwd)"
cd "$project_root"

# Drop only the database this checkout's api uses: dde rewrites it per worktree
# (savvy vs savvy_<suffix>), so read it from the running api container like
# db:ensure does. No fallback name: guessing here drops someone else's data.
if [ -z "$(docker compose ps -q api 2>/dev/null || true)" ]; then
	echo "structure:reset-db: api container not running, cannot determine database name" >&2
	echo "structure:reset-db: run 'dde project:up' first" >&2
	exit 1
fi
db_url=$(docker compose exec -T api printenv DATABASE_URL 2>/dev/null || true)
DB_NAME=${db_url%%\?*}
DB_NAME=${DB_NAME##*/}
if [ -z "$db_url" ] || [ -z "$DB_NAME" ]; then
	echo "structure:reset-db: could not determine database name from api DATABASE_URL" >&2
	exit 1
fi

# shellcheck source=.dde/lib/postgres.sh
. "$plugin_dir/../lib/postgres.sh"
postgres_container=$(dde_postgres structure:reset-db) || exit 1

# `db:migrate-reset` prompts for confirmation and dies on EOF, so it cannot be
# used non-interactively. DROP ... WITH (FORCE) needs PG 13+; dde ships 18.x.
docker exec "$postgres_container" psql -U postgres -v ON_ERROR_STOP=1 \
	-c "DROP DATABASE IF EXISTS \"${DB_NAME}\" WITH (FORCE);" \
	-c "CREATE DATABASE \"${DB_NAME}\" OWNER postgres;" >/dev/null

# The api container auto-migrates on boot (AUTO_MIGRATE=true); restarting it is
# the cheapest way to rebuild the schema the seed then fills.
docker compose restart api >/dev/null

for i in $(seq 1 30); do
	if docker compose exec -T api wget --no-verbose --tries=1 --spider \
		http://localhost:8080/health 2>/dev/null; then
		break
	fi
	if [ "$i" = "30" ]; then
		echo "structure:reset-db: api did not come back within 60s" >&2
		exit 1
	fi
	sleep 2
done

dde project:db:seed >/dev/null
echo "structure:reset-db: ${DB_NAME} recreated and seeded"
