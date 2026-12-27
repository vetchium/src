package countrytable

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/vetchium/src/typespec/common"
)

const checkedIn = "../../../config/ci/country-table.json"

func testTable(t *testing.T) *Table {
	t.Helper()
	table, err := Load(checkedIn)
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func country(t *testing.T, table *Table, code common.CountryCode) *Country {
	t.Helper()
	for i := range table.Countries {
		if table.Countries[i].Country == code {
			return &table.Countries[i]
		}
	}
	t.Fatalf("no country %s", code)
	return nil
}

func TestValidation(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*Table){
		"no tenants":      func(c *Table) { c.Tenants = nil },
		"unknown default": func(c *Table) { c.DefaultTenant = "missing" },
		"bad tenant id":   func(c *Table) { c.Tenants[0].TenantID = "Deu" },
		"hyphen in tenant id": func(c *Table) {
			c.Tenants[1].TenantID = "us-east"
		},
		"short tenant id":        func(c *Table) { c.Tenants[1].TenantID = "us" },
		"duplicate tenant":       func(c *Table) { c.Tenants[1].TenantID = c.Tenants[0].TenantID },
		"bad hosting country":    func(c *Table) { c.Tenants[0].HostingCountry = "ZZ" },
		"bad location":           func(c *Table) { c.Tenants[0].Location = "US East" },
		"empty location":         func(c *Table) { c.Tenants[0].Location = "" },
		"duplicate location":     func(c *Table) { c.Tenants[1].Location = c.Tenants[0].Location },
		"bad country":            func(c *Table) { c.Countries[0].Country = "ZZ" },
		"duplicate country":      func(c *Table) { c.Countries = append(c.Countries, c.Countries[0]) },
		"missing country":        func(c *Table) { c.Countries = c.Countries[1:] },
		"country without tenant": func(c *Table) { c.Countries[0].Tenants = nil },
		"unknown country tenant": func(c *Table) { c.Countries[0].Tenants = []string{"missing"} },
		"repeated country tenant": func(c *Table) {
			c.Countries[0].Tenants = []string{"sgp", "sgp"}
		},
	} {
		c := testTable(t)
		change(c)
		if c.Validate() == nil {
			t.Errorf("%s: invalid table accepted", name)
		}
	}
}

func TestLookups(t *testing.T) {
	t.Parallel()
	table := testTable(t)
	if got := table.CountryTenants("CA"); !slices.Equal(got, []string{"usa1", "sgp"}) {
		t.Fatalf("CountryTenants(CA) = %v", got)
	}
	if table.CountryTenants("ZZ") != nil {
		t.Fatal("unknown country has tenants")
	}
	if !table.Holds("sgp", "CA") || table.Holds("deu", "CA") ||
		table.Holds("unknown", "CA") {
		t.Fatal("Holds does not follow the countries")
	}
	if tenant, ok := table.At("CA", "singapore"); !ok || tenant.TenantID != "sgp" {
		t.Fatalf("At(CA, singapore) = %+v, %v", tenant, ok)
	}
	if _, ok := table.At("CA", "germany"); ok {
		t.Fatal("At found a tenant that does not hold the country")
	}
	if tenant, ok := table.Tenant("usa1"); !ok || tenant.Location != "us-east" {
		t.Fatalf("Tenant(usa1) = %+v, %v", tenant, ok)
	}
	if _, ok := table.Tenant("absent"); ok {
		t.Fatal("Tenant found an absent tenant")
	}
}

func TestSignupFlags(t *testing.T) {
	t.Parallel()
	table := testTable(t)
	country(t, table, "DE").Tenants = []string{"deu"}
	if table.HubSignupEnabled("deu") || !table.HubSignupEnabled("sgp") ||
		table.HubSignupEnabled("unknown") {
		t.Fatal("HubSignupEnabled does not follow the flag")
	}
	if table.AllowsHubSignup("deu", "DE") || table.AllowsHubSignup("sgp", "DE") ||
		!table.AllowsHubSignup("sgp", "SG") {
		t.Fatal("AllowsHubSignup does not need both the flag and the country")
	}
	table.Tenants[1].OrgSignupEnabled = false
	if !table.OrgSignupEnabled("deu") || table.OrgSignupEnabled("ind1") ||
		table.OrgSignupEnabled("unknown") {
		t.Fatal("OrgSignupEnabled does not follow the flag")
	}
}

// Portal URLs belong to the portals' tables; a backend table naming one must
// fail to load rather than silently carry stale hosts.
func TestLoadRejectsUnknownMembers(t *testing.T) {
	t.Parallel()
	for _, member := range []string{"apiOrigin", "hubURL"} {
		data, err := json.Marshal(testTable(t))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "country-table.json")
		contents := fmt.Sprintf(`{%q:"https://sgp.example.com",%s`, member, data[1:])
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("table with %s loaded", member)
		}
	}
}

func TestTenantIDsKeepsTableOrder(t *testing.T) {
	t.Parallel()
	table := testTable(t)
	table.Tenants[0], table.Tenants[1] = table.Tenants[1], table.Tenants[0]
	got := table.TenantIDs()
	if len(got) != len(table.Tenants) || got[0] != "ind1" || got[1] != "deu" {
		t.Fatalf("TenantIDs() = %v", got)
	}
}
