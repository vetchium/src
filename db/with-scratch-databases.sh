#!/bin/sh
# Runs a command against migrated scratch tenant and global databases, with
# TENANT_DATABASE_URL and GLOBAL_DATABASE_URL naming their owner role, and
# removes both afterwards. The Go database integration tests read these.
# Usage: db/with-scratch-databases.sh <postgres-image> <command> [args...]
set -eu

postgres_image=${1:?postgres image required}
shift
test "$#" -gt 0 || { echo "command required" >&2; exit 2; }
root=$(cd "$(dirname "$0")/.." && pwd)
run_id="vetchium-integration-$$"
. "$root/db/scratch-postgres.sh"
scratch_setup

# start <container> <migration set>: sets url to the owner URL on a loopback
# port. It runs in this shell, not $(...), so cleanup sees the container.
# SCRATCH_DATABASE_ADDRESS=container uses the container's own address instead,
# for a caller on the engine's host network (make docker-test): Docker Desktop
# publishes a random port under one number in its VM and another on the Mac,
# and `docker port` reports the Mac one.
start() {
    scratch_start "$1" -p 127.0.0.1::5432
    scratch_goose "$1" "$2" up
    case "${SCRATCH_DATABASE_ADDRESS:-published}" in
    published)
        port=$(docker port "$1" 5432/tcp | sed -n 's/^127\.0\.0\.1://p' | head -n 1)
        test -n "$port" || { echo "$1: no published port" >&2; exit 1; }
        address="127.0.0.1:$port"
        ;;
    container)
        ip=$(docker inspect -f "{{(index .NetworkSettings.Networks \"$network\").IPAddress}}" "$1")
        test -n "$ip" || { echo "$1: no address on $network" >&2; exit 1; }
        address="$ip:5432"
        ;;
    *)
        echo "SCRATCH_DATABASE_ADDRESS must be published or container" >&2
        exit 2
        ;;
    esac
    url="postgres://check:check@$address/check?sslmode=disable"
}

echo "==> scratch databases: migrate"
start "$run_id-tenant" migrations
TENANT_DATABASE_URL=$url
start "$run_id-global" global-migrations
GLOBAL_DATABASE_URL=$url
export TENANT_DATABASE_URL GLOBAL_DATABASE_URL

# Not exec: the EXIT trap removes the databases once the command finishes.
"$@"
