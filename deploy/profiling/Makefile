SHELL := bash
.SHELLFLAGS := -eu -o pipefail -c
.DEFAULT_GOAL := info
# The goals of one `make profiling` run in order; a parallel run would not.
.NOTPARALLEL:

# Runs on the control host: any Linux or macOS machine with Docker, ssh, tar,
# and openssl. The three hosts need only Docker Engine and Compose v2.
REGISTRY ?= ghcr.io/vetchium
TAG ?= latest
PROFILING_SSH_USER ?= $(USER)
# Relative to the SSH user's home on every host.
PROFILING_REMOTE_DIR ?= vetchium-profiling
# Set both to skip reading the memory and CPU count over SSH.
PROFILING_HOST_MEMORY_KB ?=
PROFILING_HOST_CPUS ?=

SECRETS := .secrets
STATE := .state
WAIT_TIMEOUT := 300
TENANTS := sgp deu
HOSTS := global sgp deu
PROJECT := vetchium-profiling
MONITORING_PROJECT := vetchium-profiling-monitoring

# `render` records the addresses it was given, so `info` needs none.
-include $(STATE)/hosts.env

IP_global = $(GLOBAL_IP)
IP_sgp = $(SGP_IP)
IP_deu = $(DEU_IP)

ssh := ssh -o BatchMode=yes
dc := docker compose --project-name $(PROJECT) --file compose.json

define require_hosts
@test -n "$(GLOBAL_IP)" && test -n "$(SGP_IP)" && test -n "$(DEU_IP)" || \
	{ echo "usage: make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>"; exit 1; }
@case "$(PROFILING_REMOTE_DIR)" in ''|/|.|..|*..*|*' '*|'~'*) \
	echo "PROFILING_REMOTE_DIR must be a plain relative directory name"; exit 1;; esac
endef

.PHONY: check-hosts secrets render deploy monitoring seed load info clean

# Stops at the first host that lacks a working Docker or Compose v2 for the SSH
# user. It installs nothing.
check-hosts:
	$(require_hosts)
	@$(foreach h,$(HOSTS),$(call check_host,$(h),$(IP_$(h)));)

define check_host
echo "==> check $(1) ($(2))"; \
for cmd in "docker version" "docker compose version"; do \
	$(ssh) "$(PROFILING_SSH_USER)@$(2)" "$$cmd" >/dev/null 2>&1 || \
		{ echo "$(1) ($(2)): '$$cmd' failed for $(PROFILING_SSH_USER); install Docker Engine with Compose v2, let this user run it without sudo, and allow key-based SSH"; exit 1; }; \
done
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
	printf '%s' "$$(openssl rand -hex 16)" > $(SECRETS)/profiling_user_password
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
	@set -eu; \
	printf 'GLOBAL_IP=%s\nSGP_IP=%s\nDEU_IP=%s\nPROFILING_SSH_USER?=%s\nPROFILING_REMOTE_DIR?=%s\n' \
		"$(GLOBAL_IP)" "$(SGP_IP)" "$(DEU_IP)" "$(PROFILING_SSH_USER)" \
		"$(PROFILING_REMOTE_DIR)" > $(STATE)/hosts.env; \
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
			fi; \
		} > $$dir/.env; \
		chmod 600 $$dir/.env; \
		cp ../../db/bootstrap/entrypoint.sh $$dir/db-entrypoint.sh; \
		cp ../../db/bootstrap/init.sql $$dir/db-init.sql; \
		if test $$h = global; then \
			cp global.json $$dir/compose.json; \
			sed "s/SET_BY_MAKE_FROM_THE_IDENTITY_DIGEST_KEY/$$key_id/" \
				global-coordinator.json > $$dir/global-coordinator.json; \
			for n in global_postgres_password global_app_postgres_password mesh_ca_certificate \
				global_coordinator_tls_certificate global_coordinator_tls_key \
				global_coordinator_health_certificate global_coordinator_health_key; do \
				cp $(SECRETS)/$$n $$dir/secrets/$$n; \
			done; \
		else \
			cp region.json $$dir/compose.json; \
			cp traefik.json signup-regions.json $$dir/; \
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
		-e "s/@GLOBAL_IP@/$(GLOBAL_IP)/g" monitoring/scrape.yml.template > $(STATE)/scrape.yml
	chmod 644 $(STATE)/scrape.yml

# Per host: remove what the previous run left, copy the files, pull every image
# before anything starts, migrate, add the extensions and the tenant
# administrator, then start the services. The global host goes first because
# the tenants register their accounts with its coordinator. A failed migration
# stops the target.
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
		$(ssh) "$$remote$$ip" "if test -f $$dir/compose.json; then cd $$dir && $(dc) down --volumes --remove-orphans; fi; rm -rf $$dir/secrets; mkdir -p $$dir"; \
		COPYFILE_DISABLE=1 tar -C $(STATE)/$$h -cf - . | \
			$(ssh) "$$remote$$ip" "tar -C $$dir -xpf - && chmod 700 $$dir/secrets && chmod 600 $$dir/.env"; \
		run $$ip "$(dc) --profile migrate pull --quiet"; \
		run $$ip "$(dc) up --detach --wait --wait-timeout $(WAIT_TIMEOUT) $$db"; \
		run $$ip "$(dc) exec -T $$db pg_isready -U vetchium_owner -d $$dbname"; \
		run $$ip "$(dc) --profile migrate run --rm $$mig up" || \
			{ echo "$$mig on $$h ($$ip) failed; the deploy stopped"; exit 1; }; \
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
# run only exporters.
monitoring:
	docker compose --file monitoring.json --project-name $(MONITORING_PROJECT) \
		down --volumes --remove-orphans
	docker compose --file monitoring.json --project-name $(MONITORING_PROJECT) \
		up --detach --wait --wait-timeout $(WAIT_TIMEOUT)

# Runs the seeder on this machine, against each host's PostgreSQL through an SSH
# forward: PostgreSQL binds 127.0.0.1 on its host and nothing else. The forwards
# end with the target. The seeder refuses a database it has seeded before.
SEED_PORT_global := 25432
SEED_PORT_sgp := 25433
SEED_PORT_deu := 25434

seed:
	$(require_hosts)
	@test -f $(SECRETS)/profiling_user_password || \
		{ echo "no $(SECRETS)/profiling_user_password; run make profiling first"; exit 1; }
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

# Runs one k6 scenario from this machine, in a pinned image on the monitoring
# project's network, so its metrics reach VictoriaMetrics and the web dashboard
# report lands in $(STATE)/reports/. RATE and DURATION override the scenario's
# defaults; the volume variables only change `seed-content`. The container runs
# as this user because accounts.json is mode 0600.
load:
	@test -n "$(SCENARIO)" || \
		{ echo "usage: make profiling-load SCENARIO=<name> [RATE=<iterations/s>] [DURATION=<e.g. 5m>]"; \
		echo "scenarios: $$(ls k6/scenarios | sed 's/\.ts$$//' | tr '\n' ' ')"; exit 1; }
	@test -f k6/scenarios/$(SCENARIO).ts || \
		{ echo "no scenario $(SCENARIO); scenarios: $$(ls k6/scenarios | sed 's/\.ts$$//' | tr '\n' ' ')"; exit 1; }
	@test -f $(STATE)/accounts.json || \
		{ echo "no $(STATE)/accounts.json; run make profiling-seed first"; exit 1; }
	@docker compose --file monitoring.json --project-name $(MONITORING_PROJECT) \
		ps --status running --services | grep -qx victoriametrics || \
		{ echo "the monitoring project is not running; run make profiling first"; exit 1; }
	@set -eu; \
	case "$(SCENARIO)" in timeline) post=0.10; follow=0.05;; mixed) post=0.06; follow=0.03;; *) post=0; follow=0;; esac; \
	dur="$(if $(DURATION),$(DURATION),10m)"; rate="$(if $(RATE),$(RATE),50)"; \
	users=$$(grep -o '"handle"' $(STATE)/accounts.json | wc -l | tr -d ' '); \
	secs=$$(printf '%s' "$$dur" | awk '{ n = $$0 + 0; u = $$0; sub(/^[0-9]+/, "", u); \
		m = (u == "ms") ? 0.001 : (u == "m") ? 60 : (u == "h") ? 3600 : 1; print n * m }'); \
	if test "$$users" -gt 0; then \
		awk -v rate="$$rate" -v secs="$$secs" -v users="$$users" -v post="$$post" -v follow="$$follow" 'BEGIN { \
			p = rate * secs * post / users; f = rate * secs * follow / users; \
			if (p > 100) printf "warning: about %.0f posts per Hub user in this run; the rolling 24-hour limit is 100 (PST-POS-003), so creates will answer 429\n", p; \
			if (f > 200) printf "warning: about %.0f follows per Hub user in this run; the rolling 24-hour limit is 200 (PST-FOL-004), so follows will answer 429\n", f }'; \
	fi
	@install -d $(STATE)/reports
	PROFILING_UID=$$(id -u) PROFILING_GID=$$(id -g) \
	K6_WEB_DASHBOARD_EXPORT=/state/reports/$(SCENARIO)-$$(date -u +%Y%m%dT%H%M%SZ).html \
	docker compose --file monitoring.json --project-name $(MONITORING_PROJECT) \
		--profile k6 run --rm -T k6 run --out experimental-prometheus-rw \
		/scripts/scenarios/$(SCENARIO).ts

# Names secret files rather than printing their contents.
info:
	@test -n "$(GLOBAL_IP)" || { echo "no profiling environment rendered yet; run make profiling GLOBAL_IP=<ip> SGP_IP=<ip> DEU_IP=<ip>"; exit 1; }
	@printf '\n%s\n' 'APIs (plain HTTP)'
	@$(foreach t,$(TENANTS),printf '  %-5s hub  http://%s/api/hub/\n        orgs http://%s/api/orgs/\n        admin portal http://%s:8081  media http://%s:8082\n' \
		$(t) $(IP_$(t)) $(IP_$(t)) $(IP_$(t)) $(IP_$(t));)
	@printf '  global coordinator https://%s:8080 (mutual TLS)\n' $(GLOBAL_IP)
	@printf '\n%s\n' 'Monitoring (on this machine)'
	@printf '  Grafana         http://127.0.0.1:28090\n  VictoriaMetrics http://127.0.0.1:28428\n'
	@printf '\n%s\n' 'Credentials'
	@$(foreach t,$(TENANTS),printf '  Admin portal %-3s admin@%s.test, password in $(CURDIR)/$(SECRETS)/admin_password\n' $(t) $(t);)
	@printf '  Seeded users share the password in $(CURDIR)/$(SECRETS)/profiling_user_password\n'
	@printf '  Seeded sessions: $(CURDIR)/$(STATE)/accounts.json (after make profiling-seed)\n'
	@printf '\n%s\n' 'Hosts'
	@$(foreach h,$(HOSTS),printf '  %-7s ssh %s@%s, files in ~/%s\n' $(h) $(PROFILING_SSH_USER) $(IP_$(h)) $(PROFILING_REMOTE_DIR);)

# Removes the profiling projects, their volumes, and the copied files from the
# three hosts, then the monitoring project and its volume. The local secrets
# and rendered files stay until the next deploy replaces them.
clean:
	$(require_hosts)
	@set -eu; \
	for h in $(HOSTS); do \
		case $$h in global) ip=$(GLOBAL_IP);; sgp) ip=$(SGP_IP);; deu) ip=$(DEU_IP);; esac; \
		echo "==> clean $$h ($$ip)"; \
		$(ssh) "$(PROFILING_SSH_USER)@$$ip" "if test -f $(PROFILING_REMOTE_DIR)/compose.json; then cd $(PROFILING_REMOTE_DIR) && $(dc) down --volumes --remove-orphans; fi; rm -rf $(PROFILING_REMOTE_DIR)"; \
	done
	@install -d -m 700 $(STATE)
	@test -f $(STATE)/scrape.yml || : > $(STATE)/scrape.yml
	docker compose --file monitoring.json --project-name $(MONITORING_PROJECT) \
		down --volumes --remove-orphans
