# T01 Backend: Accept the profiling environment

## Requirements

PRF-ENV-001

## Guides

`agent-guides/profiling.md`, `go.md`, `backend.md`, `change-design.md`, `writing.md`.

## Exemplars

- `backend/internal/appconfig/config.go`: `EnvironmentStaging` (line ~57), the
  `switch environment` validation (~line 408), the `mediaBaseURL` HTTPS check
  (~line 622).
- `backend/internal/globalcoordinator/config.go`: the `raw.Environment` check
  (~line 92).
- Tests: `backend/internal/appconfig/config_test.go` (the case replacing
  `"env": "dev"` with `"env": "production"`, ~line 375),
  `backend/internal/globalcoordinator/config_test.go`.

## Steps

1. Add `EnvironmentProfiling Environment = "profiling"` to `appconfig` and
   accept it in the env switch. Update the error text to
   `env must be one of ci, dev, production, profiling, staging`.
2. Leave the `mediaBaseURL` HTTPS check limited to production and staging.
3. Accept `profiling` in the coordinator config check, with the same error
   text order.
4. `git grep -n '"staging"'` in `backend/` and check no other code needs the
   new value. Do not add other branches on it.

## Tests

- `appconfig`: a config with `"env": "profiling"` and an `http://`
  `mediaBaseURL` loads; an unknown env still fails with the new message.
- `globalcoordinator`: a config with `"env": "profiling"` loads.

## Checks

`cd backend && go test ./internal/appconfig/... ./internal/globalcoordinator/...`,
`make test-go-static`, `make fmt`, `git diff --check`.

## Acceptance

- Both configs accept `profiling`; no other behavior changes.

## Carried over
