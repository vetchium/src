# Tilt front end for the `make dev` stack.
#
# `tilt up` builds and runs the same docker-compose.json services that
# `make dev` brings up, with the same development secrets, and adds a UI and
# log stream per service. `make dev` recreates the stack from scratch on every
# invocation; Tilt keeps it running and rebuilds only what a change touches.
#
#   tilt up                     every tenant, rebuilding on source changes
#   tilt up -- --tenants sgp    one tenant plus the shared services
#   tilt up -- --manual         build once, then rebuild only on demand
#   tilt logs -f hub-api-sgp    follow one service outside the UI
#   tilt down                   stop the stack; database and object volumes survive
#
# `tilt down` leaves the volumes and the development secrets in place. Run
# `make clean` for the full teardown `make dev` performs before it starts.

COMPOSE_FILE = 'docker-compose.json'
ALL_TENANTS = ['sgp', 'usa1', 'deu', 'ind1']
# Admin is regional; Hub and Orgs are one global portal each.
REGIONAL_PORTALS = ['admin']

config.define_string_list('tenants',
                          usage='tenants to run; repeatable (default: all of %s)' % ALL_TENANTS)
config.define_bool('manual',
                   usage='start every service once, then rebuild only when triggered')
cfg = config.parse()

tenants = cfg.get('tenants') or ALL_TENANTS
unknown = [tenant for tenant in tenants if tenant not in ALL_TENANTS]
if unknown:
    fail('unknown tenants %s; docker-compose.json defines %s' % (unknown, ALL_TENANTS))

trigger = TRIGGER_MODE_MANUAL if cfg.get('manual') else TRIGGER_MODE_AUTO

# docker-compose.json mounts the development secrets from .dev-secrets. The
# Makefile owns both their creation and the guard that refuses to change a
# value an already initialized stack is using, so defer to it rather than
# duplicating the defaults here.
local('make dev-secrets', echo_off=True)
# The images generate their own sqlc output; this local copy, like the one
# `make dev` writes, is for editors and host-side Go commands.
local('make sqlc', echo_off=True)

# docker-compose.json names the project `vetchium`; Tilt would otherwise infer
# the project name from this directory and run a second, parallel stack that
# `make clean` and the plain `docker compose` commands would not see.
docker_compose(COMPOSE_FILE, project_name='vetchium')

# The published ports carry the same defaults docker-compose.json interpolates,
# so the links match whatever bind and port the environment selected.
edge_port = os.getenv('EDGE_PORT', '80')
edge_suffix = '' if edge_port == '80' else ':' + edge_port

def loopback_link(bind_env, port_env, port, path, name):
    bind = os.getenv(bind_env, '127.0.0.1')
    # A wildcard bind is an address to listen on, not one to open in a browser.
    host = '127.0.0.1' if bind == '0.0.0.0' else bind
    return link('http://%s:%s%s' % (host, os.getenv(port_env, port), path), name)

def portal_link(host):
    return link('http://%s%s/' % (host, edge_suffix), host)

# Every resource carries its tenant and its role as labels, so the UI can be
# sliced either way: one tenant's whole stack, or every tenant's hub-api.
enabled = ['edge', 'mailpit', 'dns-dev', 'doh-dev', 'ai-dev', 'global-db', 'global-migrate', 'global-coordinator',
           'global-country-shards-apply', 'global-country-shards-check',
           'hub-ui', 'orgs-ui', 'victoriametrics', 'grafana']
portal_links = []

for service, host in [('hub-ui', 'vetchium.localhost'), ('orgs-ui', 'orgs.vetchium.localhost')]:
    links = [portal_link(host)]
    dc_resource(service, labels=['shared', 'ui'], trigger_mode=trigger, links=links)
    portal_links.extend(links)

for tenant in tenants:
    roles = {
        'database': ['db-' + tenant, 'migrate-' + tenant, 'db-seed-' + tenant],
        'object-storage': ['seaweedfs-' + tenant],
        'fixtures': ['dev-seed-' + tenant],
        'api': ['admin-api-' + tenant, 'hub-api-' + tenant, 'orgs-api-' + tenant,
                'mesh-api-' + tenant, 'mcp-server-' + tenant],
        'workers': ['workers-' + tenant],
        'edge': ['traefik-' + tenant],
    }
    for role, services in roles.items():
        for service in services:
            dc_resource(service, labels=[tenant, role], trigger_mode=trigger)
            enabled.append(service)

    for portal in REGIONAL_PORTALS:
        service = '%s-ui-%s' % (portal, tenant)
        links = [portal_link('%s-ui.%s.localhost' % (portal, tenant))]
        dc_resource(service, labels=[tenant, 'ui'], trigger_mode=trigger, links=links)
        enabled.append(service)
        portal_links.extend(links)

dc_resource('edge', labels=['shared', 'edge'], trigger_mode=trigger,
            links=portal_links)
dc_resource('mailpit', labels=['shared'], trigger_mode=trigger,
            links=[loopback_link('MAILPIT_BIND', 'MAILPIT_PORT', '18025', '/', 'mailpit')])
# The development DNS server publishes only its record-management API, which
# needs an API key, so there is no page worth linking.
dc_resource('dns-dev', labels=['shared'], trigger_mode=trigger)
# The Orgs portal looks signup TXT records up through this DNS-over-HTTPS
# front, reached through the edge as doh.vetchium.localhost.
dc_resource('doh-dev', labels=['shared'], trigger_mode=trigger)
# Relays model calls to Docker Model Runner on this machine, which the internal
# tenant networks cannot reach.
dc_resource('ai-dev', labels=['shared'], trigger_mode=trigger)
dc_resource('global-db', labels=['shared', 'database'], trigger_mode=trigger)
dc_resource('global-migrate', labels=['shared', 'database'], trigger_mode=trigger)
dc_resource('global-coordinator', labels=['shared'], trigger_mode=trigger)
dc_resource('global-country-shards-apply', labels=['shared', 'database'], trigger_mode=trigger)
dc_resource('global-country-shards-check', labels=['shared', 'database'], trigger_mode=trigger)
# A tenant subset leaves the excluded tenants' targets down in VictoriaMetrics.
dc_resource('victoriametrics', labels=['shared', 'metrics'], trigger_mode=trigger,
            links=[loopback_link('VICTORIAMETRICS_BIND', 'VICTORIAMETRICS_PORT', '18428',
                                 '/vmui/', 'vmui')])
dc_resource('grafana', labels=['shared', 'metrics'], trigger_mode=trigger,
            links=[loopback_link('GRAFANA_BIND', 'GRAFANA_PORT', '18090', '/', 'grafana')])

# Tilt starts every service in the compose file unless told otherwise, so a
# tenant subset has to disable the rest explicitly. Tilt re-enables whatever
# the remaining resources depend on, which keeps every tenant's Traefik running
# because `edge` waits on all four; only the excluded tenants' databases, APIs,
# workers, and Admin portals stay down.
if len(tenants) != len(ALL_TENANTS):
    config.set_enabled_resources(enabled)

print('\n' + '\n'.join(['  ' + portal.url for portal in portal_links]) + '\n')
