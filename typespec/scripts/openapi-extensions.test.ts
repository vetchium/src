import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { myInterviewStateValues } from "../hub/applications/applications.ts";
import { planRank, plans } from "../hub/subscriptions/plans.ts";
import {
  applicationActorKindValues,
  applicationHistoryActionValues,
  applicationStateValues,
  assessmentOutcomeValues,
  checkOutcomeValues,
  consentStateValues,
  interviewModeValues,
  interviewRecommendationValues,
  interviewResponseValues,
  interviewStateValues,
  offerStatusValues,
  pendingApplicantActionValues,
  stageStatusValues,
  workPerformerValues,
} from "../orgs/applications/applications.ts";
import {
  impliedPermissions,
  orgPermissions,
} from "../orgs/authorization/types.ts";
import { checkTypeValues, stageKindValues } from "../orgs/hiring/vocabulary.ts";
import { capabilityValues } from "../orgs/marketplace/capabilities.ts";
import {
  entitlements,
  planRank as orgPlanRank,
  plans as orgPlans,
} from "../orgs/subscriptions/plans.ts";

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");

test("the compiled OpenAPI document carries the Hub plan extensions", async () => {
  const document = JSON.parse(
    await readFile(
      path.join(root, "tsp-output", "schema", "openapi.json"),
      "utf8",
    ),
  );
  const schema = document.components.schemas["Hub.HubPlanOID"];
  assert.ok(schema, "components.schemas['Hub.HubPlanOID'] is missing");
  assert.deepEqual(schema["x-vetchium-known-values"], plans);
  const wantRanks: Record<string, number> = {};
  for (const plan of plans) wantRanks[plan] = planRank(plan);
  assert.deepEqual(schema["x-vetchium-plan-ranks"], wantRanks);
});

async function orgSchema(name: string) {
  const document = JSON.parse(
    await readFile(
      path.join(root, "tsp-output", "schema", "openapi.json"),
      "utf8",
    ),
  );
  const schema = document.components.schemas[`Orgs.${name}`];
  assert.ok(schema, `components.schemas['Orgs.${name}'] is missing`);
  return schema;
}

test("the compiled OpenAPI document carries the Org plan extensions", async () => {
  const schema = await orgSchema("OrgPlanOID");
  assert.deepEqual(schema["x-vetchium-known-values"], orgPlans);
  const wantRanks: Record<string, number> = {};
  const wantEntitlements: Record<string, unknown> = {};
  for (const plan of orgPlans) {
    wantRanks[plan] = orgPlanRank(plan);
    const held = entitlements[plan];
    wantEntitlements[plan] = {
      max_users: held.maxUsers,
      openings_per_year: held.openingsPerYear,
      allows_logo: held.allowsLogo,
      includes_ticket_support: held.includesTicketSupport,
      allows_ai: held.allowsAI,
      ai_credits_per_month: held.aiCreditsPerMonth,
      allows_listings: held.allowsListings,
    };
  }
  assert.deepEqual(schema["x-vetchium-plan-ranks"], wantRanks);
  assert.deepEqual(schema["x-vetchium-plan-entitlements"], wantEntitlements);
});

test("the compiled OpenAPI document carries the Org permission extensions", async () => {
  const schema = await orgSchema("OrgPermissionID");
  assert.deepEqual(
    [...schema["x-vetchium-known-values"]].sort(),
    [...orgPermissions].sort(),
  );
  const wantImplications: Record<string, string[]> = {};
  for (const permission of orgPermissions) {
    const implied = impliedPermissions(permission);
    if (implied.length > 0) wantImplications[permission] = [...implied];
  }
  assert.deepEqual(
    schema["x-vetchium-permission-implications"],
    wantImplications,
  );
});

async function namespacedSchema(name: string) {
  const document = JSON.parse(
    await readFile(
      path.join(root, "tsp-output", "schema", "openapi.json"),
      "utf8",
    ),
  );
  const schema = document.components.schemas[name];
  assert.ok(schema, `components.schemas['${name}'] is missing`);
  return schema;
}

test("the compiled OpenAPI document carries the hiring vocabularies", async () => {
  assert.deepEqual(
    (await namespacedSchema("Orgs.Hiring.StageKind"))[
      "x-vetchium-known-values"
    ],
    stageKindValues,
  );
  assert.deepEqual(
    (await namespacedSchema("Orgs.Hiring.CheckType"))[
      "x-vetchium-known-values"
    ],
    checkTypeValues,
  );
});

test("the compiled OpenAPI document carries the application vocabularies", async () => {
  const expected = {
    ApplicationState: applicationStateValues,
    StageStatus: stageStatusValues,
    ApplicationHistoryAction: applicationHistoryActionValues,
    ApplicationActorKind: applicationActorKindValues,
    OfferStatus: offerStatusValues,
    InterviewMode: interviewModeValues,
    InterviewState: interviewStateValues,
    InterviewResponse: interviewResponseValues,
    InterviewRecommendation: interviewRecommendationValues,
    PendingApplicantAction: pendingApplicantActionValues,
    AssessmentOutcome: assessmentOutcomeValues,
    CheckOutcome: checkOutcomeValues,
    ConsentState: consentStateValues,
    WorkPerformer: workPerformerValues,
  };
  for (const [name, values] of Object.entries(expected)) {
    assert.deepEqual(
      (await namespacedSchema(`Orgs.Applications.${name}`))[
        "x-vetchium-known-values"
      ],
      values,
      name,
    );
  }
});

test("the compiled OpenAPI document carries the Hub interview states", async () => {
  assert.deepEqual(
    (await namespacedSchema("Hub.Applications.MyInterviewState"))[
      "x-vetchium-known-values"
    ],
    myInterviewStateValues,
  );
});

// Names every property that an operation's parameters, request, or responses,
// problems included, can carry, with the schemas it refers to.
function memberNames(
  document: { components: { schemas: Record<string, unknown> } },
  operation: unknown,
): Set<string> {
  const names = new Set<string>();
  const seen = new Set<string>();
  const walk = (node: unknown) => {
    if (typeof node !== "object" || node === null) return;
    for (const [key, value] of Object.entries(node)) {
      if (key === "$ref" && typeof value === "string" && !seen.has(value)) {
        seen.add(value);
        walk(document.components.schemas[value.split("/").at(-1) ?? ""]);
      }
      if (key === "properties" && typeof value === "object" && value !== null) {
        for (const name of Object.keys(value)) names.add(name);
      }
      walk(value);
    }
  };
  walk(operation);
  return names;
}

// CS-GEN-004: users see the data country and the location, never a number.
test("no Hub, Orgs, or Admin operation carries a country_shard", async () => {
  const document = JSON.parse(
    await readFile(
      path.join(root, "tsp-output", "schema", "openapi.json"),
      "utf8",
    ),
  );
  const found: string[] = [];
  let browser = 0;
  let tenantToTenant = 0;
  for (const [route, operations] of Object.entries(document.paths)) {
    for (const [method, operation] of Object.entries(operations as object)) {
      const numbered = [...memberNames(document, operation)].filter((name) =>
        name.includes("country_shard"),
      );
      if (/^\/api\/(hub|orgs|admin)\//.test(route)) {
        browser += 1;
        if (numbered.length > 0) {
          found.push(`${method} ${route}: ${numbered.join(", ")}`);
        }
      } else if (numbered.length > 0) {
        tenantToTenant += 1;
      }
    }
  }
  assert.deepEqual(found, []);
  // The walk reaches the operations and follows their references.
  assert.ok(browser > 200, `${browser} browser operations`);
  assert.ok(tenantToTenant > 0, "no operation between services has a number");
});

test("the compiled OpenAPI document carries the Capability vocabulary", async () => {
  const schema = await namespacedSchema("Orgs.Marketplace.Capability");
  assert.deepEqual(schema["x-vetchium-known-values"], capabilityValues);
  assert.deepEqual(schema["x-vetchium-capability-stage-kinds"], {
    interviewing: "interview",
    assessment: "assessment",
    background_check: "background_check",
  });
});
