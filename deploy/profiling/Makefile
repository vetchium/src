SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := info
# The goals of one `make profiling` run in order; a parallel run would not.
.NOTPARALLEL:

# Runs on the control host: any Linux or macOS machine with Docker, ssh, tar,
# and openssl. The hosts can be anywhere the control host reaches over SSH;
# they need only Docker Engine and Compose v2.

SECRETS := .secrets
STATE := .state
# Outside $(STATE), so a later deploy keeps the results of earlier runs.
REPORTS := reports
WAIT_TIMEOUT := 300
# Seconds a host's clock may differ from the control host's. The certificates
# of a run are not valid on a host whose clock is behind their start.
MAX_CLOCK_SKEW := 30
TENANTS := sgp deu
HOSTS := global sgp deu
PROJECT := vetchium-profiling
MONITORING_PROJECT := vetchium-profiling-monitoring
MONITORING_NETWORK := vetchium-profiling-monitoring

# `render` records the addresses, the SSH settings, and the run name of the
# last deploy here as `?=` defaults, so later targets need none of them. The
# command line and the environment still override each one. A deploy reads
# none of them, so a deploy to other hosts never reuses the previous hosts'
# SSH user, options, or directory.
ifeq ($(filter render,$(MAKECMDGOALS)),)
-include $(STATE)/hosts.env
endif

REGISTRY ?= ghcr.io/vetchium
TAG ?= latest
PROFILING_SSH_USER ?= $(USER)
# Extra ssh options for every host, such as '-i ~/.ssh/cloud -p 2222'. Put
# per-host differences and options that need quotes, such as ProxyCommand, in
# ~/.ssh/config.
PROFILING_SSH_OPTS ?=
# Relative to the SSH user's home on every host.
PROFILING_REMOTE_DIR ?= vetchium-profiling
# Set both to skip reading the memory and CPU count over SSH.
PROFILING_HOST_MEMORY_KB ?=
PROFILING_HOST_CPUS ?=
# Space-separated machines that run k6; empty runs k6 on the control host.
LOAD_HOSTS ?=
# The sizings file and the sizings to run (PRF-SIZ-001); the root Makefile
# passes an absolute SIZINGS_PATH, because this one runs in this directory.
SIZINGS_PATH ?= $(abspath vmsizing.json)
VMSIZING ?=
VICTORIAMETRICS_URL := http://127.0.0.1:28428
# Seconds that VictoriaMetrics needs to scrape the last samples of a hold.
SCRAPE_WAIT := 15
sizing := cd ../../backend && go run ./cmd/profiling-sizing

# Each deploy starts a new run unless the command line or the environment
# names one. The run name labels every series and names the reports folder.
# The checks run while make reads this file, so a refused deploy stops before
# `secrets` replaces the running environment's passwords.
ifneq ($(filter render,$(MAKECMDGOALS)),)
ifeq ($(filter command line environment environment override,$(origin PROFILING_RUN)),)
PROFILING_RUN := $(shell date -u +%Y%m%dT%H%M%SZ)
endif
ifneq ($(shell printf '%s\n' '$(subst ',",$(PROFILING_RUN))' | grep -Ex '[A-Za-z0-9_-][A-Za-z0-9._-]*'),$(or $(PROFILING_RUN),empty))
$(error PROFILING_RUN '$(PROFILING_RUN)' must use only letters, digits, dots, hyphens, and underscores, and not start with a dot)
endif
ifneq ($(wildcard $(REPORTS)/$(PROFILING_RUN)),)
$(error $(REPORTS)/$(PROFILING_RUN) exists; name a new PROFILING_RUN so the runs stay apart)
endif
endif

# A deploy older than the run name, or a load without a deploy, gets this one.
PROFILING_RUN ?= unnamed

IP_global = $(GLOBAL_IP)
IP_sgp = $(SGP_IP)
IP_deu = $(DEU_IP)
# Local ports for the Admin portal tunnels, one per tenant so both can run.
ADMIN_TUNNEL_PORT_sgp := 18081
ADMIN_TUNNEL_PORT_deu := 18082

ssh := ssh -o BatchMode=yes $(PROFILING_SSH_OPTS)
# The ssh command `info` prints for a person to run.
ssh_hint := ssh$(if $(strip $(PROFILING_SSH_OPTS)), $(strip $(PROFILING_SSH_OPTS)))
dc := docker compose --project-name $(PROJECT) --file compose.json
# A pinned image every host pulls anyway; check-hosts starts it once.
CHECK_IMAGE := $(shell grep -o '"postgres:[^"]*"' global.json | head -n 1 | tr -d '"')

# The three addresses go into extra_hosts and URLs, so each must be IPv4.
define require_hosts
@test -n "$(GLOBAL_IP)" && test -n "$(SGP_IP)" && test -n "$(DEU_IP)" || \
	{ echo "usage: make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>"; exit 1; }
@for ip in $(GLOBAL_IP) $(SGP_IP) $(DEU_IP); do \
	printf '%s\n' "$$ip" | grep -Eqx '([0-9]{1,3}\.){3}[0-9]{1,3}' || \
		{ echo "$$ip: GLOBAL_IP, SGP_IP, and DEU_IP must be IPv4 addresses"; exit 1; }; \
done
@case "$(PROFILING_REMOTE_DIR)" in ''|/|.|..|*..*|*' '*|'~'*|*/*) \
	echo "PROFILING_REMOTE_DIR must be one directory name, without a slash"; exit 1;; esac
$(require_ssh_opts)
endef

# The shell, load.sh, hosts.env, and `info` read PROFILING_SSH_OPTS in
# different ways, which agree only without these characters.
define require_ssh_opts
@case '$(subst ',",$(PROFILING_SSH_OPTS))' in *[\'\"\$$\\\`%#]*) \
	echo "PROFILING_SSH_OPTS must not hold quotes, \$$, \\, \`, %, or #; put such options in ~/.ssh/config"; exit 1;; esac
endef


.PHONY: check-hosts secrets render deploy monitoring seed sizings-check \
	sizings contention info clean

# Stops at the first host that the deploy cannot use, before anything is
# removed: SSH, the clock, and Docker. It installs nothing. The snap Docker passes `docker version` but
# fails the last two checks: its data root differs, and a container with
# no-new-privileges cannot start there.
check-hosts:
	$(require_hosts)
	@$(foreach h,$(HOSTS),$(call check_host,$(h),$(IP_$(h)));)

define check_host
echo "==> check $(1) ($(2))"; \
err=$$($(ssh) "$(PROFILING_SSH_USER)@$(2)" true 2>&1) || \
	{ echo "$(1) ($(2)): ssh as $(PROFILING_SSH_USER) failed: $$err"; exit 1; }; \
remote_time=$$($(ssh) "$(PROFILING_SSH_USER)@$(2)" "date -u +%s"); \
skew=$$((remote_time - $$(date -u +%s))); \
test "$${skew#-}" -le $(MAX_CLOCK_SKEW) || \
	{ echo "$(1) ($(2)): the clock is $$skew s off this machine's; sync it, for example with chrony's 'makestep 1 -1', because the run's certificates start when they are made"; exit 1; }; \
for cmd in "docker version" "docker compose version"; do \
	$(ssh) "$(PROFILING_SSH_USER)@$(2)" "$$cmd" >/dev/null 2>&1 || \
		{ echo "$(1) ($(2)): '$$cmd' failed for $(PROFILING_SSH_USER); install Docker Engine with Compose v2 and let this user run it without sudo"; exit 1; }; \
done; \
root=$$($(ssh) "$(PROFILING_SSH_USER)@$(2)" "docker info --format '{{.DockerRootDir}}'" 2>&1); \
test "$$root" = /var/lib/docker || \
	{ echo "$(1) ($(2)): the Docker data root is '$$root', not /var/lib/docker; install Docker Engine from Docker's apt repository, not the snap"; exit 1; }; \
$(ssh) "$(PROFILING_SSH_USER)@$(2)" \
	"docker run --rm --security-opt no-new-privileges:true $(CHECK_IMAGE) true" >/dev/null 2>&1 || \
	{ echo "$(1) ($(2)): a container with no-new-privileges cannot start; install Docker Engine from Docker's apt repository, not the snap"; exit 1; }
endef

# Every run starts over: new passwords, keys, and certificates, so the databases
# and object stores of the previous run can never be reused. The files stay
# mode 0600 here; `render` copies them to the hosts.
secrets:
	@rm -rf $(SECRETS)
	@install -d -m 700 $(SECRETS)
	@../../dev/generate-mesh-pki.sh $(SECRETS) $(TENANTS)
	@sh ../../dev/generate-seaweed-s3-secrets.sh $(SECRETS) $(TENANTS)
	@umask 077; for name in identity_digest_key \
		global_postgres_password global_app_postgres_password \
		$(foreach t,$(TENANTS),$(t)_postgres_password $(t)_app_postgres_password \
			$(t)_admin_credential_key $(t)_hub_credential_key \
			$(t)_orgs_credential_key $(t)_mesh_credential); do \
		printf '%s' "$$(openssl rand -hex 32)" > "$(SECRETS)/$$name"; \
	done; \
	printf '%s' "$$(openssl rand -hex 16)" > $(SECRETS)/admin_password; \
	printf '%s' "$$(openssl rand -hex 16)" > $(SECRETS)/profiling_user_password; \
	printf '%s' "$$(openssl rand -hex 32)" > $(SECRETS)/profiling_session_key
	@find $(SECRETS) -type f -exec chmod 600 {} +
	@echo "generated $(SECRETS)/"

# Writes .state/<host>/, the directory `deploy` copies to that host: its
# Compose file, .env, configuration, and the secrets it mounts. The files in
# its 0700 secrets/ directory are world-readable because Compose bind-mounts
# each with its host mode and the services run as unprivileged users.
render:
	$(require_hosts)
	@rm -rf $(STATE)
	@install -d -m 700 $(STATE)
	@install -d $(REPORTS)/$(PROFILING_RUN)
	@set -eu; \
	printf '%s ?= %s\n' GLOBAL_IP "$(GLOBAL_IP)" SGP_IP "$(SGP_IP)" DEU_IP "$(DEU_IP)" \
		PROFILING_SSH_USER "$(PROFILING_SSH_USER)" \
		PROFILING_SSH_OPTS "$(PROFILING_SSH_OPTS)" \
		PROFILING_REMOTE_DIR "$(PROFILING_REMOTE_DIR)" \
		PROFILING_RUN "$(PROFILING_RUN)" > $(STATE)/hosts.env; \
	printf '%s=%s\n' PROFILING_RUN "$(PROFILING_RUN)" \
		STARTED "$$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
		REGISTRY "$(REGISTRY)" TAG "$(TAG)" GLOBAL_IP "$(GLOBAL_IP)" \
		SGP_IP "$(SGP_IP)" DEU_IP "$(DEU_IP)" > $(REPORTS)/$(PROFILING_RUN)/run.env; \
	key_id=$$(printf 'vetchium-identity-digest-root\x00%s' "$$(cat $(SECRETS)/identity_digest_key)" | \
		openssl dgst -sha256 -r | cut -d ' ' -f1); \
	key_id=$$(printf 'vetchium/identity-digest/key-id/v1' | \
		openssl dgst -sha256 -mac hmac -macopt "hexkey:$$key_id" -r | cut -c1-16); \
	facts() { \
		if test -n "$(PROFILING_HOST_MEMORY_KB)" && test -n "$(PROFILING_HOST_CPUS)"; then \
			printf '%s\n%s\n' "$(PROFILING_HOST_MEMORY_KB)" "$(PROFILING_HOST_CPUS)"; \
		else \
			$(ssh) "$(PROFILING_SSH_USER)@$$1" \
				"awk '/^MemTotal:/ {print \$$2}' /proc/meminfo; getconf _NPROCESSORS_ONLN"; \
		fi; \
	}; \
	for h in $(HOSTS); do \
		case $$h in global) ip=$(GLOBAL_IP);; sgp) ip=$(SGP_IP);; deu) ip=$(DEU_IP);; esac; \
		dir=$(STATE)/$$h; \
		install -d -m 700 $$dir $$dir/secrets; \
		out=$$(facts "$$ip"); \
		mem_kb=$$(printf '%s\n' "$$out" | sed -n 1p); cpus=$$(printf '%s\n' "$$out" | sed -n 2p); \
		case "$$mem_kb$$cpus" in ''|*[!0-9]*) echo "$$h ($$ip): could not read the memory and CPU count"; exit 1;; esac; \
		mb=$$((mem_kb / 1024)); \
		maintenance=$$((mb / 20)); if test $$maintenance -gt 2048; then maintenance=2048; fi; \
		shm=$$((mb / 8)); if test $$shm -lt 1024; then shm=1024; fi; \
		maxconn=$$((5 * cpus + 20)); if test $$maxconn -lt 200; then maxconn=200; fi; \
		work=$$((mb / (4 * maxconn))); if test $$work -lt 1; then work=1; fi; \
		{ \
			printf 'REGISTRY=%s\nTAG=%s\n' "$(REGISTRY)" "$(TAG)"; \
			printf 'GLOBAL_IP=%s\nSGP_IP=%s\nDEU_IP=%s\n' "$(GLOBAL_IP)" "$(SGP_IP)" "$(DEU_IP)"; \
			printf 'PG_SHARED_BUFFERS=%sMB\nPG_EFFECTIVE_CACHE_SIZE=%sMB\n' $$((mb / 4)) $$((mb * 3 / 4)); \
			printf 'PG_MAINTENANCE_WORK_MEM=%sMB\nPG_WORK_MEM=%sMB\nPG_MAX_WORKER_PROCESSES=%s\n' \
				$$maintenance $$work $$cpus; \
			printf 'PG_SHM_SIZE=%sm\nPG_MAX_CONNECTIONS=%s\n' $$shm $$maxconn; \
			if test $$h = global; then \
				printf 'GLOBAL_POSTGRES_PASSWORD=%s\n' "$$(cat $(SECRETS)/global_postgres_password)"; \
			else \
				printf 'TENANT=%s\nPOSTGRES_PASSWORD=%s\n' $$h "$$(cat $(SECRETS)/$${h}_postgres_password)"; \
				printf 'TENANT_IP=%s\n' "$$ip"; \
			fi; \
		} > $$dir/.env; \
		chmod 600 $$dir/.env; \
		cp ../../db/bootstrap/entrypoint.sh $$dir/db-entrypoint.sh; \
		cp ../../db/bootstrap/init.sql $$dir/db-init.sql; \
		if test $$h = global; then \
			cp global.json $$dir/compose.json; \
			sed "s/SET_BY_MAKE_FROM_THE_IDENTITY_DIGEST_KEY/$$key_id/" \
				global-coordinator.json > $$dir/global-coordinator.json; \
			cp country-table.json $$dir/; \
			for n in global_postgres_password global_app_postgres_password mesh_ca_certificate \
				global_coordinator_tls_certificate global_coordinator_tls_key \
				global_coordinator_health_certificate global_coordinator_health_key; do \
				cp $(SECRETS)/$$n $$dir/secrets/$$n; \
			done; \
		else \
			cp region.json $$dir/compose.json; \
			cp traefik.json country-table.json $$dir/; \
			cp ../../dev/seaweedfs-entrypoint.sh $$dir/seaweedfs-entrypoint.sh; \
			sed "s/@TENANT_IP@/$$ip/g" $$h/config.json > $$dir/config.json; \
			for n in postgres_password app_postgres_password admin_credential_key \
				hub_credential_key orgs_credential_key mesh_credential; do \
				cp $(SECRETS)/$${h}_$$n $$dir/secrets/$$n; \
			done; \
			for n in config access_key secret_key; do \
				cp $(SECRETS)/seaweed_s3_$${h}_$$n $$dir/secrets/seaweed_s3_$$n; \
			done; \
			for n in certificate key; do \
				cp $(SECRETS)/mesh_client_$${h}_$$n $$dir/secrets/mesh_client_$$n; \
				cp $(SECRETS)/mesh_server_$${h}_$$n $$dir/secrets/mesh_server_$$n; \
			done; \
			cp $(SECRETS)/identity_digest_key $(SECRETS)/mesh_ca_certificate $$dir/secrets/; \
		fi; \
		find $$dir/secrets -type f -exec chmod 644 {} +; \
		find $$dir -type f -not -path "$$dir/secrets/*" -not -name .env -exec chmod 644 {} +; \
		chmod 755 $$dir/db-entrypoint.sh $$dir/seaweedfs-entrypoint.sh 2>/dev/null || true; \
		echo "rendered $$dir ($$ip: $$((mem_kb / 1024)) MB, $$cpus CPUs)"; \
	done; \
	sed -e "s/@SGP_IP@/$(SGP_IP)/g" -e "s/@DEU_IP@/$(DEU_IP)/g" \
		-e "s/@GLOBAL_IP@/$(GLOBAL_IP)/g" -e "s/@RUN@/$(PROFILING_RUN)/g" \
		monitoring/scrape.yml.template > $(STATE)/scrape.yml
	chmod 644 $(STATE)/scrape.yml

# Per host: remove what the previous run left, copy the files, pull every image
# before anything starts, migrate, add the extensions and the tenant
# administrator, then start the services. The global host goes first because
# the tenants register their accounts with its coordinator. A failed migration
# stops the target. The image digests each host pulled go beside the reports,
# because TAG can name a moving tag such as latest.
deploy:
	$(require_hosts)
	@set -eu; \
	remote="$(PROFILING_SSH_USER)@"; dir="$(PROFILING_REMOTE_DIR)"; \
	run() { $(ssh) "$$remote$$1" "cd $$dir && $$2"; }; \
	for h in $(HOSTS); do \
		case $$h in global) ip=$(GLOBAL_IP); db=global-db; dbname=global_db; mig=global-migrate;; \
			sgp) ip=$(SGP_IP); db=db; dbname=tenant_db; mig=migrate;; \
			deu) ip=$(DEU_IP); db=db; dbname=tenant_db; mig=migrate;; esac; \
		echo "==> deploy $$h ($$ip)"; \
		$(ssh) "$$remote$$ip" sh -s $(PROJECT) < reset-project.sh; \
		$(ssh) "$$remote$$ip" "rm -rf $$dir/secrets; mkdir -p $$dir"; \
		COPYFILE_DISABLE=1 tar --no-xattrs -C $(STATE)/$$h -cf - . | \
			$(ssh) "$$remote$$ip" "tar -C $$dir -xpf - && chmod 700 $$dir/secrets && chmod 600 $$dir/.env"; \
		run $$ip "$(dc) --profile migrate pull --quiet"; \
		run $$ip "docker image inspect --format '{{.RepoTags}} {{.RepoDigests}}' \$$($(dc) --profile migrate config --images)" \
			> $(REPORTS)/$(PROFILING_RUN)/images-$$h.txt; \
		run $$ip "$(dc) up --detach --wait --wait-timeout $(WAIT_TIMEOUT) $$db"; \
		run $$ip "$(dc) exec -T $$db pg_isready -U vetchium_owner -d $$dbname"; \
		run $$ip "$(dc) --profile migrate run --rm $$mig up" || \
			{ echo "$$mig on $$h ($$ip) failed; the deploy stopped"; exit 1; }; \
		if test $$h = global; then \
			for action in apply check; do \
				run $$ip "$(dc) --profile migrate run --rm global-country-shards country-shards $$action -table /etc/vetchium/country-table.json" || \
					{ echo "country-shards $$action failed; the deploy stopped"; exit 1; }; \
			done; \
		fi; \
		run $$ip "$(dc) exec -T $$db psql -U vetchium_owner -d $$dbname -v ON_ERROR_STOP=1 -q -c 'CREATE EXTENSION IF NOT EXISTS pg_stat_statements'"; \
		if test $$h != global; then \
			hash=$$(printf "SET client_min_messages = warning; \
				CREATE EXTENSION IF NOT EXISTS pgcrypto; \
				SELECT crypt('%s', gen_salt('bf', 10));" "$$(cat $(SECRETS)/admin_password)" | \
				$(ssh) "$$remote$$ip" "cd $$dir && $(dc) exec -T db psql -U vetchium_owner -d postgres -v ON_ERROR_STOP=1 -qtA"); \
			$(ssh) "$$remote$$ip" "cd $$dir && $(dc) exec -T db psql -U vetchium_owner -d tenant_db -v ON_ERROR_STOP=1 -q -v email=admin@$$h.test -v 'name=$$h Administrator' -v 'hash=$$hash'" \
				< ../staging/admin.sql; \
		fi; \
		run $$ip "$(dc) up --detach --wait --wait-timeout $(WAIT_TIMEOUT) --remove-orphans"; \
	done

# VictoriaMetrics and Grafana run here, on the control host; the three hosts
# run only exporters. The VictoriaMetrics volume outlives each deploy, so runs
# against other hosts stay comparable; only `clean` deletes it. Recreating
# the containers loads the new scrape file.
monitoring:
	docker compose --file monitoring.json --project-name $(MONITORING_PROJECT) \
		up --detach --wait --wait-timeout $(WAIT_TIMEOUT) --force-recreate --remove-orphans

# Runs the seeder on this machine, against each host's PostgreSQL through an SSH
# forward: PostgreSQL binds 127.0.0.1 on its host and nothing else. The forwards
# end with the target. HUB_USERS, ORGS, and ORG_USERS are target totals; the
# seeder adds only the accounts the databases lack (PRF-SEED-005).
SEED_PORT_global := 25432
SEED_PORT_sgp := 25433
SEED_PORT_deu := 25434

seed:
	$(require_hosts)
	@test -f $(SECRETS)/profiling_user_password || \
		{ echo "no $(SECRETS)/profiling_user_password; the deploy has not run"; exit 1; }
	@set -eu; \
	pids=; \
	trap 'kill $$pids 2>/dev/null || true' EXIT; \
	encode() { \
		local text=$$1 out= c i; \
		for ((i = 0; i < $${#text}; i++)); do \
			c=$${text:i:1}; \
			case $$c in [A-Za-z0-9.~_-]) out+=$$c;; *) out+=$$(printf '%%%02X' "'$$c");; esac; \
		done; \
		printf '%s' "$$out"; \
	}; \
	listening() { (exec 3<>/dev/tcp/127.0.0.1/$$1) 2>/dev/null; }; \
	forward() { \
		if listening $$3; then echo "local port $$3 is in use; the forward to $$1 cannot start"; exit 1; fi; \
		$(ssh) -o ExitOnForwardFailure=yes -N -L $$3:127.0.0.1:5432 "$(PROFILING_SSH_USER)@$$2" & \
		pids="$$pids $$!"; \
		for _ in $$(seq 100); do \
			if listening $$3 && kill -0 $$! 2>/dev/null; then return 0; fi; \
			sleep 0.2; \
		done; \
		echo "the SSH forward to $$1 ($$2) did not open"; exit 1; \
	}; \
	dsn() { \
		printf 'postgres://vetchium_owner:%s@127.0.0.1:%s/%s?sslmode=disable' \
			"$$(encode "$$(cat '$(CURDIR)/$(SECRETS)'/$$1)")" "$$2" "$$3"; \
	}; \
	forward global $(GLOBAL_IP) $(SEED_PORT_global); \
	forward sgp $(SGP_IP) $(SEED_PORT_sgp); \
	forward deu $(DEU_IP) $(SEED_PORT_deu); \
	cd ../../backend; \
	PROFILING_GLOBAL_DSN=$$(dsn global_postgres_password $(SEED_PORT_global) global_db) \
	PROFILING_SGP_DSN=$$(dsn sgp_postgres_password $(SEED_PORT_sgp) tenant_db) \
	PROFILING_DEU_DSN=$$(dsn deu_postgres_password $(SEED_PORT_deu) tenant_db) \
	PROFILING_SECRETS_DIR='$(CURDIR)/$(SECRETS)' \
	PROFILING_CONFIG_DIR='$(CURDIR)' \
	PROFILING_ACCOUNTS_FILE='$(CURDIR)/$(STATE)/accounts.json' \
	PROFILING_SGP_BASE_URL=http://$(SGP_IP) \
	PROFILING_DEU_BASE_URL=http://$(DEU_IP) \
	$(if $(HUB_USERS),HUB_USERS=$(HUB_USERS)) \
	$(if $(ORGS),ORGS=$(ORGS)) \
	$(if $(ORG_USERS),ORG_USERS=$(ORG_USERS)) \
	go run ./cmd/profiling-seed

# Validates the sizings file and VMSIZING, and prints the names it will run in
# the file's order. `make profiling` runs it before any host changes.
sizings-check:
	@case '$(VMSIZING)' in *[!a-z0-9,-]*) \
		echo "VMSIZING '$(VMSIZING)' must be sizing names of lowercase letters, digits, and hyphens, separated by commas"; exit 2;; esac
	@$(sizing) check --file '$(SIZINGS_PATH)' --select '$(VMSIZING)' --config-dir '$(CURDIR)'

# The container name, status, restart count, and OOM flag of every profiling
# container on the three hosts, one line each, prefixed by the host's name.
define snapshot_containers
: > "$(1)"; \
for h in $(HOSTS); do \
	case $$h in global) ip=$(GLOBAL_IP);; sgp) ip=$(SGP_IP);; deu) ip=$(DEU_IP);; esac; \
	$(ssh) "$(PROFILING_SSH_USER)@$$ip" \
		"docker inspect --format '{{.Name}} {{.State.Status}} {{.RestartCount}} {{.State.OOMKilled}}' \$$(docker ps --all --quiet --filter label=com.docker.compose.project=$(PROJECT))" \
		| sed "s|^|$$h |" >> "$(1)"; \
done
endef

# Runs the selected sizings in the file's order on the deployed environment
# and stops after the first that is not a pass (PRF-SIZ-008). The run reads
# only the copy of the sizings file in the report directory. Verdicts are
# results, so a fail or an inconclusive verdict ends the loop with success;
# any other failure stops the target. load.sh exits 0, 99 for a crossed k6
# threshold, or 3 for a tool failure (PRF-LOAD-014). The runner is built
# first, because `go run` turns every non-zero exit code into 1, which would
# hide the verdicts.
sizings:
	$(require_hosts)
	@test -f $(SECRETS)/profiling_user_password || \
		{ echo "no $(SECRETS)/profiling_user_password; the deploy has not run"; exit 1; }
	@docker compose --file monitoring.json --project-name $(MONITORING_PROJECT) \
		ps --status running --services | grep -qx victoriametrics || \
		{ echo "the monitoring project is not running"; exit 1; }
	@set -eu; \
	work=$$(mktemp -d); trap 'rm -rf "$$work"' EXIT; \
	bin=$$work/profiling-sizing; \
	(cd ../../backend && go build -o "$$bin" ./cmd/profiling-sizing); \
	dir='$(CURDIR)/$(REPORTS)/$(PROFILING_RUN)'; file=$$dir/vmsizing.json; \
	install -d "$$dir"; cp '$(SIZINGS_PATH)' "$$file"; \
	names=$$("$$bin" check --file "$$file" --select '$(VMSIZING)' --config-dir '$(CURDIR)'); \
	selection=$$(printf '%s' "$$names" | tr '\n' ','); selection=$${selection%,}; \
	echo "==> sizings $$selection from $$file; report $$dir/report.md"; \
	export LOAD_HOSTS='$(LOAD_HOSTS)' PROFILING_RUN='$(PROFILING_RUN)' \
		PROFILING_SSH_USER='$(PROFILING_SSH_USER)' PROFILING_SSH_OPTS='$(PROFILING_SSH_OPTS)' \
		PROFILING_REMOTE_DIR='$(PROFILING_REMOTE_DIR)' STATE='$(STATE)' REPORTS='$(REPORTS)' \
		MONITORING_NETWORK='$(MONITORING_NETWORK)'; \
	for name in $$names; do \
		echo; echo "==> sizing $$name"; \
		envs=$$("$$bin" env --file "$$file" --select "$$selection" --name "$$name") || \
			{ echo "profiling-sizing env failed for $$name"; exit 1; }; \
		set -a; eval "$$envs"; set +a; \
		$(call snapshot_containers,$$work/before); \
		started=$$(date +%s); \
		$(MAKE) --no-print-directory seed HUB_USERS=$$HUB_USERS ORGS=$$ORGS ORG_USERS=$$ORG_USERS; \
		seed_accounts=$$(($$(date +%s) - started)); \
		echo "==> accounts: $$seed_accounts s"; \
		started=$$(date +%s); content_ok=true; \
		for phase in seed-orgs seed-hub seed-pipeline; do \
			code=0; SCENARIO=$$phase SIZING=$$name ./load.sh || code=$$?; \
			case $$code in \
				0) ;; \
				99) content_ok=false; echo "==> $$phase crossed a k6 threshold: the content is incomplete"; break;; \
				*) echo "$$phase failed with exit code $$code"; exit 1;; \
			esac; \
		done; \
		seed_content=$$(($$(date +%s) - started)); \
		echo "==> content: $$seed_content s, ok: $$content_ok"; \
		hold_start=0; hold_end=0; \
		if test $$content_ok = true; then \
			result=$$work/result; rm -rf "$$result"; \
			echo "==> mixed at $$RATE iterations/s: $$WARMUP warmup, $$HOLD hold"; \
			code=0; SCENARIO=mixed SIZING=$$name RESULT_DIR=$$result ./load.sh || code=$$?; \
			case $$code in \
				0) ;; \
				99) echo "k6 crossed a threshold; the evaluation decides whether the sizing carried the load";; \
				*) echo "mixed failed with exit code $$code"; exit 1;; \
			esac; \
			. "$$result/hold.env"; hold_start=$$HOLD_START; hold_end=$$HOLD_END; \
			echo "==> waiting $(SCRAPE_WAIT) s for the last scrape"; sleep $(SCRAPE_WAIT); \
			$(call snapshot_containers,$$work/after); \
		fi; \
		code=0; \
		"$$bin" evaluate --file "$$file" --name "$$name" --run '$(PROFILING_RUN)' \
			--report-dir "$$dir" --vm-url $(VICTORIAMETRICS_URL) \
			--hold-start $$hold_start --hold-end $$hold_end \
			--seed-accounts-seconds $$seed_accounts --seed-content-seconds $$seed_content \
			--seed-content-ok $$content_ok \
			--containers-before "$$work/before" --containers-after "$$work/after" \
			--load-cpu "$$work/result/load-cpu.txt" \
			--load-hosts '$(LOAD_HOSTS)' --tag '$(TAG)' || code=$$?; \
		case $$code in \
			0) ;; \
			10|11) echo "==> stopping: $$name did not pass"; break;; \
			*) echo "evaluate failed with exit code $$code"; exit 1;; \
		esac; \
	done; \
	echo; echo "Selected sizings: $$selection"; \
	awk '/^## /{exit} {print}' "$$dir/report.md"; \
	echo "Report: $$dir/report.md"

# The contention scenario against the data of the last sizing (PRF-LOAD-015).
# It ends the sessions of some users and takes the seeded invitations, so it
# runs last on a deploy.
contention:
	$(require_hosts)
	@LOAD_HOSTS='$(LOAD_HOSTS)' PROFILING_RUN='$(PROFILING_RUN)' \
		PROFILING_SSH_USER='$(PROFILING_SSH_USER)' PROFILING_SSH_OPTS='$(PROFILING_SSH_OPTS)' \
		PROFILING_REMOTE_DIR='$(PROFILING_REMOTE_DIR)' STATE='$(STATE)' REPORTS='$(REPORTS)' \
		MONITORING_NETWORK='$(MONITORING_NETWORK)' HOLD='$(HOLD)' \
		CONTENTION_REGION='$(CONTENTION_REGION)' \
		SCENARIO=contention SIZING=contention ./load.sh

# Names secret files rather than printing their contents.
info:
	$(require_ssh_opts)
	@test -n "$(GLOBAL_IP)" || { echo "no profiling environment rendered yet; run make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>"; exit 1; }
	@printf '\n%s\n' 'Run'
	@printf '  %s; reports, image digests, and run.env in $(CURDIR)/$(REPORTS)/%s/\n' '$(PROFILING_RUN)' '$(PROFILING_RUN)'
	@printf '\n%s\n' 'APIs (plain HTTP)'
	@$(foreach t,$(TENANTS),printf '  %-5s hub  http://%s/api/hub/\n        orgs http://%s/api/orgs/\n        media http://%s:8082\n' \
		$(t) $(IP_$(t)) $(IP_$(t)) $(IP_$(t));)
	@printf '  global coordinator https://%s:8080 (mutual TLS)\n' $(GLOBAL_IP)
	@printf '\n%s\n' 'Admin portal (through an SSH tunnel: the browser needs a secure context, and the password stays off the network)'
	@$(foreach t,$(TENANTS),printf '  %-5s $(ssh_hint) -N -L %s:127.0.0.1:8081 %s@%s, then http://127.0.0.1:%s\n' \
		$(t) $(ADMIN_TUNNEL_PORT_$(t)) $(PROFILING_SSH_USER) $(IP_$(t)) $(ADMIN_TUNNEL_PORT_$(t));)
	@printf '\n%s\n' 'Monitoring (on this machine)'
	@printf '  Grafana         http://127.0.0.1:28090\n  VictoriaMetrics http://127.0.0.1:28428\n'
	@printf '\n%s\n' 'Credentials'
	@$(foreach t,$(TENANTS),printf '  Admin portal %-3s admin@%s.test, password in $(CURDIR)/$(SECRETS)/admin_password\n' $(t) $(t);)
	@printf '  Seeded users share the password in $(CURDIR)/$(SECRETS)/profiling_user_password\n'
	@printf '  Seeded sessions: $(CURDIR)/$(STATE)/accounts.json (the seeder rewrites it for every sizing)\n'
	@printf '\n%s\n' 'Hosts'
	@$(foreach h,$(HOSTS),printf '  %-7s $(ssh_hint) %s@%s, files in ~/%s\n' $(h) $(PROFILING_SSH_USER) $(IP_$(h)) $(PROFILING_REMOTE_DIR);)

# Removes the profiling projects, their volumes, and the copied files from the
# three hosts, then the monitoring project and its metrics volume. The local
# secrets, rendered files, and reports stay.
clean:
	$(require_hosts)
	@set -eu; \
	for h in $(HOSTS); do \
		case $$h in global) ip=$(GLOBAL_IP);; sgp) ip=$(SGP_IP);; deu) ip=$(DEU_IP);; esac; \
		echo "==> clean $$h ($$ip)"; \
		$(ssh) "$(PROFILING_SSH_USER)@$$ip" sh -s $(PROJECT) < reset-project.sh; \
		$(ssh) "$(PROFILING_SSH_USER)@$$ip" "rm -rf $(PROFILING_REMOTE_DIR)"; \
	done; \
	for host in $(LOAD_HOSTS); do \
		echo "==> clean load host $$host"; \
		$(ssh) "$(PROFILING_SSH_USER)@$$host" "docker rm --force vetchium-profiling-k6 >/dev/null 2>&1; rm -rf $(PROFILING_REMOTE_DIR)-load"; \
	done
	@install -d -m 700 $(STATE)
	@test -f $(STATE)/scrape.yml || : > $(STATE)/scrape.yml
	docker compose --file monitoring.json --project-name $(MONITORING_PROJECT) \
		down --volumes --remove-orphans
