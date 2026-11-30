# shellcheck shell=bash
# Shared by the dde hooks and plugins that talk to the dde stock postgres.
#
# dde_postgres <log-prefix> [describe-json]
#   Prints the name of the dde stock postgres container once it accepts TCP
#   connections. Postgres is not one of dde's global services, so
#   `dde system:up` never starts it; when no container is running this starts
#   it via `dde system:service:up postgres`, pinned to the project's postgres
#   version. Callers that already ran `dde project:describe --output=json`
#   pass its output to skip a second describe.
#
#   The probe goes over TCP (-h 127.0.0.1) on purpose: on a fresh volume the
#   image runs initdb with a temporary server that only listens on the unix
#   socket and then restarts, so a socket probe can report ready too early.
#   60s covers initdb on slow hosts.
#
# dde_app_db_name <log-prefix>
#   Prints the database name from the api container's DATABASE_URL. dde
#   rewrites it per worktree (savvy vs savvy_<suffix>), so this is the only
#   reliable source. Reads the container config, so it also works while the
#   api is restarting or stopped.

# Resolve the project from this file, not the caller's cwd: describe and
# compose run outside the checkout see no project.
DDE_PROJECT_ROOT=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)

# Running dde postgres container whose dde.version label matches $1 exactly or
# as a dotted prefix (describe may say 18 where the label says 18.3); any
# version when $1 is empty.
_dde_postgres_running() {
	docker ps \
		--filter "label=dde.managed=true" \
		--filter "label=dde.service=postgres" \
		--format '{{.Label "dde.version"}} {{.Names}}' |
		awk -v v="$1" 'v == "" || $1 == v || index($1, v ".") == 1 { print $2; exit }'
}

dde_postgres() {
	local prefix=$1 describe_json=${2-} container version started=0
	if [ -z "$describe_json" ]; then
		describe_json=$(dde project:describe -C "$DDE_PROJECT_ROOT" --output=json </dev/null 2>/dev/null || true)
	fi
	version=$(printf '%s' "$describe_json" |
		jq -r '.data.services[]? | select(.name == "postgres") | .version // empty' 2>/dev/null || true)
	# Several dde postgres versions can run side by side; without the version
	# the wrong one may be picked, so say so.
	if [ -z "$version" ]; then
		echo "$prefix: warning: could not resolve the postgres version via 'dde project:describe', using any dde postgres container" >&2
	fi
	local up_args=(-n postgres)
	[ -z "$version" ] || up_args+=(--service-version="$version")
	for _ in $(seq 1 30); do
		container=$(_dde_postgres_running "$version")
		if [ -n "$container" ] &&
			docker exec "$container" pg_isready -h 127.0.0.1 -U postgres -q; then
			printf '%s\n' "$container"
			return 0
		fi
		if [ -z "$container" ] && [ "$started" = 0 ]; then
			started=1
			echo "$prefix: dde stock postgres ${version:-(any version)} not running, starting it" >&2
			# A concurrent caller may have started it a moment earlier, which
			# makes this start fail; only a still-missing container is fatal.
			if ! dde system:service:up "${up_args[@]}" </dev/null >&2 &&
				[ -z "$(_dde_postgres_running "$version")" ]; then
				echo "$prefix: 'dde system:service:up ${up_args[*]}' failed (docker daemon down or dde not on PATH?)" >&2
				return 1
			fi
		fi
		sleep 2
	done
	echo "$prefix: dde stock postgres ${version:-(any version)} not ready within 60s (label dde.service=postgres)" >&2
	echo "$prefix: check 'dde system:service:up ${up_args[*]}'" >&2
	return 1
}

dde_app_db_name() {
	local prefix=$1 api db_url db_name
	api=$(cd "$DDE_PROJECT_ROOT" && docker compose ps -a -q api 2>/dev/null | head -1 || true)
	if [ -z "$api" ]; then
		echo "$prefix: no api container, run 'dde project:up' first" >&2
		return 1
	fi
	db_url=$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$api" |
		sed -n 's/^DATABASE_URL=//p' | head -1)
	# Strip query string, then take the path segment after the last slash.
	db_name=${db_url%%\?*}
	db_name=${db_name##*/}
	if [ -z "$db_url" ] || [ -z "$db_name" ]; then
		echo "$prefix: could not determine database name from the api container's DATABASE_URL" >&2
		return 1
	fi
	printf '%s\n' "$db_name"
}
