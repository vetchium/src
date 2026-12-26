import assert from "node:assert/strict";
import test from "node:test";
import { countryCodeValues } from "typespec/common/countries";
import ci from "./regions/ci.json" with { type: "json" };
import dev from "./regions/dev.json" with { type: "json" };
import production from "./regions/production.json" with { type: "json" };
import staging from "./regions/staging.json" with { type: "json" };
import {
  type PortalEnvironment,
  parsePortalEnvironment,
  parseRegionTable,
} from "./regions.ts";

function validTable() {
  return {
    defaultTenant: "sgp",
    tenants: [
      {
        tenantId: "sgp",
        location: "singapore",
        hostingCountry: "SG",
        apiOrigin: "https://sgp.api.example.com",
        hubSignupEnabled: true,
        orgSignupEnabled: true,
      },
      {
        tenantId: "ind1",
        location: "india",
        hostingCountry: "IN",
        apiOrigin: "https://ind1.api.example.com",
        hubSignupEnabled: false,
        orgSignupEnabled: true,
      },
    ],
    countries: countryCodeValues.map((country) => ({
      country,
      tenants: country === "IN" ? ["ind1", "sgp"] : ["sgp"],
    })),
  };
}

test("every checked-in environment table is valid", () => {
  for (const [environment, table] of Object.entries({
    dev,
    ci,
    staging,
    production,
  })) {
    const name = parsePortalEnvironment(environment);
    assert.ok(parseRegionTable(table, name).tenants.length > 0);
  }
});

test("an unknown or unset environment fails", () => {
  for (const environment of [undefined, "", "local", "Production"]) {
    assert.throws(
      () => parsePortalEnvironment(environment),
      /VITE_VETCHIUM_ENVIRONMENT must be one of/,
    );
  }
});

test("a valid table parses into a new value", () => {
  const raw = validTable();
  const table = parseRegionTable(raw, "production");
  assert.deepEqual(table, raw);
  assert.notEqual(table.tenants, raw.tenants);
});

test("invalid tables are rejected", () => {
  const cases: [
    string,
    (table: ReturnType<typeof validTable>) => unknown,
    RegExp,
    PortalEnvironment?,
  ][] = [
    ["unknown member", (t) => ({ ...t, extra: 1 }), /extra is not a known/],
    ["empty tenants", (t) => ({ ...t, tenants: [] }), /non-empty array/],
    [
      "duplicate tenant",
      (t) => ({ ...t, tenants: [t.tenants[0], { ...t.tenants[0] }] }),
      /tenants\[1\]\.tenantId/,
    ],
    [
      "invalid tenant id",
      (t) => ({ ...t, tenants: [{ ...t.tenants[0], tenantId: "SGP" }] }),
      /tenants\[0\]\.tenantId/,
    ],
    [
      "invalid location",
      (t) => ({ ...t, tenants: [{ ...t.tenants[0], location: "US East" }] }),
      /tenants\[0\]\.location/,
    ],
    [
      "duplicate location",
      (t) => ({
        ...t,
        tenants: [t.tenants[0], { ...t.tenants[1], location: "singapore" }],
      }),
      /tenants\[1\]\.location/,
    ],
    [
      "HTTP API origin in production",
      (t) => ({
        ...t,
        tenants: [{ ...t.tenants[0], apiOrigin: "http://sgp.api.example.com" }],
      }),
      /apiOrigin/,
    ],
    [
      "HTTP API origin in staging",
      (t) => ({
        ...t,
        tenants: [{ ...t.tenants[0], apiOrigin: "http://sgp.api.example.com" }],
      }),
      /apiOrigin/,
      "staging",
    ],
    [
      "API origin with a path",
      (t) => ({
        ...t,
        tenants: [
          { ...t.tenants[0], apiOrigin: "http://sgp.api.example.com/api" },
        ],
      }),
      /apiOrigin/,
      "dev",
    ],
    [
      "missing flag",
      (t) => {
        const { hubSignupEnabled: _, ...tenant } = t.tenants[0] ?? {};
        return { ...t, tenants: [tenant] };
      },
      /tenants\[0\]\.hubSignupEnabled must be a boolean/,
    ],
    [
      "unknown default tenant",
      (t) => ({ ...t, defaultTenant: "deu" }),
      /defaultTenant/,
    ],
    [
      "missing country",
      (t) => ({ ...t, countries: t.countries.slice(1) }),
      /countries lacks/,
    ],
    [
      "duplicate country",
      (t) => ({ ...t, countries: [...t.countries, t.countries[0]] }),
      /country must be a unique/,
    ],
    [
      "invalid country",
      (t) => ({ ...t, countries: [{ country: "XX", tenants: ["sgp"] }] }),
      /countries\[0\]\.country/,
    ],
    [
      "country without a tenant",
      (t) => ({ ...t, countries: [{ country: "IN", tenants: [] }] }),
      /countries\[0\]\.tenants/,
    ],
    [
      "country with an unknown tenant",
      (t) => ({ ...t, countries: [{ country: "IN", tenants: ["deu"] }] }),
      /countries\[0\]\.tenants/,
    ],
    [
      "country with a repeated tenant",
      (t) => ({
        ...t,
        countries: [{ country: "IN", tenants: ["sgp", "sgp"] }],
      }),
      /countries\[0\]\.tenants/,
    ],
  ];
  for (const [name, mutate, message, environment] of cases) {
    assert.throws(
      () => parseRegionTable(mutate(validTable()), environment ?? "production"),
      message,
      name,
    );
  }
});
