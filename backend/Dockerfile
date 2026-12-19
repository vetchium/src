FROM golang:1.27.5-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS go

# Downloaded modules stay in image layers, never in a /go/pkg/mod cache mount:
# BuildKit garbage-collects cache mounts while the layer that filled one stays
# cached, so a later step would find the modules gone and need the network.
FROM go AS sqlc
COPY tools/sqlc/ /src/tools/sqlc/
WORKDIR /src/tools/sqlc
RUN --mount=type=cache,target=/root/.cache/go-build \
    GOBIN=/usr/local/bin go install tool

# sqlc reads only its configuration, the queries, and the migrations, so a Go
# edit reuses the generated code.
WORKDIR /src/backend
COPY backend/sqlc.yaml backend/sqlc-global.yaml ./
COPY backend/internal/db/queries/ internal/db/queries/
COPY backend/internal/globaldb/queries/ internal/globaldb/queries/
COPY backend/cmd/profiling-seed/queries/ cmd/profiling-seed/queries/
COPY db/migrations/ /src/db/migrations/
COPY db/global-migrations/ /src/db/global-migrations/
RUN sqlc generate && \
    sqlc generate -f sqlc-global.yaml

FROM go AS build
COPY typespec/go.mod /src/typespec/
COPY backend/go.mod backend/go.sum /src/backend/
WORKDIR /src/backend
RUN go mod download

# The Go build reads only the contracts' Go companions and their embedded JSON.
COPY --exclude=**/*.ts --exclude=**/*.tsp --exclude=scripts \
    --exclude=package.json --exclude=package-lock.json \
    --exclude=tsconfig.json --exclude=tspconfig.yaml \
    typespec/ /src/typespec/
# Generated database access always comes from the sqlc stage. A developer's
# local output is excluded by .dockerignore and again here, in case the build
# context changes later.
COPY --exclude=internal/db/sqlc --exclude=internal/globaldb/sqlc \
    --exclude=cmd/profiling-seed/internal backend/ .
COPY --from=sqlc /src/backend/internal/db/sqlc/ internal/db/sqlc/
COPY --from=sqlc /src/backend/internal/globaldb/sqlc/ internal/globaldb/sqlc/
COPY --from=sqlc /src/backend/cmd/profiling-seed/internal/ cmd/profiling-seed/internal/

# VERSION changes with every published tag. Declared here, it invalidates only
# the compile and link step, not the module download above.
ARG VERSION=dev
# One `go build` compiles each shared package once and links the binaries in
# parallel.
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath \
    -ldflags="-s -w -X backend/internal/version.Value=${VERSION}" \
    -o /out/ ./cmd/...

FROM gcr.io/distroless/static-debian12:nonroot@sha256:f5b485ea962d9bd1186b2f6b3a061191539b905b82ec395de78cbfae51f20e35 AS runtime

USER nonroot:nonroot
EXPOSE 8080

HEALTHCHECK --interval=5s --timeout=2s --start-period=5s --retries=5 \
    CMD ["/service", "healthcheck"]

ENTRYPOINT ["/service"]

FROM runtime AS admin-api
COPY --from=build /out/admin-api /service

FROM runtime AS hub-api
COPY --from=build /out/hub-api /service

FROM runtime AS orgs-api
COPY --from=build /out/orgs-api /service

FROM runtime AS mesh-api
COPY --from=build /out/mesh-api /service

FROM runtime AS mcp-server
COPY --from=build /out/mcp-server /service

FROM runtime AS workers
COPY --from=build /out/workers /service
HEALTHCHECK NONE

FROM runtime AS global-coordinator
COPY --from=build /out/global-coordinator /service

# Profiling mail sink: no HTTP API, so no healthcheck.
FROM runtime AS smtp-sink
COPY --from=build /out/smtp-sink /service
HEALTHCHECK NONE

# Development fixtures only. This stage is absent from docker-bake.hcl, so it
# is never published and never deployed.
FROM runtime AS dev-seed
COPY --from=build /out/dev-seed /service
HEALTHCHECK NONE

# The tools `make docker-dev` and `make docker-seed` need on a host that has
# only Docker: OpenSSL for the development secrets, and dev-seed with the
# Docker CLI its accounts mode calls. Absent from docker-bake.hcl.
FROM docker:29.10.1-cli@sha256:960ff7847fdf81be967b26b92fb38d89a2c887452d9c4e235e82b39737183967 AS dev-runner
RUN apk add --no-cache openssl
COPY --from=build /out/dev-seed /usr/local/bin/dev-seed
ENTRYPOINT []

# Development and CI model server stand-in only; never published or deployed.
FROM runtime AS ai-dev
COPY --from=build /out/ai-dev /service

# Development and CI DNS-over-HTTPS front for dns-dev only; never published or
# deployed.
FROM runtime AS doh-dev
COPY --from=build /out/doh-dev /service
