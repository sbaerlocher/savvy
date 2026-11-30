#!/usr/bin/env bash
# @command structure:reset-db
# @description Drop, recreate and re-seed the dev database for a clean structural run
set -euo pipefail

plugin_dir="$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
project_root="$(CDPATH='' cd -- "$plugin_dir/../.." && pwd)"
cd "$project_root"

# shellcheck source=.dde/lib/postgres.sh
. "$plugin_dir/../lib/postgres.sh"
# Drop only the database this checkout's api uses: dde rewrites it per worktree
# (savvy vs savvy_<suffix>). No fallback name: guessing here drops someone
# else's data.
DB_NAME=$(dde_app_db_name structure:reset-db) || exit 1
postgres_container=$(dde_postgres structure:reset-db) || exit 1

# `db:migrate-reset` prompts for confirmation and dies on EOF, so it cannot be
# used non-interactively. DROP ... WITH (FORCE) needs PG 13+; dde ships 18.x.
docker exec -i "$postgres_container" psql -U postgres -v ON_ERROR_STOP=1 -v name="$DB_NAME" >/dev/null <<'SQL'
DROP DATABASE IF EXISTS :"name" WITH (FORCE);
CREATE DATABASE :"name" OWNER postgres;
SQL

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
