# T02 Backend: Add the profiling SMTP sink

## Requirements

PRF-ENV-010, PRF-ENV-008 (`smtp-sink` metrics port), PRF-ENV-005

## Guides

`agent-guides/profiling.md`, `go.md`, `backend.md`, `builds.md`, `writing.md`.

## Exemplars

- `backend/cmd/doh-dev/` and `backend/cmd/ai-dev/`: small single-purpose
  commands. Read how their `main.go` handles flags, environment, and
  shutdown.
- `backend/internal/metrics/` and `backend/internal/apiserver/listen.go`: how
  services serve `/metrics` on `METRICS_LISTEN_ADDRESS`.
- `backend/Dockerfile` and `docker-bake.hcl` targets `workers` and
  `global-migrate`: how one command becomes one image target.

## Steps

1. Add `backend/cmd/smtp-sink/main.go`. It listens on `SMTP_SINK_LISTEN_ADDRESS`
   (default `:2525`) and speaks enough SMTP for the workers' sender
   (`backend/internal/email`, read it): greeting `220`, `EHLO`/`HELO`,
   `MAIL FROM`, `RCPT TO`, `DATA` (read until `\r\n.\r\n` and discard), `RSET`,
   `NOOP`, `QUIT`. Answer unknown commands with `502`. No `STARTTLS`, no
   `AUTH` unless the sender always sends `AUTH`: if `smtp.usernameFile` is
   required by `appconfig`, accept `AUTH PLAIN` and `AUTH LOGIN` with any
   credentials. Bound each line to 4096 bytes and each message to 50 MiB,
   then close the connection.
2. Count accepted messages in the Prometheus counter `smtp_sink_messages_total`
   and serve `/metrics` on `METRICS_LISTEN_ADDRESS` with the same helper the
   services use. Exit cleanly on SIGTERM.
3. Add an `smtp-sink` stage to `backend/Dockerfile` that copies the binary like
   the other commands, and an `smtp-sink` target in `docker-bake.hcl` so
   `make publish` pushes `ghcr.io/vetchium/smtp-sink`.
4. Check whether `appconfig` requires `smtp.usernameFile` and
   `smtp.passwordFile`. Record the answer under `## Carried over` of T03 so it
   knows whether to mount dummy credential files.

## Tests

- `backend/cmd/smtp-sink/main_test.go`: start the server on `127.0.0.1:0`,
  send two messages with `net/smtp`, assert the counter is 2; an over-long
  line closes the connection.

## Checks

`cd backend && go test ./cmd/smtp-sink/...`, `make test-go-static`,
`make test-go-lint`, `docker buildx bake -f docker-bake.hcl smtp-sink`
(load only, no push), `make fmt`, `git diff --check`.

## Acceptance

- The workers' real SMTP client delivers to the sink without errors.
- `make publish` includes `smtp-sink`.

## Carried over
