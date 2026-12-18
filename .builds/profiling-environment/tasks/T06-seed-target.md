# T06 Deploy: Add the profiling seed target

## Requirements

PRF-SEED-008, PRF-SEED-005

## Guides

`agent-guides/profiling.md`, `writing.md`.

## Exemplars

- `deploy/profiling/Makefile` (T04), root `Makefile` `dev_seed_run` and
  `dev_seed_cmd` for running a Go command from `backend/`.

## Steps

1. Add `seed` to `deploy/profiling/Makefile`: open SSH local forwards
   (`ssh -N -L 25432:127.0.0.1:5432`) to the global host, and to `sgp` and
   `deu` on 25433 and 25434; stop them on exit with a `trap`. Build each DSN
   from the database user, database name, and the password file in
   `.secrets/`, URI-encoded.
2. Run `go run ./cmd/profiling-seed` in `backend/` with the T05 variables,
   `PROFILING_ACCOUNTS_FILE=deploy/profiling/.state/accounts.json`, and base
   URLs `http://$(SGP_IP)` and `http://$(DEU_IP)`. Pass `HUB_USERS`, `ORGS`,
   and `ORG_USERS` through.
3. Root `Makefile`: add `profiling-seed` delegating to it, requiring the three
   IPs, with a comment and `.PHONY` entry. It depends on `$(dev_tools)` for
   sqlc output.

## Tests

- `make -n profiling-seed GLOBAL_IP=192.0.2.1 SGP_IP=192.0.2.2 DEU_IP=192.0.2.3`
  shows the forwards and the seeder command.
- Without the IPs it prints the usage and fails.

## Checks

`make fmt`, `git diff --check`.

## Acceptance

- One command seeds both regions from the control host.

## Carried over
- From T05: the seeder reads PROFILING_GLOBAL_DSN, PROFILING_SGP_DSN, PROFILING_DEU_DSN, PROFILING_SGP_BASE_URL, PROFILING_DEU_BASE_URL, PROFILING_SECRETS_DIR (identity_digest_key, profiling_user_password), PROFILING_CONFIG_DIR (deploy/profiling, relative paths resolve from backend/), PROFILING_ACCOUNTS_FILE, and optional HUB_USERS, ORGS, ORG_USERS. Run it as `go run ./cmd/profiling-seed` in backend/. Exit 2 means a bad variable, exit 1 a seeding failure. It refuses a database that already holds seeded accounts, so each deploy seeds once. Hub handles are `prf<region>00-<n as 11 digits>`, not `prf-<region>-<n>`. A relative PROFILING_SECRETS_DIR, PROFILING_CONFIG_DIR, and PROFILING_ACCOUNTS_FILE resolve against backend/, so pass absolute paths.
