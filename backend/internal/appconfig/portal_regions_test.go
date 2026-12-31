package appconfig_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"backend/internal/appconfig"
	"backend/internal/countrytable"
	"backend/internal/email"

	"github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/orgs"
)

// portalTable is the country table plus each tenant's API origin.
type portalTable struct {
	DefaultTenant string `json:"defaultTenant"`
	Tenants       []struct {
		countrytable.Tenant
		APIOrigin string `json:"apiOrigin"`
	} `json:"tenants"`
	Countries []countrytable.Country `json:"countries"`
}

type hubRegionTable struct {
	Regions []struct {
		TenantID    string   `json:"tenantId"`
		MediaOrigin string   `json:"mediaOrigin"`
		HubPlans    []string `json:"hubPlans"`
	} `json:"regions"`
}

type orgRegionTable struct {
	DNSOverHTTPS string `json:"dnsOverHTTPS"`
	Regions      []struct {
		TenantID               string   `json:"tenantId"`
		AllowSpecialUseDomains bool     `json:"allowSpecialUseDomains"`
		MediaOrigin            string   `json:"mediaOrigin"`
		OrgPlans               []string `json:"orgPlans"`
	} `json:"regions"`
}

// TestPortalRegionTablesMatchCheckedInConfiguration keeps the region tables
// compiled into the global Hub and Orgs portals equal to each environment's
// tenant configs and country table. The portals are static files
// with no server to compare them against at startup, so this repository test
// is what catches drift before a build is published.
func TestPortalRegionTablesMatchCheckedInConfiguration(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	for _, env := range []struct {
		name        string
		configGlob  string
		tablePath   string
		traefikPath func(tenant string) string
	}{
		{
			"dev",
			filepath.Join(root, "config", "*.json"),
			filepath.Join(root, "config", "country-table.json"),
			func(tenant string) string {
				return filepath.Join(root, "traefik", tenant+".json")
			},
		},
		{
			"ci",
			filepath.Join(root, "config", "ci", "*.json"),
			filepath.Join(root, "config", "ci", "country-table.json"),
			func(tenant string) string {
				return filepath.Join(root, "traefik", tenant+".json")
			},
		},
		{
			"staging",
			filepath.Join(root, "deploy", "staging", "*", "config.json"),
			filepath.Join(root, "deploy", "staging", "country-table.json"),
			func(tenant string) string {
				return filepath.Join(root, "deploy", "staging", tenant, "traefik.json")
			},
		},
		{
			"production",
			filepath.Join(root, "deploy", "production", "*", "config.json"),
			filepath.Join(root, "deploy", "production", "country-table.json"),
			func(tenant string) string {
				return filepath.Join(root, "deploy", "production", tenant, "traefik.json")
			},
		},
		{
			// Profiling builds no portal, so it has no portal tables.
			"profiling",
			filepath.Join(root, "deploy", "profiling", "*", "config.json"),
			filepath.Join(root, "deploy", "profiling", "country-table.json"),
			nil,
		},
	} {
		t.Run(env.name, func(t *testing.T) {
			public := env.name == "staging" || env.name == "production"
			var configs map[string]appconfig.Config
			var wantTenants []string
			if env.traefikPath != nil {
				configs = tenantConfigs(t, env.configGlob)
				wantTenants = slices.Sorted(maps.Keys(configs))
			} else {
				wantTenants = templateTenants(t, env.configGlob)
			}
			table, err := countrytable.Load(env.tablePath)
			if err != nil {
				t.Fatal(err)
			}
			tableTenants := make([]string, 0, len(table.Tenants))
			for _, tenant := range table.Tenants {
				tableTenants = append(tableTenants, tenant.TenantID)
				for _, locale := range emailLocales() {
					if _, ok := email.LocationName(locale, tenant.Location); !ok {
						t.Errorf("location %q has no %s email name", tenant.Location, locale)
					}
				}
			}
			slices.Sort(tableTenants)
			if !slices.Equal(tableTenants, wantTenants) {
				t.Fatalf(
					"table tenants = %v, want config tenants %v",
					tableTenants, wantTenants,
				)
			}
			if env.traefikPath == nil {
				return
			}

			var portal portalTable
			decodeStrict(t, filepath.Join(
				root, "portal-ui", "src", "regions", env.name+".json",
			), &portal)
			var hub hubRegionTable
			decodeStrict(t, filepath.Join(
				root, "hub-ui", "src", "app", "regions", env.name+".json",
			), &hub)

			var org orgRegionTable
			decodeStrict(t, filepath.Join(
				root, "orgs-ui", "src", "app", "regions", env.name+".json",
			), &org)

			if portal.DefaultTenant != table.DefaultTenant {
				t.Errorf(
					"defaultTenant = %q, want %q",
					portal.DefaultTenant, table.DefaultTenant,
				)
			}
			if !reflect.DeepEqual(portal.Countries, table.Countries) {
				t.Errorf("portal countries differ from %s", env.tablePath)
			}

			portalTenants := make([]countrytable.Tenant, 0, len(portal.Tenants))
			apiOrigins := make(map[string]bool)
			for _, got := range portal.Tenants {
				portalTenants = append(portalTenants, got.Tenant)
				if !isAPIOrigin(got.APIOrigin, public) ||
					apiOrigins[got.APIOrigin] {
					t.Errorf(
						"portal tenant %q apiOrigin %q must be a unique origin, HTTPS in staging and production",
						got.TenantID, got.APIOrigin,
					)
				}
				apiOrigins[got.APIOrigin] = true
				if cfg, ok := configs[got.TenantID]; ok {
					checkRegionalIngress(
						t, env.traefikPath(got.TenantID), got.APIOrigin, cfg,
					)
				}
			}
			if !slices.Equal(portalTenants, table.Tenants) {
				t.Errorf(
					"portal tenants = %+v, want %+v",
					portalTenants, table.Tenants,
				)
			}

			hubTenants := make([]string, 0, len(hub.Regions))
			for _, got := range hub.Regions {
				hubTenants = append(hubTenants, got.TenantID)
				cfg, ok := configs[got.TenantID]
				if !ok {
					continue
				}
				wantPlans := make([]string, len(cfg.HubAPIServer.OfferedPlans))
				for i, plan := range cfg.HubAPIServer.OfferedPlans {
					wantPlans[i] = string(plan)
				}
				if !slices.Equal(got.HubPlans, wantPlans) {
					t.Errorf(
						"hub region %q hubPlans = %v, want offeredPlans %v",
						got.TenantID, got.HubPlans, wantPlans,
					)
				}
				if got.MediaOrigin != cfg.ObjectStorage.MediaBaseURL {
					t.Errorf(
						"hub region %q mediaOrigin = %q, want mediaBaseURL %q",
						got.TenantID, got.MediaOrigin,
						cfg.ObjectStorage.MediaBaseURL,
					)
				}
			}
			orgTenants := make([]string, 0, len(org.Regions))
			for _, got := range org.Regions {
				orgTenants = append(orgTenants, got.TenantID)
				cfg, ok := configs[got.TenantID]
				if !ok {
					continue
				}
				wantPlans := make([]string, len(cfg.OrgBilling.OfferedPlans))
				for i, plan := range cfg.OrgBilling.OfferedPlans {
					wantPlans[i] = string(plan)
				}
				if got.MediaOrigin != cfg.ObjectStorage.MediaBaseURL {
					t.Errorf(
						"org region %q mediaOrigin = %q, want mediaBaseURL %q",
						got.TenantID, got.MediaOrigin,
						cfg.ObjectStorage.MediaBaseURL,
					)
				}
				if !slices.Equal(got.OrgPlans, wantPlans) {
					t.Errorf(
						"org region %q orgPlans = %v, want offeredPlans %v",
						got.TenantID, got.OrgPlans, wantPlans,
					)
				}
				if got.AllowSpecialUseDomains !=
					cfg.OrgsAPIServer.AllowSpecialUseDomains {
					t.Errorf(
						"org region %q allowSpecialUseDomains = %t, want %t",
						got.TenantID, got.AllowSpecialUseDomains,
						cfg.OrgsAPIServer.AllowSpecialUseDomains,
					)
				}
			}
			// A public environment must not hand the domain being proven to
			// a resolver over plain HTTP.
			if public &&
				!strings.HasPrefix(org.DNSOverHTTPS, "https://") {
				t.Errorf(
					"orgs dnsOverHTTPS = %q, want an HTTPS URL",
					org.DNSOverHTTPS,
				)
			}
			slices.Sort(orgTenants)
			if !slices.Equal(orgTenants, wantTenants) {
				t.Errorf(
					"org regions = %v, want config tenants %v",
					orgTenants, wantTenants,
				)
			}

			slices.Sort(hubTenants)
			if !slices.Equal(hubTenants, wantTenants) {
				t.Errorf(
					"hub regions = %v, want config tenants %v",
					hubTenants, wantTenants,
				)
			}
		})
	}
}

// templateTenants reads only the tenant ids: profiling's configs hold
// placeholders that its Makefile fills in, so they do not load as they are.
func templateTenants(t *testing.T, glob string) []string {
	t.Helper()
	paths, err := filepath.Glob(glob)
	if err != nil {
		t.Fatal(err)
	}
	var tenants []string
	for _, path := range paths {
		if filepath.Base(filepath.Dir(path)) == "global-coordinator" {
			continue
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			TenantID string `json:"tenantId"`
		}
		if err := json.Unmarshal(contents, &cfg); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		tenants = append(tenants, cfg.TenantID)
	}
	slices.Sort(tenants)
	return tenants
}

// tenantConfigs loads every tenant config matched by glob, keyed by tenant.
// The coordinator and country table files share the directories but are not
// tenant configs.
func tenantConfigs(t *testing.T, glob string) map[string]appconfig.Config {
	t.Helper()
	paths, err := filepath.Glob(glob)
	if err != nil {
		t.Fatal(err)
	}
	configs := make(map[string]appconfig.Config)
	for _, path := range paths {
		switch {
		case filepath.Base(path) == "global-coordinator.json",
			filepath.Base(path) == "country-table.json",
			filepath.Base(filepath.Dir(path)) == "global-coordinator":
			continue
		}
		cfg, err := appconfig.LoadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := configs[cfg.TenantID]; ok {
			t.Fatalf("%s: duplicate tenant %q", path, cfg.TenantID)
		}
		configs[cfg.TenantID] = cfg
	}
	if len(configs) == 0 {
		t.Fatalf("%s matched no tenant configs", glob)
	}
	return configs
}

func decodeStrict(t *testing.T, path string, value any) {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(contents))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func emailLocales() []string {
	var locales []string
	for _, locale := range hub.FrontendLocales() {
		locales = append(locales, string(locale))
	}
	for _, locale := range orgs.FrontendLocales() {
		locales = append(locales, string(locale))
	}
	return locales
}

func isAPIOrigin(value string, requireHTTPS bool) bool {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" || u.User != nil ||
		value != u.Scheme+"://"+u.Host {
		return false
	}
	if requireHTTPS {
		return u.Scheme == "https"
	}
	return u.Scheme == "https" || u.Scheme == "http"
}

var traefikHost = regexp.MustCompile("Host\\(`([^`]+)`\\)")

// checkRegionalIngress ties a region's table entry to the ingress that serves
// it: the API routers answer exactly the table's API host, and each CORS
// policy allows exactly the portal origin the region's emailed links use. A
// swapped or mistyped origin would otherwise send a portal's credentials to
// the wrong region, and only the environment's own table would notice.
func checkRegionalIngress(
	t *testing.T, path, apiOrigin string, cfg appconfig.Config,
) {
	t.Helper()
	var ingress struct {
		HTTP struct {
			Routers map[string]struct {
				Rule        string   `json:"rule"`
				Middlewares []string `json:"middlewares"`
			} `json:"routers"`
			Middlewares map[string]struct {
				Headers struct {
					AllowOrigins []string `json:"accessControlAllowOriginList"`
				} `json:"headers"`
			} `json:"middlewares"`
		} `json:"http"`
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(contents, &ingress); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	u, err := url.Parse(apiOrigin)
	if err != nil {
		t.Fatal(err)
	}
	for _, api := range []struct{ router, portal string }{
		{"api-hub", cfg.HubAPIServer.PublicBaseURL},
		{"api-orgs", cfg.OrgsAPIServer.PublicBaseURL},
	} {
		router, ok := ingress.HTTP.Routers[api.router]
		if !ok {
			t.Errorf("%s: router %q missing", path, api.router)
			continue
		}
		match := traefikHost.FindStringSubmatch(router.Rule)
		if match == nil || match[1] != u.Host {
			t.Errorf(
				"%s: router %q rule %q, want host %q (apiOrigin)",
				path, api.router, router.Rule, u.Host,
			)
		}
		if len(router.Middlewares) != 1 {
			t.Errorf(
				"%s: router %q middlewares = %v, want one CORS policy",
				path, api.router, router.Middlewares,
			)
			continue
		}
		origins := ingress.HTTP.Middlewares[router.Middlewares[0]].Headers.AllowOrigins
		if !slices.Equal(origins, []string{api.portal}) {
			t.Errorf(
				"%s: router %q allows origins %v, want [%s] (publicBaseURL)",
				path, api.router, origins, api.portal,
			)
		}
	}
}
