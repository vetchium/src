import { createHash, randomBytes, randomUUID } from "node:crypto";
import type { APIRequestContext, APIResponse } from "@playwright/test";
import type { AdminPermission } from "typespec/admin/authorization/types";
import type {
  CountModerationCasesRequest,
  CountModerationCasesResponse,
  DismissModerationReportsRequest,
  GetModerationCaseRequest,
  GetModerationCaseResponse,
  ListModerationCasesRequest,
  ListModerationCasesResponse,
  ModerationCase,
  ModerationDecisionRequest,
  ModerationReversalRequest,
  OpenModerationCaseRequest,
} from "typespec/admin/moderation/moderation";
import type { ReportRequest } from "typespec/hub/moderation/moderation";
import { sqlLiteral, sqlScalarForTenant, type TestTenant } from "./admin-db.ts";
import { expect } from "./admin-fixtures.ts";
import type { HubAPI } from "./hub-api.ts";
import type { Cast, PostUser } from "./hub-posts.ts";

export type ModerationOperation =
  | "list-moderation-cases"
  | "count-moderation-cases"
  | "get-moderation-case"
  | "open-moderation-case"
  | "dismiss-moderation-reports"
  | "hide-content"
  | "restore-content"
  | "delete-content"
  | "suspend-account"
  | "reinstate-account";

/** The Hub report operation. Malformed input goes through `raw` and
 * `rawJSON`. */
export class HubReportsAPI {
  constructor(readonly hub: HubAPI) {}

  /** Sends a fresh key unless the test names one, as a replay does. */
  report(
    body: ReportRequest,
    user: PostUser,
    idempotencyKey?: string,
  ): Promise<APIResponse> {
    const key = idempotencyKey ?? `e2e-report-${randomUUID()}`;
    user.keys.push(key);
    return this.hub.post("/moderation/report", body, {
      token: user.token,
      idempotencyKey: key,
    });
  }

  /** A body of any shape, with or without a token and key. */
  raw(
    body: unknown,
    token?: string,
    idempotencyKey?: string,
  ): Promise<APIResponse> {
    return this.hub.post("/moderation/report", body, {
      ...(token ? { token } : {}),
      ...(idempotencyKey ? { idempotencyKey } : {}),
    });
  }

  /** A body that is not JSON. */
  rawJSON(
    body: string,
    token: string,
    idempotencyKey: string,
  ): Promise<APIResponse> {
    return this.hub.postRaw("/moderation/report", body, {
      token,
      idempotencyKey,
    });
  }
}

/** An administrator of one tenant, seeded for one test. */
export interface Moderator {
  adminUserID: string;
  emailAddress: string;
  token: string;
  tenant: TestTenant;
}

function adminOrigin(tenant: TestTenant): string {
  // sgp is the Playwright base URL, which a run can override.
  return tenant === "sgp" ? "" : `http://admin-ui.${tenant}.localhost`;
}

/** Typed clients for the moderation operations of one tenant's Admin API, and
 * the administrators that call them. */
export class AdminModerationAPI {
  private readonly moderators: Moderator[] = [];

  constructor(
    private readonly request: APIRequestContext,
    readonly tenant: TestTenant = "sgp",
  ) {}

  /** An administrator of this tenant with exactly these granted permissions
   * and a live session. `cleanup` removes it. */
  moderator(permissions: AdminPermission[]): Moderator {
    const adminUserID = randomUUID();
    const emailAddress = `e2e+${randomUUID()}@example.test`;
    const token = randomBytes(32).toString("hex");
    const tokenHash = createHash("sha256").update(token).digest("hex");
    const id = sqlLiteral(adminUserID);
    const moderator = {
      adminUserID,
      emailAddress,
      token,
      tenant: this.tenant,
    };
    this.moderators.push(moderator);
    sqlScalarForTenant(
      this.tenant,
      `
      INSERT INTO vetchium.admin_users
        (admin_user_id, email_address, display_name, password_hash)
      VALUES (${id}, ${sqlLiteral(emailAddress)}, 'E2E Moderator', 'unused');
      ${permissions
        .map(
          (permission) =>
            `INSERT INTO vetchium.admin_permissions (admin_user_id, permission)
             VALUES (${id}, ${sqlLiteral(permission)});`,
        )
        .join("\n")}
      INSERT INTO vetchium.admin_sessions
        (admin_user_id, session_token_hash, authenticated_at, expires_at)
      VALUES (${id}, decode('${tokenHash}', 'hex'), now(),
        now() + interval '15 minutes');
    `,
    );
    return moderator;
  }

  /** Removes the administrators this client made and their audit events. */
  cleanup(): void {
    for (const moderator of this.moderators) {
      const id = sqlLiteral(moderator.adminUserID);
      sqlScalarForTenant(
        this.tenant,
        `DELETE FROM vetchium.audit_events WHERE actor_id = ${id};
         DELETE FROM vetchium.admin_users WHERE admin_user_id = ${id}::uuid;`,
      );
    }
  }

  private post(
    operation: ModerationOperation,
    data: unknown,
    token?: string,
  ): Promise<APIResponse> {
    return this.request.post(
      `${adminOrigin(this.tenant)}/api/admin/${operation}`,
      {
        data,
        headers: token ? { Authorization: `Bearer ${token}` } : {},
      },
    );
  }

  list(body: ListModerationCasesRequest, token: string): Promise<APIResponse> {
    return this.post("list-moderation-cases", body, token);
  }

  count(
    body: CountModerationCasesRequest,
    token: string,
  ): Promise<APIResponse> {
    return this.post("count-moderation-cases", body, token);
  }

  get(body: GetModerationCaseRequest, token: string): Promise<APIResponse> {
    return this.post("get-moderation-case", body, token);
  }

  open(body: OpenModerationCaseRequest, token: string): Promise<APIResponse> {
    return this.post("open-moderation-case", body, token);
  }

  dismissReports(
    body: DismissModerationReportsRequest,
    token: string,
  ): Promise<APIResponse> {
    return this.post("dismiss-moderation-reports", body, token);
  }

  hide(body: ModerationDecisionRequest, token: string): Promise<APIResponse> {
    return this.post("hide-content", body, token);
  }

  restore(
    body: ModerationReversalRequest,
    token: string,
  ): Promise<APIResponse> {
    return this.post("restore-content", body, token);
  }

  remove(body: ModerationDecisionRequest, token: string): Promise<APIResponse> {
    return this.post("delete-content", body, token);
  }

  suspend(
    body: ModerationDecisionRequest,
    token: string,
  ): Promise<APIResponse> {
    return this.post("suspend-account", body, token);
  }

  reinstate(
    body: ModerationReversalRequest,
    token: string,
  ): Promise<APIResponse> {
    return this.post("reinstate-account", body, token);
  }

  /** A body of any shape, with or without a token. */
  raw(
    operation: ModerationOperation,
    body: unknown,
    token?: string,
  ): Promise<APIResponse> {
    return this.post(operation, body, token);
  }

  /** A body that is not JSON. */
  rawJSON(
    operation: ModerationOperation,
    body: string,
    token: string,
  ): Promise<APIResponse> {
    return this.request.post(
      `${adminOrigin(this.tenant)}/api/admin/${operation}`,
      {
        data: Buffer.from(body),
        headers: {
          Authorization: `Bearer ${token}`,
          "Content-Type": "application/json",
        },
      },
    );
  }

  /** The case of what `reference` names, which must exist in this tenant. */
  async openCase(
    reference: string,
    moderator: Moderator,
  ): Promise<ModerationCase> {
    const response = await this.open({ reference }, moderator.token);
    expect(response.status(), await response.text()).toBe(200);
    expect(response.headers()["cache-control"]).toBe("no-store");
    return (await response.json()) as ModerationCase;
  }

  /** The version a decision on the case has to send now. */
  async version(caseID: string, moderator: Moderator): Promise<number> {
    return (await this.getCase({ case_id: caseID }, moderator)).version;
  }

  async hideCase(
    caseID: string,
    moderator: Moderator,
    fields: Partial<ModerationDecisionRequest> = {},
  ): Promise<void> {
    await expectDecided(
      await this.hide(
        {
          case_id: caseID,
          version: await this.version(caseID, moderator),
          reason_code: "V102",
          ...fields,
        },
        moderator.token,
      ),
    );
  }

  async restoreCase(caseID: string, moderator: Moderator): Promise<void> {
    await expectDecided(
      await this.restore(
        { case_id: caseID, version: await this.version(caseID, moderator) },
        moderator.token,
      ),
    );
  }

  async deleteCase(caseID: string, moderator: Moderator): Promise<void> {
    await expectDecided(
      await this.remove(
        {
          case_id: caseID,
          version: await this.version(caseID, moderator),
          reason_code: "V401",
        },
        moderator.token,
      ),
    );
  }

  async getCase(
    body: GetModerationCaseRequest,
    moderator: Moderator,
  ): Promise<GetModerationCaseResponse> {
    const response = await this.get(body, moderator.token);
    expect(response.status(), await response.text()).toBe(200);
    expect(response.headers()["cache-control"]).toBe("no-store");
    return (await response.json()) as GetModerationCaseResponse;
  }

  async listCases(
    body: ListModerationCasesRequest,
    moderator: Moderator,
  ): Promise<ListModerationCasesResponse> {
    const response = await this.list(body, moderator.token);
    expect(response.status(), await response.text()).toBe(200);
    expect(response.headers()["cache-control"]).toBe("no-store");
    return (await response.json()) as ListModerationCasesResponse;
  }

  /** Every case of the filtered list whose last activity is not before
   * `since`, which is as far as a test has to read to find its own cases in a
   * list that other tests add to. */
  async casesSince(
    filters: ListModerationCasesRequest,
    since: string,
    moderator: Moderator,
  ): Promise<ModerationCase[]> {
    const cases: ModerationCase[] = [];
    let body: ListModerationCasesRequest = { ...filters, limit: 50 };
    for (;;) {
      const page = await this.listCases(body, moderator);
      cases.push(...page.cases);
      const oldest = page.cases.at(-1);
      if (
        page.next_pagination_key === undefined ||
        oldest === undefined ||
        Date.parse(oldest.last_activity_at) < Date.parse(since)
      ) {
        return cases;
      }
      body = { ...body, pagination_key: page.next_pagination_key };
    }
  }

  async countCases(
    moderator: Moderator,
  ): Promise<CountModerationCasesResponse> {
    const response = await this.count({}, moderator.token);
    expect(response.status(), await response.text()).toBe(200);
    expect(response.headers()["cache-control"]).toBe("no-store");
    return (await response.json()) as CountModerationCasesResponse;
  }
}

/** Asserts that a decision was made. */
export async function expectDecided(response: APIResponse): Promise<void> {
  expect(response.status(), await response.text()).toBe(204);
  expect(response.headers()["cache-control"]).toBe("no-store");
}

/** A user who may write posts and Articles. usa1 sells no paid plan, so the
 * plan is seeded there, where it can be: ind1 completes no signup at once and
 * deu must get no administrator. */
export async function seedAuthor(
  cast: Cast,
  tenant: TestTenant,
  displayName: string,
): Promise<PostUser> {
  const user = await cast.user(tenant, displayName);
  sqlScalarForTenant(
    tenant,
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_billing_interval = 'month',
         subscription_anchor_at = now(),
         subscription_period_start = now(),
         subscription_period_end = now() + interval '1 month'
     WHERE hub_user_did = ${sqlLiteral(user.did)}::uuid;`,
  );
  return user;
}

/** Removes the cases of what these accounts own, with their reports. */
export function cleanupModerationCases(
  tenant: TestTenant,
  ownerDIDs: string[],
): void {
  const owners = ownerDIDs.filter((did) => did !== "");
  if (owners.length === 0) return;
  sqlScalarForTenant(
    tenant,
    `DELETE FROM vetchium.moderation_cases
     WHERE owner_did IN (${owners.map(sqlLiteral).join(", ")});`,
  );
}

/** Removes the cases of a test's Hub users. Call it before `cast.cleanup`. */
export function cleanupCastCases(cast: Cast): void {
  for (const user of cast.users) {
    cleanupModerationCases(user.tenant, [user.did]);
  }
}
