SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := dev

-include .env
export

REGISTRY  ?= ghcr.io/vetchium
TAG       ?= dev
PLATFORMS ?= linux/amd64,linux/arm64
BUILDER   := vetchium
APP_POSTGRES_PASSWORD ?= app_pgpassword
GLOBAL_APP_POSTGRES_PASSWORD ?= global_app_pgpassword
ADMIN_CREDENTIAL_KEY  ?= dev_admin_credential_key
HUB_CREDENTIAL_KEY    ?= dev_hub_credential_key
ORGS_CREDENTIAL_KEY   ?= dev_orgs_credential_key
MESH_CREDENTIAL       ?= dev_mesh_credential_at_least_32_bytes
# Shared by every tenant, unlike the per-region credential keys above: it
# derives the global identity-digest key, so every tenant must compute the
# same digest for the same address.
IDENTITY_DIGEST_KEY   ?= dev_identity_digest_key
DEV_SECRETS_DIR       := .dev-secrets
APP_PASSWORD_FILE     := $(DEV_SECRETS_DIR)/app_postgres_password
GLOBAL_APP_PASSWORD_FILE := $(DEV_SECRETS_DIR)/global_app_postgres_password
ADMIN_KEY_FILE        := $(DEV_SECRETS_DIR)/admin_credential_key
HUB_KEY_FILE          := $(DEV_SECRETS_DIR)/hub_credential_key
ORGS_KEY_FILE         := $(DEV_SECRETS_DIR)/orgs_credential_key
IDENTITY_DIGEST_KEY_FILE := $(DEV_SECRETS_DIR)/identity_digest_key
MESH_KEY_FILE         := $(DEV_SECRETS_DIR)/mesh_credential
MESH_CA_FILE          := $(DEV_SECRETS_DIR)/mesh_ca_certificate
# Go tools are pinned in tools/<name>/go.mod, one module each so no tool's
# dependency versions move another's, and `make tools` installs them here.
# `go run pkg@version` would ask the module proxy on every run, which fails
# offline even when the module is already cached.
TOOLS                  := sqlc govulncheck golangci-lint
TOOLS_BIN              := $(CURDIR)/.tools/bin
SQLC                   := $(TOOLS_BIN)/sqlc
GOVULNCHECK            := $(TOOLS_BIN)/govulncheck
GOLANGCI_LINT          := $(TOOLS_BIN)/golangci-lint
SQLFLUFF_IMAGE          := sqlfluff/sqlfluff:4.2.2@sha256:7e8f4f1bc8f70c6ab7da3094c3ca0ff0c66f3d721896d79c3731e549ea1921fb
GO_MODULES             := backend typespec
JS_WORKSPACES          := admin-ui hub-ui orgs-ui portal-ui typespec playwright \
	video-demos deploy/profiling/k6
# Each workspace formats its own tree. These JSON files are not part of any
# workspace's sources (the k6 workspace covers only its TypeScript), so
# `repository-json` is the only thing that formats and checks them.
REPOSITORY_JSON        := biome.json docker-compose.json docker-compose-ci.json \
	config deploy dev/observability
SQL_DIRS               := backend/internal/db/queries \
	backend/cmd/profiling-seed/queries db/bootstrap db/db-seed \
	db/global-migrations db/migrations
GOTESTFLAGS            ?=
COVERAGE_DIR            := $(CURDIR)/.coverage
API_COVERAGE_DIR        := $(COVERAGE_DIR)/api
OPENAPI_DOCUMENT        := $(CURDIR)/typespec/tsp-output/schema/openapi.json
# nproc covers Linux; the sysctl fallback covers macOS.
JOBS ?= $(shell nproc 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 4)
WAIT_TIMEOUT ?= 300
# The host-exposed origin of the shared Mailpit instance every tenant's mail
# sender uses in development; matches Mailpit's own port default and the
# fallback playwright/lib/hub-api.ts uses.
DEV_SEED_MAILPIT_URL ?= http://127.0.0.1:18025

# DEV_TOOLS=docker runs the development targets on a host with only Docker and
# Make: the dev-runner image of backend/Dockerfile replaces Go and OpenSSL.
# docker-dev and docker-seed set it; it carries into every sub-make.
DEV_TOOLS        ?= host
DEV_RUNNER_IMAGE := vetchium-dev-runner
# The accounts printout calls `docker compose exec` through this socket.
# Docker Desktop and rootful Linux engines serve it here.
DOCKER_SOCKET    ?= /var/run/docker.sock
ifeq ($(DEV_TOOLS),docker)
# The seed container joins the edge proxy's network, where every region API
# answers by its usual host name, and reaches Mailpit by its service name.
compose_project := $(shell docker compose -f docker-compose.json config | \
	sed -n 's/^name: //p')
DEV_SEED_MAILPIT_URL := http://mailpit:8025
dev_tools        := dev-runner
dev_secrets_deps := dev-runner
dev_secrets_sh    = docker run --rm --pull never -u "$$(id -u):$$(id -g)" \
	-v "$(CURDIR):$(CURDIR)" -w "$(CURDIR)" $(DEV_RUNNER_IMAGE) sh
dev_seed_run      = docker run --rm --pull never \
	--network $(compose_project)_portal_access \
	--network $(compose_project)_mailpit_access \
	-v "$(DOCKER_SOCKET):/var/run/docker.sock" -v "$(CURDIR):$(CURDIR):ro" \
	-w "$(CURDIR)/backend" $(DEV_RUNNER_IMAGE) env
dev_seed_cmd      = dev-seed
else
dev_tools        := sqlc
dev_secrets_deps :=
dev_secrets_sh    = sh
dev_seed_run      = cd backend && env
dev_seed_cmd      = go run ./cmd/dev-seed
endif

# `docker compose up --wait` with no service arguments waits on every service,
# and it fails outright on any service that has no health state instead of
# settling for "running". The workers are background job loops that serve no
# requests, so they carry no health check. The dev-seed one-shots exit as soon
# as they finish, and a container that exits inside the wait window fails it
# even on success; the db-seed one-shots escape this only because they run as a
# dependency of admin-api and are already gone before the wait starts. Compose
# has no per-service opt-out, so the wait set is named explicitly.
serving_services = $$(docker compose -f $(1) config --services | \
	grep -vE '^(workers|dev-seed)-')

.PHONY: check fmt tools backend dev docker-dev dev-runner dev-ai-models dev-secrets dev-seed docker-seed dev-seed-hub-profiles dev-seed-orgs dev-seed-applications dev-seed-posts dev-seed-marketplace dev-accounts sqlc sqlc-vet \
	sql-lint migration-check sql-check \
	test test-dependencies test-environment test-stack test-static-ready \
	test-go test-go-run test-go-static test-go-lint test-go-vuln \
	coverage-summary \
	admin-ui-deps admin-ui-check admin-ui-check-ready \
	hub-ui-deps hub-ui-check hub-ui-check-ready portal-dist \
	orgs-ui-deps orgs-ui-check orgs-ui-check-ready portal-ui-deps \
	portal-ui-check portal-ui-check-ready typespec-deps \
	typespec-check \
	typespec-check-ready typespec-test playwright-deps \
	playwright-check playwright-check-ready \
	playwright-test playwright-test-run api-coverage-prepare \
	api-coverage-report repository-json-fmt repository-json-check-ready \
	repository-json-check video-demos-deps video-demos-check \
	video-demos-check-ready video-demo video-demos-voice-deps \
	docker publish staging staging-clean profiling profiling-info profiling-seed \
	profiling-clean profiling-load profiling-lima profiling-lima-delete \
	profiling-k6-deps profiling-k6-check \
	profiling-k6-check-ready \
	clean docker-test test-runner

fmt:
	@find $(GO_MODULES) -type f -name '*.go' -print0 | xargs -0 gofmt -w
	@for workspace in $(JS_WORKSPACES); do \
		echo "==> format $$workspace"; \
		(cd "$$workspace" && npm run format) || exit $$?; \
	done
	$(MAKE) --no-print-directory repository-json-fmt

# Biome runs from a workspace that has it installed; the paths are repository
# relative, so they are passed through with a leading `../`.
#
# Biome's JSON formatter preserves whether an object was written expanded or on
# one line, so these targets normalize indentation, spacing, and quoting but
# cannot settle that choice. Match the surrounding file when editing by hand.
repository-json-fmt: typespec-deps
	cd typespec && npx biome check --write --config-path=../biome.json \
		$(addprefix ../,$(REPOSITORY_JSON))

repository-json-check-ready: typespec-deps
	cd typespec && npx biome check --config-path=../biome.json \
		$(addprefix ../,$(REPOSITORY_JSON))

repository-json-check: repository-json-check-ready

# Compiles every Go program under backend/cmd/ with the local Go toolchain,
# skipping the Docker image builds for a much faster compile-error feedback
# loop.
backend: sqlc
	cd backend && go build ./...

# The images generate their own sqlc output; the local copy is for editors and
# the host-side `go run` seed steps. With DEV_TOOLS=docker, the dev-runner
# image takes its place.
dev: clean
	$(MAKE) --no-print-directory $(dev_tools)
	$(MAKE) --no-print-directory dev-secrets
	docker compose -f docker-compose.json up --build -d --remove-orphans
	docker compose -f docker-compose.json up -d --wait \
		--wait-timeout $(WAIT_TIMEOUT) $(call serving_services,docker-compose.json)
	@echo
	@echo "  http://vetchium.localhost/"
	@echo "  http://orgs.vetchium.localhost/"
	@for t in sgp usa1 deu ind1; do echo "  http://admin-ui.$$t.localhost/"; done
	@echo "  Grafana: http://127.0.0.1:$${GRAFANA_PORT:-18090}/"

# `make dev` and `make dev-seed` for a host with only Docker and Make.
docker-dev:
	$(MAKE) --no-print-directory dev DEV_TOOLS=docker

docker-seed:
	$(MAKE) --no-print-directory dev-seed DEV_TOOLS=docker

# --load puts the image in the engine's image store also when the current
# Buildx builder uses the docker-container driver.
dev-runner:
	docker build --load -f backend/Dockerfile --target dev-runner \
		-t $(DEV_RUNNER_IMAGE) .

# The single entry point for developer data seeding. It brings up a fresh
# stack, then runs every seed target that must go through a portal API
# instead of a direct insert. `dev` is a real prerequisite so its stack is up
# first; the seed steps run from an explicit recipe, not more prerequisites,
# so their order does not depend on whether `-j` is in effect. Add a future
# seed target (for example, Org fixtures) as another recipe line here.
dev-seed: dev
	$(MAKE) --no-print-directory dev-seed-hub-profiles
	$(MAKE) --no-print-directory dev-seed-orgs
	$(MAKE) --no-print-directory dev-seed-applications
	$(MAKE) --no-print-directory dev-seed-posts
	$(MAKE) --no-print-directory dev-seed-marketplace
	$(MAKE) --no-print-directory dev-accounts

# Seeds Hub user profiles by driving the same signup, subscription, and
# profile-write APIs a browser would use: request signup, follow the
# verification link the shared Mailpit instance captured, complete signup,
# log in, then write every profile section the tenant's fixture file
# supplies. Fixture data, including the avatars paid-tier users reference,
# lives in dev/hub-seed-profiles/ and is meant to be hand-edited. Calls each
# tenant's API host through the edge proxy, so it does not need dev-secrets.
dev-seed-hub-profiles: $(dev_tools)
	@for t in sgp usa1 deu ind1; do \
		echo "==> hub profiles $$t"; \
		($(dev_seed_run) DEV_SEED_MODE=hub-profiles \
			DEV_SEED_HUB_ORIGIN="http://$$t.api.vetchium.localhost" \
			DEV_SEED_MAILPIT_URL="$(DEV_SEED_MAILPIT_URL)" \
			DEV_SEED_HUB_PROFILES_FILE="$(CURDIR)/dev/hub-seed-profiles/$$t.json" \
			$(dev_seed_cmd)) || exit $$?; \
	done

# Signs three hiring companies up per tenant (org1.<tenant>.test to
# org3.<tenant>.test, one per plan, superadmin admin@ each domain) through the
# Org signup API, completing signup from the private link Mailpit captured.
# Development tenants trust `.test` domains, so no TXT record is published.
dev-seed-orgs: $(dev_tools)
	@for t in sgp usa1 deu ind1; do \
		echo "==> orgs $$t"; \
		($(dev_seed_run) DEV_SEED_MODE=orgs DEV_SEED_TENANT=$$t \
			DEV_SEED_ORGS_ORIGIN="http://$$t.api.vetchium.localhost" \
			DEV_SEED_MAILPIT_URL="$(DEV_SEED_MAILPIT_URL)" \
			$(dev_seed_cmd)) || exit $$?; \
	done

# Gives each seeded Org pipeline templates and applications in every state the
# portal APIs can reach, from the Hub users of its region and the next one. It
# needs dev-seed-hub-profiles and dev-seed-orgs to have run on the same stack.
dev-seed-applications: $(dev_tools)
	@for t in sgp usa1 deu ind1; do \
		echo "==> applications $$t"; \
		($(dev_seed_run) DEV_SEED_MODE=applications DEV_SEED_TENANT=$$t \
			DEV_SEED_ORGS_ORIGIN="http://$$t.api.vetchium.localhost" \
			DEV_SEED_HUB_ORIGINS="sgp=http://sgp.api.vetchium.localhost,usa1=http://usa1.api.vetchium.localhost,deu=http://deu.api.vetchium.localhost,ind1=http://ind1.api.vetchium.localhost" \
			DEV_SEED_HUB_PROFILES_DIR="$(CURDIR)/dev/hub-seed-profiles" \
			$(dev_seed_cmd)) || exit $$?; \
	done

# Gives each tenant's Hub users timeline posts, threads across two regions,
# quotes of a post and of a published Opening, follows, one block, and one
# mute. It needs dev-seed-hub-profiles and dev-seed-orgs.
dev-seed-posts: $(dev_tools)
	@for t in sgp usa1 deu ind1; do \
		echo "==> posts $$t"; \
		($(dev_seed_run) DEV_SEED_MODE=posts DEV_SEED_TENANT=$$t \
			DEV_SEED_HUB_ORIGINS="sgp=http://sgp.api.vetchium.localhost,usa1=http://usa1.api.vetchium.localhost,deu=http://deu.api.vetchium.localhost,ind1=http://ind1.api.vetchium.localhost" \
			DEV_SEED_HUB_PROFILES_DIR="$(CURDIR)/dev/hub-seed-profiles" \
			$(dev_seed_cmd)) || exit $$?; \
	done

# Seeds each tenant's agencies (age1, age2) and service providers (itv1, asm1,
# bgv1) with Listings, clients across regions, Job owners, routed work, and
# agency Contacts with notes and conversations. It needs dev-seed-hub-profiles,
# dev-seed-orgs, and dev-seed-applications.
dev-seed-marketplace: $(dev_tools)
	@for t in sgp usa1 deu ind1; do \
		echo "==> marketplace $$t"; \
		($(dev_seed_run) DEV_SEED_MODE=marketplace DEV_SEED_TENANT=$$t \
			DEV_SEED_ORGS_ORIGIN="http://$$t.api.vetchium.localhost" \
			DEV_SEED_ORGS_ORIGINS="sgp=http://sgp.api.vetchium.localhost,usa1=http://usa1.api.vetchium.localhost,deu=http://deu.api.vetchium.localhost,ind1=http://ind1.api.vetchium.localhost" \
			DEV_SEED_HUB_ORIGINS="sgp=http://sgp.api.vetchium.localhost,usa1=http://usa1.api.vetchium.localhost,deu=http://deu.api.vetchium.localhost,ind1=http://ind1.api.vetchium.localhost" \
			DEV_SEED_MAILPIT_URL="$(DEV_SEED_MAILPIT_URL)" \
			DEV_SEED_HUB_PROFILES_DIR="$(CURDIR)/dev/hub-seed-profiles" \
			$(dev_seed_cmd)) || exit $$?; \
	done

# Prints every account of the development stack, read back from each tenant
# database, with the portal links to sign in with.
dev-accounts: $(dev_tools)
	@$(dev_seed_run) DEV_SEED_MODE=accounts \
		DEV_SEED_COMPOSE_FILE="$(CURDIR)/docker-compose.json" \
		$(dev_seed_cmd)

# The development models Docker Model Runner serves through ai-dev; keep them
# equal to the hostModel values in config/*.json.
# Ministral's default context (about 240k tokens) needs more GPU memory than a
# laptop has; a draft needs about 10k.
dev-ai-models:
	docker model pull ai/qwen3:1.7b
	docker model pull ai/ministral3:3B-Q4_K_M
	docker model configure --context-size 16384 ai/qwen3:1.7b
	docker model configure --context-size 16384 ai/ministral3:3B-Q4_K_M

# Compose bind-mounts each secret file with its host mode and owner, and the
# backend services run as distroless nonroot, so the files are world-readable
# inside the 0700 directory. No service mounts mesh_ca_key. Docker Desktop
# ignores host modes, so only a native Linux engine shows a missed file.
dev-secrets: $(dev_secrets_deps)
	@install -d -m 700 "$(DEV_SECRETS_DIR)"
	@$(dev_secrets_sh) ./dev/generate-mesh-pki.sh "$(DEV_SECRETS_DIR)" sgp usa1 deu ind1
	@$(dev_secrets_sh) ./dev/generate-seaweed-s3-secrets.sh "$(DEV_SECRETS_DIR)" sgp usa1 deu ind1
	@if [ -f "$(GLOBAL_APP_PASSWORD_FILE)" ]; then \
		current=$$(cat "$(GLOBAL_APP_PASSWORD_FILE)"); \
		test "$$current" = "$$GLOBAL_APP_POSTGRES_PASSWORD" || \
			{ echo "GLOBAL_APP_POSTGRES_PASSWORD differs from the initialized development secret; run make clean before changing it"; exit 1; }; \
	else \
		umask 077; printf '%s' "$$GLOBAL_APP_POSTGRES_PASSWORD" > "$(GLOBAL_APP_PASSWORD_FILE)"; \
	fi
	@if [ -f "$(APP_PASSWORD_FILE)" ]; then \
		current=$$(cat "$(APP_PASSWORD_FILE)"); \
		test "$$current" = "$$APP_POSTGRES_PASSWORD" || \
			{ echo "APP_POSTGRES_PASSWORD differs from the initialized development secret; run make clean before changing it"; exit 1; }; \
	else \
		umask 077; printf '%s' "$$APP_POSTGRES_PASSWORD" > "$(APP_PASSWORD_FILE)"; \
	fi
	@if [ -f "$(ADMIN_KEY_FILE)" ]; then \
		current=$$(cat "$(ADMIN_KEY_FILE)"); \
		test "$$current" = "$$ADMIN_CREDENTIAL_KEY" || \
			{ echo "ADMIN_CREDENTIAL_KEY differs from the initialized development secret; run make clean before changing it"; exit 1; }; \
	else \
		umask 077; printf '%s' "$$ADMIN_CREDENTIAL_KEY" > "$(ADMIN_KEY_FILE)"; \
	fi
	@if [ -f "$(HUB_KEY_FILE)" ]; then \
		current=$$(cat "$(HUB_KEY_FILE)"); \
		test "$$current" = "$$HUB_CREDENTIAL_KEY" || \
			{ echo "HUB_CREDENTIAL_KEY differs from the initialized development secret; run make clean before changing it"; exit 1; }; \
	else \
		umask 077; printf '%s' "$$HUB_CREDENTIAL_KEY" > "$(HUB_KEY_FILE)"; \
	fi
	@if [ -f "$(ORGS_KEY_FILE)" ]; then \
		current=$$(cat "$(ORGS_KEY_FILE)"); \
		test "$$current" = "$$ORGS_CREDENTIAL_KEY" || \
			{ echo "ORGS_CREDENTIAL_KEY differs from the initialized development secret; run make clean before changing it"; exit 1; }; \
	else \
		umask 077; printf '%s' "$$ORGS_CREDENTIAL_KEY" > "$(ORGS_KEY_FILE)"; \
	fi
	@if [ -f "$(MESH_KEY_FILE)" ]; then \
		current=$$(cat "$(MESH_KEY_FILE)"); \
		test "$$current" = "$$MESH_CREDENTIAL" || \
			{ echo "MESH_CREDENTIAL differs from the initialized development secret; run make clean before changing it"; exit 1; }; \
	else \
		umask 077; printf '%s' "$$MESH_CREDENTIAL" > "$(MESH_KEY_FILE)"; \
	fi
	@if [ -f "$(IDENTITY_DIGEST_KEY_FILE)" ]; then \
		current=$$(cat "$(IDENTITY_DIGEST_KEY_FILE)"); \
		test "$$current" = "$$IDENTITY_DIGEST_KEY" || \
			{ echo "IDENTITY_DIGEST_KEY differs from the initialized development secret; run make clean before changing it"; exit 1; }; \
	else \
		umask 077; printf '%s' "$$IDENTITY_DIGEST_KEY" > "$(IDENTITY_DIGEST_KEY_FILE)"; \
	fi
	@find "$(DEV_SECRETS_DIR)" -type f ! -name mesh_ca_key -exec chmod 644 {} +

# The tool modules are deliberately outside go.work: joining the workspace
# would let their dependencies raise the versions backend builds with.
tools:
	@for t in $(TOOLS); do \
		(cd "tools/$$t" && GOWORK=off GOBIN="$(TOOLS_BIN)" go install tool) || \
			exit $$?; \
	done

# Generated code is never committed. Regenerating into empty directories keeps
# output whose query source was deleted from surviving.
sqlc: tools
	rm -rf backend/internal/db/sqlc backend/internal/globaldb/sqlc \
		backend/cmd/profiling-seed/internal/tenantdb \
		backend/cmd/profiling-seed/internal/globaldb
	cd backend && $(SQLC) generate
	cd backend && $(SQLC) generate -f sqlc-global.yaml

sqlc-vet: tools
	cd backend && $(SQLC) vet
	cd backend && $(SQLC) vet -f sqlc-global.yaml

# sqlc owns PostgreSQL syntax validation. SQLFluff does not understand every
# PostgreSQL and sqlc construct used here, so it supplies complementary
# structural checks for ambiguous wildcards and unused CTEs.
sql-lint:
	docker run --rm -v "$(CURDIR):/workspace:ro" -w /workspace \
		$(SQLFLUFF_IMAGE) lint --dialect postgres --ignore parsing \
		--rules AM04,ST03 $(SQL_DIRS)

# Every database uses the one PostgreSQL image the CI stack pins. This recipe
# fragment sets the shell variable image to it.
ci_postgres_image = image=$$(docker compose -f docker-compose-ci.json \
		config --images | grep '^postgres:' | sort -u); \
	test "$$(printf '%s\n' "$$image" | wc -l)" -eq 1 || { \
		echo "docker-compose-ci.json must pin exactly one postgres image"; \
		exit 1; \
	}

migration-check:
	@$(ci_postgres_image); ./db/check-migrations.sh "$$image"

sql-check: sqlc-vet sqlc sql-lint migration-check

test: clean
	$(MAKE) --no-print-directory sql-check
	$(MAKE) --no-print-directory -j$(JOBS) test-static-ready
	$(MAKE) --no-print-directory test-stack
	$(MAKE) --no-print-directory playwright-test-run
	$(MAKE) --no-print-directory coverage-summary
	$(MAKE) --no-print-directory api-coverage-report

TEST_RUNNER_IMAGE := vetchium-test-runner
# Every host name a Traefik router matches. macOS resolves any *.localhost
# name to loopback; the runner's glibc resolves only what /etc/hosts lists.
test_runner_hosts = $(shell sed -n 's/.*Host(`\([^`]*\)`).*/\1/p' \
	traefik/*.json | sort -u)
# The test settings README.md documents, when set on the command line or in
# the environment; .env reaches the runner through the mounted repository.
docker_test_env = $(foreach v,JOBS GOTESTFLAGS WAIT_TIMEOUT PLAYWRIGHT_WORKERS,\
	$(if $(filter command environment,$(firstword $(origin $(v)))),\
	-e $(v)='$($(v))'))

# `make test` for a host with only Docker and Make, run in the test-runner
# image. The host network puts the CI stack's ports on the runner's loopback,
# where the tests expect them. The repository keeps its own path because the
# engine resolves Compose bind mounts on the host. Volumes keep the runner's
# Linux node_modules and Go tools apart from the host's, and keep its Go and
# npm caches between runs. Files the root runner created go back to the host
# user at the end.
docker-test: test-runner
	docker run --rm --init --network host \
		$(foreach h,$(test_runner_hosts),--add-host=$(h):127.0.0.1) \
		-v "$(DOCKER_SOCKET):/var/run/docker.sock" \
		-v "$(CURDIR):$(CURDIR)" -w "$(CURDIR)" \
		$(foreach w,$(JS_WORKSPACES),-v vetchium-test-$(subst /,-,$(w))-node-modules:$(CURDIR)/$(w)/node_modules) \
		-v vetchium-test-tools:$(CURDIR)/.tools \
		-v vetchium-test-go:/go -v vetchium-test-cache:/root/.cache \
		-v vetchium-test-npm:/root/.npm \
		-e HOST_OWNER="$$(id -u):$$(id -g)" -e SCRATCH_DATABASE_ADDRESS=container \
		$(docker_test_env) \
		$(TEST_RUNNER_IMAGE) sh -c 'make test; status=$$?; \
			find . -xdev -uid 0 -exec chown "$$HOST_OWNER" {} +; \
			exit $$status'

test-runner:
	docker build --load -t $(TEST_RUNNER_IMAGE) dev/test-runner

test-dependencies: admin-ui-deps hub-ui-deps orgs-ui-deps portal-ui-deps \
	typespec-deps playwright-deps video-demos-deps profiling-k6-deps

test-static-ready: test-go test-go-static test-go-lint test-go-vuln \
	admin-ui-check-ready hub-ui-check-ready orgs-ui-check-ready \
	typespec-check-ready portal-ui-check-ready playwright-check-ready \
	video-demos-check-ready profiling-k6-check-ready repository-json-check-ready

test-environment:
	$(MAKE) --no-print-directory playwright-deps
	$(MAKE) --no-print-directory test-stack

test-stack: dev-secrets
	@attempt=1; \
	until docker compose -f docker-compose-ci.json up --build --force-recreate --remove-orphans -d && \
		docker compose -f docker-compose-ci.json up -d --wait \
		--wait-timeout $(WAIT_TIMEOUT) $(call serving_services,docker-compose-ci.json); do \
		if [ "$$attempt" -ge 3 ]; then \
			echo "CI stack failed after $$attempt attempts"; \
			exit 1; \
		fi; \
		attempt=$$((attempt + 1)); \
		echo "CI stack setup failed; retrying (attempt $$attempt of 3)"; \
		sleep 5; \
	done
	@echo "Grafana: http://127.0.0.1:$${GRAFANA_PORT:-18090}/"

# Tests for every Go module against migrated scratch tenant and global
# databases; without TENANT_DATABASE_URL and GLOBAL_DATABASE_URL the database
# integration tests skip. No running stack needed. Race detection is always
# enabled. Pass extra flags with, for example,
# make test-go GOTESTFLAGS='-count=1'.
test-go: typespec-deps sqlc
	@$(ci_postgres_image); ./db/with-scratch-databases.sh "$$image" \
		$(MAKE) --no-print-directory test-go-run

# Packages whose tests read either database URL share the databases, so they
# run one at a time: a test that claims every due row, like the outbox
# deliverer's, must not see another package's rows. The rest run in parallel;
# the two profiles merge into one per module.
test-go-run:
	@mkdir -p "$(COVERAGE_DIR)"
	@for m in $(GO_MODULES); do \
		echo "==> $$m"; \
		profile="$(COVERAGE_DIR)/$$m.out"; \
		(cd "$$m" && \
		dirs=$$(grep -rl --include='*_test.go' -e TENANT_DATABASE_URL \
			-e GLOBAL_DATABASE_URL . | sed 's|/[^/]*$$||' | sort -u); \
		shared=$$(test -z "$$dirs" || go list $$dirs) && \
		rest=$$(go list ./... | grep -vxF "$${shared:-.}") && \
		go test -race $(GOTESTFLAGS) -covermode=atomic \
			-coverprofile="$$profile" $$rest && \
		if [ -n "$$shared" ]; then \
			go test -race -p 1 $(GOTESTFLAGS) -covermode=atomic \
				-coverprofile="$$profile.shared" $$shared && \
			tail -n +2 "$$profile.shared" >> "$$profile" && \
			rm -f "$$profile.shared"; \
		fi) || exit $$?; \
	done

test-go-static: typespec-deps sqlc
	@unformatted=$$(find $(GO_MODULES) -type f -name '*.go' -print0 | \
		xargs -0 gofmt -l); \
	test -z "$$unformatted" || { \
		echo "Go files require gofmt:"; \
		echo "$$unformatted"; \
		exit 1; \
	}
	@for m in $(GO_MODULES); do \
		echo "==> go vet $$m"; \
		(cd "$$m" && go vet ./...) || exit $$?; \
	done
	@echo "==> singlecommit backend"
	@cd backend && go tool singlecommit ./...

test-go-lint: typespec-deps sqlc tools
	@for m in $(GO_MODULES); do \
		echo "==> golangci-lint $$m"; \
		(cd "$$m" && $(GOLANGCI_LINT) run) || exit $$?; \
	done

test-go-vuln: typespec-deps sqlc tools
	@for m in $(GO_MODULES); do \
		echo "==> govulncheck $$m"; \
		(cd "$$m" && $(GOVULNCHECK) -test ./...) || exit $$?; \
	done

coverage-summary:
	@for m in $(GO_MODULES); do \
		test -f "$(COVERAGE_DIR)/$$m.out" || { \
			echo "missing coverage profile for $$m"; \
			exit 1; \
		}; \
	done
	@echo
	@for m in $(GO_MODULES); do \
		awk -v module="$$m" 'FNR > 1 { \
			total += $$(NF - 1); \
			if ($$NF > 0) covered += $$(NF - 1); \
		} END { \
			printf "  %-12s %5.1f%% (%d/%d statements)\n", \
				module, 100 * covered / total, covered, total; \
		}' "$(COVERAGE_DIR)/$$m.out"; \
	done
	@awk 'FNR > 1 { \
		total += $$(NF - 1); \
		if ($$NF > 0) covered += $$(NF - 1); \
	} END { \
		printf "  %-12s %5.1f%% (%d/%d statements)\n", "all Go", \
			100 * covered / total, covered, total; \
	}' $(foreach m,$(GO_MODULES),"$(COVERAGE_DIR)/$(m).out")

# `check` remains an alias for the complete repository test suite.
check: test

admin-ui-deps:
	cd admin-ui && npm ci

admin-ui-check-ready: admin-ui-deps typespec-deps
	cd admin-ui && npm run format:check
	cd admin-ui && npm run typecheck
	cd admin-ui && npm audit --audit-level=high
	cd admin-ui && npm run build

admin-ui-check: admin-ui-check-ready

# Production Hub and Orgs bundles for the static host, one directory per
# site, each with its generated _headers and _redirects. Upload these; the
# portals are not deployed with the regional stacks.
PORTAL_DIST_DIR := $(CURDIR)/portal-dist

portal-dist: hub-ui-deps orgs-ui-deps
	rm -rf "$(PORTAL_DIST_DIR)"
	cd hub-ui && VITE_VETCHIUM_ENVIRONMENT=production npm run build -- \
		--outDir "$(PORTAL_DIST_DIR)/hub" --emptyOutDir
	cd orgs-ui && VITE_VETCHIUM_ENVIRONMENT=production npm run build -- \
		--outDir "$(PORTAL_DIST_DIR)/orgs" --emptyOutDir
	@! grep -rlE 'vetchium\.localhost|[a-z]+-ui\.[a-z0-9]+\.localhost' \
		"$(PORTAL_DIST_DIR)" || { \
		echo "a production portal bundle names a development host"; exit 1; }

hub-ui-deps:
	cd hub-ui && npm ci

hub-ui-check-ready: hub-ui-deps typespec-deps
	cd hub-ui && npm run format:check
	cd hub-ui && npm run typecheck
	cd hub-ui && npm test
	cd hub-ui && npm audit --audit-level=high
	cd hub-ui && VITE_VETCHIUM_ENVIRONMENT=production npm run build

hub-ui-check: hub-ui-check-ready

orgs-ui-deps:
	cd orgs-ui && npm ci

orgs-ui-check-ready: orgs-ui-deps typespec-deps
	cd orgs-ui && npm run format:check
	cd orgs-ui && npm run typecheck
	cd orgs-ui && npm test
	cd orgs-ui && npm audit --audit-level=high
	cd orgs-ui && VITE_VETCHIUM_ENVIRONMENT=production npm run build

orgs-ui-check: orgs-ui-check-ready

portal-ui-deps:
	cd portal-ui && npm ci

portal-ui-check-ready: portal-ui-deps typespec-deps
	cd portal-ui && npm run format:check
	cd portal-ui && npm run typecheck
	cd portal-ui && npm test
	cd portal-ui && npm audit --audit-level=high

portal-ui-check: portal-ui-check-ready

typespec-deps:
	cd typespec && npm ci

typespec-check-ready: typespec-deps
	cd typespec && npm run check:language-catalog
	cd typespec && npm run check:currency-catalog
	cd typespec && npm run check:contract-files
	cd typespec && npm run test:contract-files
	cd typespec && npm run format:check
	cd typespec && npm run typecheck
	cd typespec && npm run test:ts
	# Failure ignored until TypeSpec ships tar 8: docs/todo.md.
	-cd typespec && npm audit --audit-level=high
	cd typespec && npm run compile
	cd typespec && npm run test:openapi

typespec-check: typespec-check-ready

typespec-test: typespec-check

playwright-deps:
	cd playwright && npm ci

playwright-check-ready: playwright-deps typespec-deps
	cd playwright && npm run format:check
	cd playwright && npm run typecheck
	cd playwright && npm run test:coverage-api
	cd playwright && npm audit --audit-level=high

playwright-check: playwright-check-ready

profiling-k6-deps:
	cd deploy/profiling/k6 && npm ci

profiling-k6-check-ready: profiling-k6-deps typespec-deps
	cd deploy/profiling/k6 && npm run format:check
	cd deploy/profiling/k6 && npm run typecheck
	cd deploy/profiling/k6 && npm audit --audit-level=high

profiling-k6-check: profiling-k6-check-ready

api-coverage-prepare:
	rm -rf "$(API_COVERAGE_DIR)"
	mkdir -p "$(API_COVERAGE_DIR)"

playwright-test-run:
	$(MAKE) --no-print-directory api-coverage-prepare
	cd playwright && API_COVERAGE_DIR="$(API_COVERAGE_DIR)" npm test

api-coverage-report:
	@test -f "$(OPENAPI_DOCUMENT)" || { \
		echo "missing OpenAPI document: $(OPENAPI_DOCUMENT)"; \
		exit 1; \
	}
	cd playwright && npm run coverage:api -- \
		"$(OPENAPI_DOCUMENT)" "$(API_COVERAGE_DIR)"

playwright-test:
	$(MAKE) --no-print-directory -j$(JOBS) playwright-check-ready \
		typespec-check-ready
	$(MAKE) --no-print-directory test-stack
	$(MAKE) --no-print-directory playwright-test-run
	$(MAKE) --no-print-directory api-coverage-report

video-demos-deps:
	cd video-demos && npm ci

video-demos-check-ready: video-demos-deps typespec-deps
	cd video-demos && npm run format:check
	cd video-demos && npm run typecheck
	cd video-demos && npm audit --audit-level=high

video-demos-check: video-demos-check-ready

# Records the product demo video on a fresh `make dev` stack and voices it;
# the result lands in video-demos/out/final/. See video-demos/README.md.
video-demo: dev video-demos-deps video-demos-voice-deps
	cd video-demos && npx playwright install chromium
	cd video-demos && npm run setup
	cd video-demos && npm run record
	cd video-demos && npm run compose
	cd video-demos && npm run voiceover

# Kokoro supports Python 3.10 to 3.12; its model downloads on first use.
video-demos-voice-deps:
	cd video-demos && (test -x .venv/bin/python || python3.12 -m venv .venv)
	cd video-demos && .venv/bin/pip install -q -r voice-requirements.txt

# Build validation; keep results only in BuildKit's cache.
docker:
	@docker buildx inspect $(BUILDER) >/dev/null 2>&1 || \
		docker buildx create --name $(BUILDER) --driver docker-container --bootstrap >/dev/null
	REGISTRY=$(REGISTRY) TAG=$(TAG) docker buildx bake --builder $(BUILDER) -f docker-bake.hcl \
		--set '*.output=type=cacheonly'

# Without TAG, the tag is the checked-out commit, so the tree must match it.
# Every publish also moves `latest`, which `make staging` deploys.
publish:
	@set -e; tag="$(TAG)"; \
	if [ "$$tag" = dev ]; then \
		test -z "$$(git status --porcelain)" || \
			{ echo "commit or stash your changes first, or set TAG"; exit 1; }; \
		tag=git-$$(git rev-parse --short=12 HEAD); \
	fi; \
	case "$$tag" in latest) echo "latest moves with every publish; set another TAG"; exit 1;; esac; \
	docker buildx inspect $(BUILDER) >/dev/null 2>&1 || \
		docker buildx create --name $(BUILDER) --driver docker-container --bootstrap >/dev/null; \
	REGISTRY=$(REGISTRY) TAG=$$tag PLATFORMS=$(PLATFORMS) \
		docker buildx bake --builder $(BUILDER) -f docker-bake.hcl --push; \
	echo "published $$tag and latest to $(REGISTRY)"

# Deploys the images `latest` names to this machine as staging
# (deploy/staging); TAG=<tag> deploys an earlier publish instead. It first
# creates missing secrets, readies the Cloudflare Tunnel and its DNS records
# (signing in to cloudflared when needed), and pulls the AI models. See
# deploy/staging/README.md.
staging:
	$(MAKE) -C deploy/staging up TAG=$(if $(filter dev,$(TAG)),latest,$(TAG))

# Stops staging and deletes its data. Secrets and the tunnel stay, so the next
# `make staging` starts empty; meanwhile Cloudflare answers with its
# tunnel-unreachable error page.
staging-clean:
	$(MAKE) -C deploy/staging clean

# Deploys the images `latest` names, or TAG=<tag>, to three hosts that already
# run Docker, from scratch: GLOBAL_IP runs the global coordinator, SGP_IP and
# DEU_IP run the `sgp` and `deu` tenants. The hosts can be remote; set
# PROFILING_SSH_USER and PROFILING_SSH_OPTS for them. It then starts
# VictoriaMetrics and Grafana on this machine, keeping earlier runs' metrics.
# See agent-guides/profiling.md.
profiling:
	@test -n "$(GLOBAL_IP)" && test -n "$(SGP_IP)" && test -n "$(DEU_IP)" || \
		{ echo "usage: make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>"; exit 1; }
	$(MAKE) -C deploy/profiling check-hosts secrets render deploy monitoring info \
		TAG=$(if $(filter dev,$(TAG)),latest,$(TAG))

# Prints where the last `make profiling` run answers and where its credentials
# are.
profiling-info:
	$(MAKE) -C deploy/profiling info

# Writes the Hub users and Orgs of the profiling environment into the three
# databases through SSH forwards, once for each `make profiling` deploy. Needs
# Go on this machine. HUB_USERS, ORGS, and ORG_USERS set the size of each
# region; the sessions land in deploy/profiling/.state/accounts.json. The
# addresses and SSH settings default to the last deploy's.
profiling-seed:
	$(MAKE) --no-print-directory sqlc
	$(MAKE) -C deploy/profiling seed

# Runs one k6 scenario against the seeded hosts and writes its web dashboard
# report to deploy/profiling/reports/<run>/. SCENARIO is seed-content,
# timeline, openings, pipeline, or mixed; RATE (iterations per second) and
# DURATION override the scenario's defaults. LOAD_HOSTS='<host> …' splits the
# run across those machines instead of running k6 here.
profiling-load:
	$(MAKE) -C deploy/profiling load

# Deletes the profiling data, containers, and files on the three hosts and the
# monitoring project and its metrics on this machine. The reports stay. The
# addresses and SSH settings default to the last deploy's.
profiling-clean:
	$(MAKE) -C deploy/profiling clean

# macOS with Lima only: starts the three profiling hosts as Lima VMs and prints
# the `make profiling` command for their addresses. PROFILING_VM_CPUS (4),
# PROFILING_VM_MEMORY_GIB (8), and PROFILING_VM_DISK_GIB (50) size a new VM.
# `make profiling` never depends on it, so other control hosts need no Lima.
profiling-lima:
	$(MAKE) -C deploy/profiling lima

# Deletes the three Lima VMs with everything on them.
profiling-lima-delete:
	$(MAKE) -C deploy/profiling lima-delete

clean:
	docker compose -f docker-compose-ci.json down --remove-orphans --volumes
	docker compose -f docker-compose.json down --remove-orphans --volumes
	rm -rf "$(DEV_SECRETS_DIR)"
	rm -rf "$(COVERAGE_DIR)"
