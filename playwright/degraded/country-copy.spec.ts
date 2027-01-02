import { randomUUID } from "node:crypto";
import type { APIRequestContext } from "@playwright/test";
import type { StartTOTPEnrollmentResponse } from "typespec/hub/auth/totp";
import {
  cleanupHubSignupDomain,
  cleanupHubUsers,
  currentTOTP,
  seedHubSignupDomain,
  sqlLiteral,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { startService, stopService } from "../lib/ci-stack.ts";
import {
  brokenForeignKeys,
  ciRootSecret,
  copiedTOTPSecret,
  copyChecksums,
  copyFiles,
  copyHazards,
  copyLeftovers,
  copySQL,
  createCopyDatabase,
  filesOfCopy,
  ownedTables,
  type Portal,
  removeCopy,
  replicate,
  rowsOfOtherNumbers,
  sealKeysForNewTenant,
  sourceChecksums,
  sourceSQL,
  stopReplication,
  wrappingKey,
} from "../lib/country-copy.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { type Applicant, apply } from "../lib/hub-applicant.ts";
import { HubArticlesAPI } from "../lib/hub-articles.ts";
import { HubFollowsAPI } from "../lib/hub-follows.ts";
import { HubPostsAPI } from "../lib/hub-posts.ts";
import { login, signup } from "../lib/hub-signup.ts";
import { makePNG } from "../lib/logo-fixtures.ts";
import { loginOrg, OrgsAPI, signupOrg } from "../lib/orgs-api.ts";
import {
  publishedOpening,
  shortlist,
  stageOf,
} from "../lib/orgs-applications.ts";
import {
  activate,
  asProvider,
  listing,
  onSilver,
  openConversation,
  type Provider,
  published,
  removeProvider,
} from "../lib/orgs-marketplace.ts";

// R4 of docs/shard-design: a data country can move to an empty tenant. sgp
// holds SG and MY. MY is copied, with SG beside it as what must stay behind.
// It runs with the other tests that stop containers, because the source must
// not change while the two sides are compared.

const TENANT = "sgp";
const COUNTRIES = ["MY", "SG"] as const;
const NEW_TENANT = "fra";
const WRITERS = ["hub-api", "orgs-api", "mesh-api", "admin-api", "mcp-server"];

interface HubAccount {
  email: string;
  did: string;
  handle: string;
  token: string;
  totpSecret: string;
}

interface Country {
  consumer: Provider;
  agency: Provider;
  openingNumber: number;
  stage: Parameters<typeof shortlist>[4];
  author: HubAccount;
  reader: HubAccount;
}

const signupDomain = `e2e-${randomUUID()}.example.test`;
const emails: string[] = [];
const providers: Provider[] = [];
const stopped: string[] = [];

async function ok(response: {
  ok(): boolean;
  text(): Promise<string>;
}): Promise<void> {
  expect(response.ok(), await response.text()).toBe(true);
}

async function hubAccount(
  request: APIRequestContext,
  country: string,
): Promise<HubAccount> {
  const email = `e2e+${randomUUID()}@${signupDomain}`;
  emails.push(email);
  const signedUp = await signup(request, TENANT, email, [], {
    residentCountry: country,
  });
  return {
    email,
    did: signedUp.hubUserDID,
    handle: signedUp.handle,
    token: await login(request, TENANT, email, signedUp.password),
    totpSecret: "",
  };
}

async function provider(
  request: APIRequestContext,
  country: string,
): Promise<Provider> {
  const api = new OrgsAPI(request, TENANT);
  const org = await signupOrg(api, undefined, country);
  const created = { api, org, owner: "", tenant: TENANT } as Provider;
  providers.push(created);
  created.owner = await loginOrg(api, org);
  await onSilver(api, created.owner);
  return created;
}

function applicant(request: APIRequestContext, user: HubAccount): Applicant {
  return {
    tenant: TENANT,
    email: user.email,
    did: user.did,
    token: user.token,
    alias: "",
    handle: user.handle,
    hub: new HubAPI(request, TENANT),
  };
}

async function follow(
  request: APIRequestContext,
  follower: HubAccount,
  followed: HubAccount,
): Promise<void> {
  await ok(
    await new HubFollowsAPI(new HubAPI(request, TENANT)).follow(
      { user: followed.handle },
      follower.token,
      hubIdempotencyKey(),
    ),
  );
}

async function post(
  request: APIRequestContext,
  author: HubAccount,
  body: string,
): Promise<void> {
  await ok(
    await new HubPostsAPI(new HubAPI(request, TENANT)).create(
      { body },
      { token: author.token, keys: [] },
    ),
  );
}

/** One country's share of the tenant: two Orgs and two Hub users with files,
 * a second factor, an application with an offer letter, a post that reached a
 * follower, and a conversation. */
async function populate(
  request: APIRequestContext,
  country: string,
): Promise<Country> {
  const hub = new HubAPI(request, TENANT);
  const consumer = await provider(request, country);
  const agency = await provider(request, country);
  await published(agency.api, agency.owner, listing("sourcing", "Sourcing"));
  const pair = { consumer, provider: agency };
  const sourcing = await activate(pair, "sourcing");
  await asProvider(pair, sourcing.id, sourcing.version);
  const { opening, stages } = await publishedOpening(
    consumer.api,
    consumer.owner,
    consumer.org,
  );
  await ok(
    await consumer.api.assignOpeningProvider(consumer.owner, {
      opening_number: opening.opening_number,
      engagement_id: sourcing.id,
    }),
  );
  await ok(
    await consumer.api.uploadLogo(
      consumer.owner,
      "image/png",
      makePNG(200, 200),
    ),
  );

  const author = await hubAccount(request, country);
  const reader = await hubAccount(request, country);
  await ok(
    await hub.setSubscriptionPlan(
      { plan_oid: "hub-silver-tier", billing_interval: "month" },
      { token: author.token, idempotencyKey: hubIdempotencyKey() },
    ),
  );
  await ok(
    await hub.uploadPicture("image/png", makePNG(500, 500), {
      token: author.token,
      idempotencyKey: hubIdempotencyKey(),
    }),
  );
  await ok(
    await new HubArticlesAPI(hub).upload("image/png", makePNG(200, 200), {
      token: author.token,
      idempotencyKey: hubIdempotencyKey(),
    }),
  );
  await follow(request, reader, author);
  await post(request, author, `A post from ${country}`);

  const stage = stageOf(stages, 0);
  const reference = await apply(
    applicant(request, author),
    consumer.org.domain,
    opening.opening_number,
  );
  const application = await shortlist(
    consumer.api,
    consumer.owner,
    opening.opening_number,
    reference.application_number,
    stage,
  );
  const uploaded = await consumer.api.uploadOfferLetter(
    consumer.owner,
    Buffer.from(`%PDF-1.4\n% ${randomUUID()}\n%%EOF\n`),
  );
  expect(uploaded.status(), await uploaded.text()).toBe(201);
  const { letter_id } = (await uploaded.json()) as { letter_id: string };
  await ok(
    await consumer.api.extendApplicationOffer(consumer.owner, {
      opening_number: opening.opening_number,
      application_number: reference.application_number,
      version: application.version,
      letter_id,
      respond_within_days: 14,
    }),
  );

  await openConversation(agency, applicant(request, author), {
    consumer_domain: consumer.org.domain,
    opening_number: opening.opening_number,
  });
  await ok(
    await hub.replyToConversation(author.token, {
      agency_domain: agency.org.domain,
      text: "Tell me more.",
    }),
  );

  const started = await hub.post("/start-totp-enrollment", undefined, {
    token: author.token,
    idempotencyKey: hubIdempotencyKey(),
  });
  expect(started.status(), await started.text()).toBe(200);
  const enrollment = (await started.json()) as StartTOTPEnrollmentResponse;
  await ok(
    await hub.post(
      "/confirm-totp-enrollment",
      {
        totp_enrollment_token: enrollment.totp_enrollment_token,
        totp_code: currentTOTP(enrollment.manual_entry_key),
      },
      { token: author.token, idempotencyKey: hubIdempotencyKey() },
    ),
  );
  author.totpSecret = enrollment.manual_entry_key;

  return {
    consumer,
    agency,
    openingNumber: opening.opening_number,
    stage,
    author,
    reader,
  };
}

function numberOf(country: string): number {
  return Number(
    sourceSQL(
      TENANT,
      `SELECT country_shard_id FROM vetchium.country_shards
       WHERE tenant_id = '${TENANT}' AND data_country = ${sqlLiteral(country)};`,
    ),
  );
}

function rows(table: string, countryShardID: number, where = "true"): number {
  return Number(
    sourceSQL(
      TENANT,
      `SELECT count(*) FROM vetchium.${table}
       WHERE country_shard_id = ${countryShardID} AND ${where};`,
    ),
  );
}

function stop(service: string): void {
  stopped.push(`${service}-${TENANT}`);
  stopService(`${service}-${TENANT}`);
}

test.afterAll(async () => {
  test.setTimeout(180_000);
  try {
    removeCopy(TENANT);
  } finally {
    for (const service of stopped.splice(0)) await startService(service);
    cleanupHubUsers(emails, TENANT);
    for (const created of providers) await removeProvider(created);
    cleanupHubSignupDomain(signupDomain, TENANT);
  }
});

test("one data country's rows and files arrive in an empty tenant and are usable there", async ({
  request,
}) => {
  test.setTimeout(420_000);
  // A run that was killed leaves a slot that would keep WAL for ever.
  removeCopy(TENANT);
  expect(sourceSQL(TENANT, "SHOW wal_level;")).not.toBe("minimal");

  seedHubSignupDomain(signupDomain, TENANT);
  const started = sourceSQL(TENANT, "SELECT now();");
  const [malaysia, singapore] = [
    await populate(request, COUNTRIES[0]),
    await populate(request, COUNTRIES[1]),
  ];
  // Across the two numbers of the tenant: a follow each way, and an
  // application whose later changes must be told to the other number.
  const crossApplications: { country: Country; number: number }[] = [];
  for (const [country, other] of [
    [malaysia, singapore],
    [singapore, malaysia],
  ] as const) {
    await follow(request, country.author, other.author);
    const reference = await apply(
      applicant(request, other.author),
      country.consumer.org.domain,
      country.openingNumber,
    );
    crossApplications.push({
      country,
      number: reference.application_number,
    });
  }
  const countryShardID = numberOf(COUNTRIES[0]);
  const otherID = numberOf(COUNTRIES[1]);

  // What this test's API calls accepted is delivered before the workers stop.
  // Older events can stay pending: other specs delete their accounts while
  // events for those accounts are still retried.
  const pending = `failed_at IS NULL AND created_at >= ${sqlLiteral(started)}`;
  for (const id of [countryShardID, otherID]) {
    await expect
      .poll(() => rows("federation_outbox", id, pending), { timeout: 60_000 })
      .toBe(0);
  }

  stop("workers");
  // Work that waits for the workers, in both numbers.
  for (const { country, number } of crossApplications) {
    await shortlist(
      country.consumer.api,
      country.consumer.owner,
      country.openingNumber,
      number,
      country.stage,
    );
    await ok(
      await country.consumer.api.inviteUsers(country.consumer.owner, {
        email_addresses: [
          `waiting-${randomUUID()}@${country.consumer.org.domain}`,
        ],
      }),
    );
    await post(request, country.author, "Still to be delivered");
    await ok(
      await new HubAPI(request, TENANT).post(
        "/request-password-reset",
        { email_address: country.author.email },
        { idempotencyKey: hubIdempotencyKey() },
      ),
    );
  }
  for (const service of WRITERS) stop(service);

  // Both countries hold every kind of data that the copy is about.
  for (const id of [countryShardID, otherID]) {
    for (const [table, where] of [
      ["hub_users", "totp_enabled"],
      ["hub_profile_picture_objects", "state = 'active'"],
      ["hub_article_image_objects", "state = 'active'"],
      ["org_logo_objects", "state = 'active'"],
      ["org_offer_letter_objects", "state = 'active'"],
      ["org_applications", "true"],
      ["hub_posts", "true"],
      ["hub_timeline_entries", "true"],
      ["org_conversation_messages", "true"],
      ["federation_outbox", "failed_at IS NULL"],
      ["hub_email_outbox", "true"],
      ["org_email_outbox", "true"],
      ["audit_events", "true"],
    ] as const) {
      expect(rows(table, id, where), `${table} of ${id}`).toBeGreaterThan(0);
    }
  }

  expect(copyHazards(TENANT)).toEqual([]);
  const tables = ownedTables(TENANT);
  createCopyDatabase(TENANT);
  await replicate(TENANT, countryShardID, tables);

  const expected = sourceChecksums(TENANT, tables, countryShardID);
  expect(copyChecksums(TENANT, tables)).toEqual(expected);
  expect(Object.keys(expected).sort()).toEqual([...tables].sort());
  expect(rowsOfOtherNumbers(TENANT, tables, countryShardID)).toEqual([]);
  stopReplication(TENANT);

  const files = filesOfCopy(TENANT, tables);
  for (const table of tables.filter((name) => name.endsWith("_objects"))) {
    expect(
      files.filter((file) => file.table === table && file.required).length,
      table,
    ).toBeGreaterThan(0);
  }
  expect(copyFiles(TENANT, files)).toEqual([]);

  // The rows are usable, not only equal. Replication checks no foreign key.
  const foreignKeys = brokenForeignKeys(TENANT);
  expect(foreignKeys.checked).toBeGreaterThan(tables.length);
  expect(foreignKeys.broken).toEqual([]);

  // The keys of the number move to the new tenant under its own root secret.
  const newSecrets: Record<Portal, string> = {
    hub: randomUUID(),
    orgs: randomUUID(),
  };
  const newKey = (portal: Portal) =>
    wrappingKey(portal, NEW_TENANT, newSecrets[portal]);
  expect(
    sealKeysForNewTenant(
      TENANT,
      countryShardID,
      (portal) => wrappingKey(portal, TENANT, ciRootSecret(portal)),
      newKey,
    ),
  ).toBe(2);
  expect(
    copiedTOTPSecret(
      TENANT,
      malaysia.author.did,
      countryShardID,
      newKey("hub"),
    ),
  ).toBe(malaysia.author.totpSecret);

  // The application writes the copied account under the guard triggers, with
  // the number that it brought, and no other.
  const write = (named: number) =>
    copySQL(
      TENANT,
      `BEGIN;
       SET LOCAL ROLE vetchium_app;
       SELECT vetchium.use_country_shard(${named});
       UPDATE vetchium.hub_users SET display_name = 'Moved'
       WHERE hub_user_did = ${sqlLiteral(malaysia.author.did)}::uuid;
       INSERT INTO vetchium.hub_sessions
         (hub_user_did, session_token_hash, expires_at)
       VALUES (${sqlLiteral(malaysia.author.did)}::uuid,
         sha256(gen_random_uuid()::text::bytea), now() + interval '1 hour');
       INSERT INTO vetchium.audit_events
         (tenant_id, action, entity_type, entity_id, actor_type, source)
       VALUES (${sqlLiteral(NEW_TENANT)}, 'country-copy.checked', 'hub_user',
         ${sqlLiteral(malaysia.author.did)}, 'service', 'country-copy-test');
       COMMIT;
       SELECT count(*) FROM vetchium.hub_sessions
       WHERE country_shard_id = ${countryShardID}
         AND hub_user_did = ${sqlLiteral(malaysia.author.did)}::uuid;`,
    );
  expect(Number(write(countryShardID).split("\n").at(-1))).toBeGreaterThan(1);
  expect(() => write(otherID)).toThrow(/another country_shard/);

  removeCopy(TENANT);
  expect(copyLeftovers(TENANT)).toEqual([]);
});
