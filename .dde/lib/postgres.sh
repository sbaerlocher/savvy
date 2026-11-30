# shellcheck shell=bash
# Shared by the dde hooks and plugins that talk to the dde stock postgres.
#
# dde_postgres <log-prefix>
#   Prints the name of the dde stock postgres container once it accepts TCP
#   connections. Postgres is not one of dde's global services, so
#   `dde system:up` never starts it; when no container is running this starts
#   it via `dde system:service:up postgres`, pinned to the project's postgres
#   version when `dde project:describe` reports one.
#
#   The probe goes over TCP (-h 127.0.0.1) on purpose: on a fresh volume the
#   image runs initdb with a temporary server that only listens on the unix
#   socket and then restarts, so a socket probe can report ready too early.
#   60s covers initdb on slow hosts.
dde_postgres() {
	local prefix=$1 container version started=0 project_root
	# Resolve the project from this file, not the caller's cwd: describe run
	# outside the checkout reports no services and loses the version pin.
	project_root=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../.." && pwd)
	# Several dde postgres versions can run side by side; pick the one this
	# project uses (dde.version label). If describe yields no version, fall back
	# to any dde postgres container.
	version=$(dde project:describe -C "$project_root" --output=json </dev/null 2>/dev/null |
		jq -r '.data.services[]? | select(.name == "postgres") | .version // empty' 2>/dev/null || true)
	local filters=(--filter "label=dde.managed=true" --filter "label=dde.service=postgres")
	local up_args=(-n postgres)
	if [ -n "$version" ]; then
		filters+=(--filter "label=dde.version=$version")
		up_args+=(--service-version="$version")
	fi
	for _ in $(seq 1 30); do
		container=$(docker ps "${filters[@]}" --format '{{.Names}}' | head -1)
		if [ -n "$container" ] &&
			docker exec "$container" pg_isready -h 127.0.0.1 -U postgres -q; then
			printf '%s\n' "$container"
			return 0
		fi
		if [ -z "$container" ] && [ "$started" = 0 ]; then
			started=1
			echo "$prefix: dde stock postgres ${version:-(any version)} not running, starting it" >&2
			# A concurrent caller may have created the container a moment
			# earlier, which makes this start fail; keep polling in that case.
			if ! dde system:service:up "${up_args[@]}" </dev/null >&2 &&
				[ -z "$(docker ps -a -q "${filters[@]}" | head -1)" ]; then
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
