// Package countrytable loads the table that says which tenants hold the data
// of each country.
package countrytable

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
)

// Tenant is one installation. The global portals carry the same facts in their
// compiled-in tables, kept equal by a repository test.
type Tenant struct {
	TenantID       string             `json:"tenantId"`
	Location       string             `json:"location"`
	HostingCountry common.CountryCode `json:"hostingCountry"`
	// The signup flags are advisory: each tenant's own signup setting decides
	// admission, and its APIs refuse to start when the two disagree.
	HubSignupEnabled bool `json:"hubSignupEnabled"`
	OrgSignupEnabled bool `json:"orgSignupEnabled"`
}

// Country lists the tenants that hold a data country, the preferred one first.
type Country struct {
	Country common.CountryCode `json:"country"`
	Tenants []string           `json:"tenants"`
}

type Table struct {
	DefaultTenant string    `json:"defaultTenant"`
	Tenants       []Tenant  `json:"tenants"`
	Countries     []Country `json:"countries"`
}

var locationPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

func Load(path string) (*Table, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read country table: %w", err)
	}
	var t Table
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&t); err != nil {
		return nil, fmt.Errorf("decode country table: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return nil, fmt.Errorf("country table has trailing data")
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	return &t, nil
}

func (t *Table) Validate() error {
	if len(t.Tenants) == 0 {
		return fmt.Errorf("country table requires tenants")
	}
	tenants := map[string]bool{}
	locations := map[string]bool{}
	for _, tenant := range t.Tenants {
		// The databases refuse any other form of a tenant id.
		if !directoryspec.IsTenantID(directoryspec.TenantID(tenant.TenantID)) ||
			tenants[tenant.TenantID] ||
			!common.IsCountryCode(tenant.HostingCountry) {
			return fmt.Errorf("invalid or duplicate tenant %q", tenant.TenantID)
		}
		tenants[tenant.TenantID] = true
		if !locationPattern.MatchString(tenant.Location) || locations[tenant.Location] {
			return fmt.Errorf("invalid or duplicate location %q", tenant.Location)
		}
		locations[tenant.Location] = true
	}
	if !tenants[t.DefaultTenant] {
		return fmt.Errorf("unknown default tenant %q", t.DefaultTenant)
	}
	countries := map[common.CountryCode]bool{}
	for _, c := range t.Countries {
		if !common.IsCountryCode(c.Country) || countries[c.Country] {
			return fmt.Errorf("invalid or duplicate country %q", c.Country)
		}
		countries[c.Country] = true
		if len(c.Tenants) == 0 {
			return fmt.Errorf("country %q has no tenant", c.Country)
		}
		for i, id := range c.Tenants {
			if !tenants[id] || slices.Contains(c.Tenants[:i], id) {
				return fmt.Errorf("country %q has unknown or repeated tenant %q", c.Country, id)
			}
		}
	}
	for first := 'A'; first <= 'Z'; first++ {
		for second := 'A'; second <= 'Z'; second++ {
			code := common.CountryCode([]rune{first, second})
			if common.IsCountryCode(code) && !countries[code] {
				return fmt.Errorf("country %q is missing", code)
			}
		}
	}
	return nil
}

// Tenant returns a tenant's entry. Naming where a Hub account is serves only
// callers that have proven control of its mailbox.
func (t *Table) Tenant(id string) (Tenant, bool) {
	for _, tenant := range t.Tenants {
		if tenant.TenantID == id {
			return tenant, true
		}
	}
	return Tenant{}, false
}

// At returns the tenant of a country at a location.
func (t *Table) At(country common.CountryCode, location string) (Tenant, bool) {
	for _, id := range t.CountryTenants(country) {
		if tenant, ok := t.Tenant(id); ok && tenant.Location == location {
			return tenant, true
		}
	}
	return Tenant{}, false
}

// CountryTenants lists the tenants that hold a country, the preferred first.
func (t *Table) CountryTenants(country common.CountryCode) []string {
	for _, c := range t.Countries {
		if c.Country == country {
			return c.Tenants
		}
	}
	return nil
}

// Holds reports whether the table gives the country to the tenant.
func (t *Table) Holds(tenant string, country common.CountryCode) bool {
	return slices.Contains(t.CountryTenants(country), tenant)
}

func (t *Table) AllowsHubSignup(tenant string, country common.CountryCode) bool {
	return t.HubSignupEnabled(tenant) && t.Holds(tenant, country)
}

// HubSignupEnabled ignores countries: hub-api compares it at startup with its
// own signup setting.
func (t *Table) HubSignupEnabled(tenant string) bool {
	entry, _ := t.Tenant(tenant)
	return entry.HubSignupEnabled
}

func (t *Table) OrgSignupEnabled(tenant string) bool {
	entry, _ := t.Tenant(tenant)
	return entry.OrgSignupEnabled
}

// TenantIDs lists every tenant on the mesh, in table order. Fan-out reads ask
// these tenants, whether or not they accept signups.
func (t *Table) TenantIDs() []directoryspec.TenantID {
	ids := make([]directoryspec.TenantID, len(t.Tenants))
	for index, tenant := range t.Tenants {
		ids[index] = directoryspec.TenantID(tenant.TenantID)
	}
	return ids
}

// Location is the name that links and emails give a tenant, and empty for a
// tenant that the table does not have.
func (t *Table) Location(tenant string) string {
	entry, _ := t.Tenant(tenant)
	return entry.Location
}
