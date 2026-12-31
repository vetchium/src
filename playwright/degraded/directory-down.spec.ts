import { randomUUID } from "node:crypto";
import type { APIRequestContext } from "@playwright/test";
import type {
  EmailChangeChallenge,
  RequestEmailChangeRequest,
} from "typespec/hub/auth/email_change";
import type {
  OperationStatus,
  PendingOperation,
} from "typespec/hub/operations/operations";
import type { PostID } from "typespec/hub/posts/posts";
import {
  accountCountryShardID,
  sqlLiteral,
  sqlScalarForTenant,
  type TestTenant,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import { startService, stopService } from "../lib/ci-stack.ts";
import {
  deleteOrgVerificationRecord,
  uniqueOrgDomain,
} from "../lib/dev-dns.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import {
  expectState,
  followSettled,
  HubFollowsAPI,
} from "../lib/hub-follows.ts";
import {
  Cast,
  expectPost,
  expectReply,
  expectTimeline,
  HubPostsAPI,
  HubQuotesAPI,
  HubRepliesAPI,
  type PostUser,
} from "../lib/hub-posts.ts";
import { login, mailTexts } from "../lib/hub-signup.ts";
import {
  cleanupOrg,
  loginOrg,
  OrgsAPI,
  orgsIdempotencyKey,
  type SignedUpOrg,
  signupOrg,
} from "../lib/orgs-api.ts";
import { publishedOpening } from "../lib/orgs-applications.ts";
import { onSilver } from "../lib/orgs-marketplace.ts";
import {
  apiOrigin,
  emailedLinkToken,
  HUB_PORTAL,
  ORGS_PORTAL,
} from "../lib/portals.ts";

const COORDINATOR = "global-coordinator";

// Whatever a test stopped, the next one starts from a whole stack.
const stopped = new Set<string>();

function stop(service: string): void {
  stopped.add(service);
  stopService(service);
}

async function start(service: string): Promise<void> {
  await startService(service);
  stopped.delete(service);
}

/** Makes sgp fail, or run again, the commands that reach it. */
function allowCommands(allow: boolean): void {
  sqlScalarForTenant(
    "sgp",
    allow
      ? `DROP TRIGGER IF EXISTS e2e_no_commands
           ON vetchium.federation_command_ledger;
         DROP FUNCTION IF EXISTS vetchium.e2e_no_commands();`
      : `CREATE FUNCTION vetchium.e2e_no_commands() RETURNS trigger
           LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'e2e'; END $$;
         CREATE TRIGGER e2e_no_commands
           BEFORE INSERT ON vetchium.federation_command_ledger
           FOR EACH ROW EXECUTE FUNCTION vetchium.e2e_no_commands();`,
  );
}

test.afterEach(async () => {
  allowCommands(true);
  // The coordinator first: the others load their copies from it.
  if (stopped.has(COORDINATOR)) await start(COORDINATOR);
  for (const service of [...stopped]) await start(service);
});

function api(request: APIRequestContext, tenant: TestTenant) {
  const hub = new HubAPI(request, tenant);
  return {
    hub,
    posts: new HubPostsAPI(hub),
    quotes: new HubQuotesAPI(hub),
    replies: new HubRepliesAPI(hub),
    follows: new HubFollowsAPI(hub),
  };
}

function number(user: PostUser): number {
  return accountCountryShardID(user.tenant, "hub", user.did);
}

async function follow(
  request: APIRequestContext,
  cast: Cast,
  follower: PostUser,
  followee: PostUser,
): Promise<void> {
  await followSettled(
    api(request, follower.tenant).follows,
    follower.token,
    followee.handle,
    cast.key(follower),
  );
}

async function post(
  request: APIRequestContext,
  author: PostUser,
  body: string,
): Promise<PostID> {
  const created = await expectPost(
    await api(request, author.tenant).posts.create({ body }, author),
    201,
  );
  return created.post_id;
}

async function timelineIDs(
  request: APIRequestContext,
  user: PostUser,
): Promise<PostID[]> {
  const page = await expectTimeline(
    await api(request, user.tenant).posts.timeline({}, user.token),
  );
  return page.posts.map((item) => item.post_id);
}

async function expectInTimeline(
  request: APIRequestContext,
  user: PostUser,
  postID: PostID,
): Promise<void> {
  await expect
    .poll(() => timelineIDs(request, user), { intervals: [500] })
    .toContain(postID);
}

/** Whether the user's tenant has put the post on their Timeline. */
function timelineEntries(user: PostUser, postID: PostID): string {
  return sqlScalarForTenant(
    user.tenant,
    `SELECT count(*) FROM vetchium.hub_timeline_entries
     WHERE reader_hub_user_did = ${sqlLiteral(user.did)}::uuid
       AND post_id = ${sqlLiteral(postID)}`,
  );
}

test("with the directory down, work inside one tenant continues, also between two countries and after a restart", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const author = await cast.silver("sgp", "Author");
    const reader = await cast.user("sgp", "Reader");
    expect(number(author)).not.toBe(number(reader));
    await follow(request, cast, reader, author);

    const work = async (label: string) => {
      const postID = await post(request, author, `${label} post`);
      await expectInTimeline(request, reader, postID);
      const { replies, follows } = api(request, "sgp");
      await expectReply(
        await replies.reply(
          { owner: author.handle, post_id: postID, body: `${label} reply` },
          reader.token,
          cast.key(reader),
        ),
        200,
      );
      expect(
        (
          await follows.unfollow({ user: author.handle }, reader.token)
        ).status(),
      ).toBe(204);
      await follow(request, cast, reader, author);
      expect(
        (
          await expectState(
            await follows.state({ user: author.handle }, reader.token),
          )
        ).follow,
      ).toBe("following");
    };

    stop(COORDINATOR);
    await work("Down");

    for (const service of ["mesh-api-sgp", "hub-api-sgp", "workers-sgp"]) {
      stop(service);
    }
    for (const service of ["mesh-api-sgp", "hub-api-sgp", "workers-sgp"]) {
      await start(service);
    }
    await work("Restarted");
  } finally {
    await start(COORDINATOR);
    cast.cleanup();
  }
});

test("with the directory down, a local account is found by its alias and a local Org by its domain, and an Org user signs in", async ({
  request,
}) => {
  const cast = new Cast(request);
  const orgs = new OrgsAPI(request, "sgp");
  let org: SignedUpOrg | undefined;
  try {
    const author = await cast.silver("sgp", "Aliased");
    const reader = await cast.user("sgp", "Looker");
    const alias = `down-${randomUUID().slice(0, 8)}`;
    const { hub } = api(request, "sgp");
    const set = await hub.setAlias(
      { profile_alias: alias },
      { token: author.token, idempotencyKey: cast.key(author) },
    );
    expect(set.status(), await set.text()).toBe(202);
    const { operation_id } = (await set.json()) as { operation_id: string };
    await expect
      .poll(
        async () => {
          const status = await hub.operationStatus(
            { operation_id },
            author.token,
          );
          return ((await status.json()) as OperationStatus).state;
        },
        { timeout: 15_000 },
      )
      .toBe("succeeded");
    org = await signupOrg(orgs);
    const owner = await loginOrg(orgs, org);
    await onSilver(orgs, owner);
    const { opening } = await publishedOpening(orgs, owner, org);

    stop(COORDINATOR);

    // Neither name was looked up before, so only the tenant's own rows can
    // answer for them (CS-CPY-003).
    await followSettled(
      api(request, "sgp").follows,
      reader.token,
      alias,
      cast.key(reader),
    );
    await expectPost(
      await api(request, "sgp").quotes.create(
        {
          target: {
            type: "opening",
            org_domain: org.domain,
            opening_number: opening.opening_number,
          },
          body: "Found while the directory is down",
        },
        reader,
      ),
      201,
    );

    // The lookup before sign-in needs the directory. The page then asks for
    // the data country, and that tenant signs the user in.
    const found = await request.post(`${apiOrigin("sgp")}/api/orgs/find-org`, {
      headers: { Origin: ORGS_PORTAL },
      data: { domain: org.domain },
    });
    expect(found.status(), await found.text()).toBe(503);
    await loginOrg(orgs, org);
    const reset = await orgs.post(
      "/request-password-reset",
      { domain: org.domain, email_address: org.emailAddress },
      { idempotencyKey: orgsIdempotencyKey() },
    );
    expect(reset.status(), await reset.text()).toBe(202);
  } finally {
    await start(COORDINATOR);
    cast.cleanup();
    if (org !== undefined) {
      cleanupOrg(org.domain, "sgp");
      await deleteOrgVerificationRecord(org.domain);
    }
  }
});

test("with the directory down, stored events and commands between accounts that both tenants know continue", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const here = await cast.silver("sgp", "Here");
    const there = await cast.user("usa1", "There");
    await follow(request, cast, there, here);
    // A first post, so both tenants have read the other's account.
    await expectInTimeline(request, there, await post(request, here, "Warm"));

    // A reply stored while the post's tenant cannot run it. The request reads
    // the post first, so the tenant has to answer reads.
    const warm = await post(request, here, "Replied to later");
    await expectInTimeline(request, there, warm);
    allowCommands(false);
    const pending = await api(request, "usa1").replies.reply(
      { owner: here.handle, post_id: warm, body: "Sent later" },
      there.token,
      cast.key(there),
    );
    expect(pending.status(), await pending.text()).toBe(202);
    stop(COORDINATOR);
    allowCommands(true);

    await expect
      .poll(
        () =>
          sqlScalarForTenant(
            "sgp",
            `SELECT count(*) FROM vetchium.hub_post_replies
             WHERE post_id = ${sqlLiteral(warm)}`,
          ),
        { timeout: 90_000, intervals: [1000] },
      )
      .toBe("1");

    const out = await post(request, here, "Out while down");
    await expectInTimeline(request, there, out);
  } finally {
    await start(COORDINATOR);
    cast.cleanup();
  }
});

test("with the directory down, a message for an account that a tenant does not know waits and is sent again", async ({
  request,
}) => {
  const cast = new Cast(request);
  try {
    const author = await cast.silver("sgp", "Author");
    const reader = await cast.user("usa1", "Reader");
    await follow(request, cast, reader, author);
    sqlScalarForTenant(
      "usa1",
      `DELETE FROM vetchium.account_country_shards
       WHERE account_did = ${sqlLiteral(author.did)}::uuid`,
    );

    stop(COORDINATOR);
    const postID = await post(request, author, "Waits");
    const attempts = () =>
      sqlScalarForTenant(
        "sgp",
        `SELECT COALESCE(max(attempt_count), 0) FROM vetchium.federation_outbox
         WHERE aggregate_id = ${sqlLiteral(postID)} AND failed_at IS NULL`,
      );
    await expect.poll(() => Number(attempts())).toBeGreaterThan(1);
    expect(timelineEntries(reader, postID)).toBe("0");

    await start(COORDINATOR);
    await expect
      .poll(() => timelineEntries(reader, postID), { timeout: 90_000 })
      .toBe("1");
  } finally {
    await start(COORDINATOR);
    cast.cleanup();
  }
});

test("with the directory down, a request that names an account to look up fails and can be repeated; signup and changes of names stop", async ({
  request,
}) => {
  const cast = new Cast(request);
  const orgDomain = uniqueOrgDomain();
  try {
    const user = await cast.silver("sgp", "Asker");
    const unknown = await cast.user("usa1", "Stranger");
    const { hub, follows } = api(request, "sgp");

    stop(COORDINATOR);
    const followKey = cast.key(user);
    const refused = await follows.follow(
      { user: unknown.handle },
      user.token,
      followKey,
    );
    expect(refused.status(), await refused.text()).toBe(503);

    // Sign-in and forgot password continue at the tenant of the data country,
    // which the page asks for when no tenant can look the address up.
    const lookup = await request.post(
      `${apiOrigin("sgp")}/api/hub/find-hub-account`,
      { headers: { Origin: HUB_PORTAL }, data: { email_address: user.email } },
    );
    expect(lookup.status(), await lookup.text()).toBe(503);
    const password = await request.post(
      `${apiOrigin("sgp")}/api/hub/request-password-reset`,
      {
        headers: { "Idempotency-Key": cast.key(user) },
        data: { email_address: user.email },
      },
    );
    expect(password.status(), await password.text()).toBe(202);

    // Sign-in at the account's tenant needs no directory.
    await login(request, "sgp", user.email, user.password);

    const search = await hub.searchOpenings({}, user.token);
    expect(search.status(), await search.text()).toBe(200);

    // Signup accepts the request, which needs no directory, and stops when the
    // new account has to claim its names there.
    const signupKey = hubIdempotencyKey();
    const completeKey = hubIdempotencyKey();
    user.keys.push(signupKey, completeKey);
    const newEmail = `e2e+${randomUUID()}@${cast.domain}`;
    const origin = apiOrigin("sgp");
    const signup = await request.post(`${origin}/api/hub/request-signup`, {
      headers: { "Idempotency-Key": signupKey },
      data: {
        email_address: newEmail,
        display_name: "Too early",
        preferred_language: "en-US",
        data_country: "SG",
      },
    });
    expect(signup.status(), await signup.text()).toBe(202);
    let token: string | undefined;
    await expect
      .poll(async () => {
        for (const text of await mailTexts(newEmail)) {
          token ??= emailedLinkToken(text, "/complete-signup", "sgp");
        }
        return token;
      })
      .toBeDefined();
    const complete = await request.post(`${origin}/api/hub/complete-signup`, {
      headers: { "Idempotency-Key": completeKey },
      data: { signup_token: token, password: `Password!${randomUUID()}` },
    });
    expect(complete.status(), await complete.text()).toBe(202);
    expect(await complete.json()).toEqual({
      operation_id: expect.any(String),
    });
    expect(
      sqlScalarForTenant(
        "sgp",
        `SELECT count(*) FROM vetchium.hub_users
         WHERE email_address = ${sqlLiteral(newEmail)}
           AND hub_user_state = 'active'`,
      ),
    ).toBe("0");
    // An alias is accepted as a pending operation, and the worker cannot
    // finish it: it has tried and failed, and tries again.
    const alias = await hub.setAlias(
      { profile_alias: `down-${randomUUID().slice(0, 8)}` },
      { token: user.token, idempotencyKey: cast.key(user) },
    );
    expect(alias.status(), await alias.text()).toBe(202);
    const { operation_id } = (await alias.json()) as PendingOperation;
    const aliasState = async () => {
      const status = await hub.operationStatus({ operation_id }, user.token);
      return ((await status.json()) as OperationStatus).state;
    };
    await expect
      .poll(() =>
        Number(
          sqlScalarForTenant(
            "sgp",
            `SELECT attempt_count FROM vetchium.federation_operations
             WHERE operation_id = ${sqlLiteral(operation_id)}`,
          ),
        ),
      )
      .toBeGreaterThan(1);
    expect(await aliasState()).toBe("pending");
    const change: RequestEmailChangeRequest = {
      new_email_address: `e2e+${randomUUID()}@${cast.domain}`,
    };
    const email = await hub.post("/request-email-change", change, {
      token: user.token,
      idempotencyKey: cast.key(user),
    });
    expect(email.status(), await email.text()).toBe(202);
    const { challenge_id } = (await email.json()) as EmailChangeChallenge;
    let code: string | undefined;
    await expect
      .poll(async () => {
        for (const text of await mailTexts(change.new_email_address)) {
          code ??= text.match(/Your code is (\d{6})/)?.[1];
        }
        return code;
      })
      .toBeDefined();
    const confirmed = await hub.post(
      "/confirm-email-change",
      { challenge_id, code },
      { token: user.token, idempotencyKey: cast.key(user) },
    );
    expect(confirmed.status(), await confirmed.text()).toBe(202);
    expect(await confirmed.json()).toEqual({
      operation_id: expect.any(String),
    });
    expect(
      sqlScalarForTenant(
        "sgp",
        `SELECT email_address FROM vetchium.hub_users
         WHERE hub_user_did = ${sqlLiteral(user.did)}::uuid`,
      ),
    ).toBe(user.email);
    const org = await new OrgsAPI(request, "sgp").post(
      "/request-signup",
      {
        email_address: `it@${orgDomain}`,
        preferred_language: "en-US",
        data_country: "SG",
      },
      { idempotencyKey: orgsIdempotencyKey() },
    );
    expect(org.status(), await org.text()).toBe(503);

    await start(COORDINATOR);
    await followSettled(follows, user.token, unknown.handle, followKey);
    await expect.poll(aliasState, { timeout: 90_000 }).toBe("succeeded");
  } finally {
    await start(COORDINATOR);
    cleanupOrg(orgDomain, "sgp");
    cast.cleanup();
  }
});
