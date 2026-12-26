import assert from "node:assert/strict";
import test from "node:test";
import ci from "@vetchium/portal-ui/regions/ci.json" with { type: "json" };
import dev from "@vetchium/portal-ui/regions/dev.json" with { type: "json" };
import production from "@vetchium/portal-ui/regions/production.json" with {
  type: "json",
};
import staging from "@vetchium/portal-ui/regions/staging.json" with {
  type: "json",
};
import { de } from "./locales/de.ts";
import { en } from "./locales/en.ts";
import { ta } from "./locales/ta.ts";

test("every location of every table has a name in every locale", () => {
  for (const table of [dev, ci, staging, production]) {
    for (const { location } of table.tenants) {
      for (const [locale, resource] of Object.entries({ de, en, ta })) {
        const names: Record<string, string> = resource.location;
        assert.ok(names[location], `${locale} lacks ${location}`);
      }
    }
  }
});
