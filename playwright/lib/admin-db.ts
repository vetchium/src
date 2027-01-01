import { execFile, execFileSync, spawn } from "node:child_process";
import {
  createDecipheriv,
  createHash,
  createHmac,
  randomBytes,
} from "node:crypto";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { ciContainer } from "./ci-stack.ts";
import { hubShardSQL, tenantShardSQL } from "./country-shard-sql.ts";
import { type PsqlTarget, psqlSync } from "./psql-sessions.ts";

const repositoryRoot = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../..",
);
const tenantID = "sgp";

function assertOwnedEmail(emailAddress: string): void {
  if (!/^e2e\+[a-z0-9-]+@example\.test$/.test(emailAddress)) {
    throw new Error(
      `refusing database operation for non-test email: ${emailAddress}`,
    );
  }
}

function assertOwnedDomain(domain: string): void {
  if (!/^e2e-[a-z0-9-]+\.example\.test$/.test(domain)) {
    throw new Error(
      `refusing database operation for non-test domain: ${domain}`,
    );
  }
}

function assertOwnedHubEmail(emailAddress: string): void {
  if (
    !/^e2e\+[a-f0-9-]+@(e2e-[a-z0-9-]+\.example\.test|test\.test)$/.test(
      emailAddress,
    )
  ) {
    throw new Error(
      `refusing Hub database operation for non-test email: ${emailAddress}`,
    );
  }
}

export function sqlLiteral(value: string): string {
  return `'${value.replaceAll("'", "''")}'`;
}

export type TestTenant = "deu" | "sgp" | "ind1" | "usa1";

// Parallel tests install and remove audit-failure triggers on the same
// table. Each change takes AccessExclusiveLock on it, and two concurrent
// trigger-and-function drops can deadlock, so every such change first takes
// this transaction-scoped lock (psqlSync runs a multi-statement string as one
// transaction).
export const AUDIT_FAULT_LOCK =
  "SELECT pg_advisory_xact_lock(hashtext('vetchium-e2e-audit-faults'));";

// The partition of audit_events that takes rows written now (UTC month). A
// fault trigger sits on it, not on the partitioned parent: a trigger change on
// the parent locks every partition and deadlocks with concurrent audit writes.
export function auditFaultTable(): string {
  return `vetchium.audit_events_${new Date().toISOString().slice(0, 7).replace("-", "_")}`;
}

/**
 * A psql session on a tenant database that stays open between statements, so
 * a test can hold a lock while an API request waits on it, then commit.
 */
export interface HeldTenantSession {
  /** The session's backend pid, to find requests blocked on it. */
  pid: number;
  /** Runs `sql` and resolves once psql has finished it. */
  run(sql: string): Promise<void>;
  /** Ends the session; a transaction still open is rolled back. */
  close(): Promise<void>;
}

export async function openTenantSession(
  tenant: TestTenant,
): Promise<HeldTenantSession> {
  const session = spawn(
    "docker",
    [
      "exec",
      "-i",
      ciContainer(`db-${tenant}`),
      "env",
      "PGPASSWORD=pgpassword",
      "psql",
      "-X",
      "-q",
      "-A",
      "-t",
      "-U",
      "pguser",
      "-d",
      "tenant_db",
      "-v",
      "ON_ERROR_STOP=1",
    ],
    { cwd: repositoryRoot, stdio: ["pipe", "pipe", "pipe"] },
  );
  let stdout = "";
  let stderr = "";
  session.stdout.setEncoding("utf8");
  session.stderr.setEncoding("utf8");
  session.stdout.on("data", (chunk: string) => {
    stdout += chunk;
  });
  session.stderr.on("data", (chunk: string) => {
    stderr += chunk;
  });
  const exited = new Promise<number | null>((resolvePromise) => {
    session.once("exit", resolvePromise);
  });
  const run = (sql: string): Promise<string> => {
    const marker = `held_session_${randomBytes(8).toString("hex")}`;
    const start = stdout.length;
    session.stdin.write(`${sql}\nSELECT '${marker}';\n`);
    return new Promise((resolvePromise, reject) => {
      const timeout = setTimeout(() => {
        cleanup();
        reject(new Error(`held SQL session timed out: ${stderr}`));
      }, 30_000);
      const onData = () => {
        const index = stdout.indexOf(marker, start);
        if (index >= 0) {
          cleanup();
          resolvePromise(stdout.slice(start, index).trim());
        }
      };
      const onExit = () => {
        cleanup();
        reject(new Error(`held SQL session exited: ${stderr}`));
      };
      const cleanup = () => {
        clearTimeout(timeout);
        session.stdout.off("data", onData);
        session.off("exit", onExit);
      };
      session.stdout.on("data", onData);
      session.once("exit", onExit);
    });
  };
  const pid = Number(await run("SELECT pg_backend_pid();"));
  return {
    pid,
    run: async (sql) => {
      await run(sql);
    },
    close: async () => {
      session.stdin.end();
      await exited;
    },
  };
}

function tenantDatabase(tenant: TestTenant): PsqlTarget {
  return {
    container: ciContainer(`db-${tenant}`),
    user: "pguser",
    password: "pgpassword",
    database: "tenant_db",
  };
}

export function sqlScalarForTenant(tenant: TestTenant, sql: string): string {
  return psqlSync(tenantDatabase(tenant), sql).trim();
}

export function globalSQLScalar(sql: string): string {
  return psqlSync(
    {
      container: ciContainer("global-db"),
      user: "global_pguser",
      password: "global_pgpassword",
      database: "global_db",
    },
    sql,
  ).trim();
}

function dockerExec(service: string, args: string[]): string {
  return execFileSync("docker", ["exec", ciContainer(service), ...args], {
    encoding: "utf8",
  }).trim();
}

function dockerExecAsync(
  service: string,
  args: string[],
  timeout = 10_000,
): Promise<string> {
  return new Promise((resolvePromise, reject) => {
    execFile(
      "docker",
      ["exec", ciContainer(service), ...args],
      { encoding: "utf8", timeout },
      (error, stdout, stderr) => {
        if (error !== null) {
          reject(new Error(`${error.message}: ${stderr}`));
          return;
        }
        resolvePromise(stdout.trim());
      },
    );
  });
}

function runMigration(databaseName: string): void {
  if (!/^e2e_migration_[a-f0-9]{32}$/.test(databaseName)) {
    throw new Error(
      `refusing to migrate unsafe test database: ${databaseName}`,
    );
  }
  execFileSync(
    "docker",
    [
      "compose",
      "-f",
      resolve(repositoryRoot, "docker-compose-ci.json"),
      "run",
      "--rm",
      "--no-deps",
      "-e",
      `GOOSE_DBSTRING=postgres://pguser:pgpassword@db-sgp:5432/${databaseName}?sslmode=disable`,
      "migrate-sgp",
      "up",
    ],
    { cwd: repositoryRoot, encoding: "utf8" },
  );
}

export async function credentialRefreshPruneRace(): Promise<{
  freshIdempotencyRows: number;
  freshPasswordResets: number;
  prunedIdempotencyRows: number;
  prunedPasswordResets: number;
}> {
  const databaseName = `e2e_migration_${randomBytes(16).toString("hex")}`;
  const marker = `refresh_ready_${randomBytes(8).toString("hex")}`;
  dockerExec("db-sgp", [
    "env",
    "PGPASSWORD=pgpassword",
    "createdb",
    "-U",
    "pguser",
    databaseName,
  ]);
  let sessionExited = false;
  const session = spawn(
    "docker",
    [
      "exec",
      "-i",
      ciContainer("db-sgp"),
      "env",
      "PGPASSWORD=pgpassword",
      "psql",
      "-X",
      "-q",
      "-A",
      "-t",
      "-U",
      "pguser",
      "-d",
      databaseName,
      "-v",
      "ON_ERROR_STOP=1",
    ],
    { cwd: repositoryRoot, stdio: ["pipe", "pipe", "pipe"] },
  );
  let stdout = "";
  let stderr = "";
  session.stdout.setEncoding("utf8");
  session.stderr.setEncoding("utf8");
  session.stdout.on("data", (chunk: string) => {
    stdout += chunk;
  });
  session.stderr.on("data", (chunk: string) => {
    stderr += chunk;
  });
  const exited = new Promise<void>((resolvePromise, reject) => {
    session.once("error", reject);
    session.once("exit", (code) => {
      sessionExited = true;
      if (code === 0) resolvePromise();
      else reject(new Error(`refresh SQL session exited ${code}: ${stderr}`));
    });
  });
  try {
    runMigration(databaseName);
    const ready = new Promise<void>((resolvePromise, reject) => {
      const timeout = setTimeout(
        () =>
          reject(
            new Error(
              `refresh SQL session did not become ready: ${stdout} ${stderr}`,
            ),
          ),
        10_000,
      );
      const onData = () => {
        if (stdout.includes(marker)) {
          clearTimeout(timeout);
          session.stdout.off("data", onData);
          resolvePromise();
        }
      };
      session.stdout.on("data", onData);
      session.once("exit", () => {
        clearTimeout(timeout);
        reject(new Error(`refresh SQL session exited before ready: ${stderr}`));
      });
    });
    session.stdin.write(`
      INSERT INTO vetchium.admin_users (
        email_address, display_name, password_hash
      ) VALUES ('race@example.test', 'Race Admin', 'unused-test-hash');
      BEGIN;
      INSERT INTO vetchium.admin_password_reset_tokens (
        admin_user_id, token_hash, created_at, expires_at
      ) SELECT admin_user_id, decode(repeat('11', 32), 'hex'),
          now() - interval '2 hours', now() - interval '1 hour'
        FROM vetchium.admin_users WHERE email_address = 'race@example.test';
      INSERT INTO vetchium.idempotency_ledger (
        country_shard_id, operation, binding_id, idempotency_key,
        request_digest, created_at, expires_at
      ) VALUES (
        0, 'admin:race-probe', 'race-binding', 'e2e-race-probe-key-000001',
        decode(repeat('33', 32), 'hex'),
        now() - interval '2 hours', now() - interval '1 hour'
      );
      COMMIT;
      BEGIN;
      SELECT admin_password_reset_token_id
      FROM vetchium.admin_password_reset_tokens
      WHERE token_hash = decode(repeat('11', 32), 'hex')
      FOR UPDATE;
      SELECT operation
      FROM vetchium.idempotency_ledger
      WHERE operation = 'admin:race-probe'
      FOR UPDATE;
      UPDATE vetchium.admin_password_reset_tokens
      SET token_hash = decode(repeat('22', 32), 'hex'),
          created_at = now(), expires_at = now() + interval '30 minutes'
      WHERE token_hash = decode(repeat('11', 32), 'hex');
      DELETE FROM vetchium.idempotency_ledger
      WHERE operation = 'admin:race-probe';
      INSERT INTO vetchium.idempotency_ledger (
        country_shard_id, operation, binding_id, idempotency_key,
        request_digest, expires_at
      ) VALUES (
        0, 'admin:race-probe', 'race-binding', 'e2e-race-probe-key-000001',
        decode(repeat('44', 32), 'hex'), now() + interval '1 hour'
      );
      SELECT '${marker}';
    `);
    await ready;

    const pruneResult = await dockerExecAsync("db-sgp", [
      "env",
      "PGPASSWORD=pgpassword",
      "psql",
      "-U",
      "pguser",
      "-d",
      databaseName,
      "-v",
      "ON_ERROR_STOP=1",
      "-Atqc",
      `
        WITH reset_candidates AS MATERIALIZED (
          SELECT admin_password_reset_token_id
          FROM vetchium.admin_password_reset_tokens
          WHERE expires_at <= now() OR consumed_at IS NOT NULL
          ORDER BY COALESCE(consumed_at, expires_at)
          FOR UPDATE SKIP LOCKED
          LIMIT 1000
        ), reset_deleted AS (
          DELETE FROM vetchium.admin_password_reset_tokens AS reset
          USING reset_candidates AS candidate
          WHERE reset.admin_password_reset_token_id =
            candidate.admin_password_reset_token_id
          RETURNING 1
        ), idempotency_candidates AS MATERIALIZED (
          SELECT operation, binding_id, idempotency_key
          FROM vetchium.idempotency_ledger
          WHERE expires_at <= now()
          ORDER BY expires_at
          FOR UPDATE SKIP LOCKED
          LIMIT 1000
        ), idempotency_deleted AS (
          DELETE FROM vetchium.idempotency_ledger AS ledger
          USING idempotency_candidates AS candidate
          WHERE ledger.operation = candidate.operation
            AND ledger.binding_id = candidate.binding_id
            AND ledger.idempotency_key = candidate.idempotency_key
          RETURNING 1
        )
        SELECT
          (SELECT count(*) FROM reset_deleted)::text || '|' ||
          (SELECT count(*) FROM idempotency_deleted)::text;
      `,
    ]);
    session.stdin.write("COMMIT;\n\\q\n");
    await exited;

    const freshResult = dockerExec("db-sgp", [
      "env",
      "PGPASSWORD=pgpassword",
      "psql",
      "-U",
      "pguser",
      "-d",
      databaseName,
      "-Atqc",
      `
        SELECT
          (SELECT count(*) FROM vetchium.admin_password_reset_tokens
            WHERE token_hash = decode(repeat('22', 32), 'hex')
              AND expires_at > now())::text || '|' ||
          (SELECT count(*) FROM vetchium.idempotency_ledger
            WHERE operation = 'admin:race-probe'
              AND request_digest = decode(repeat('44', 32), 'hex')
              AND expires_at > now())::text;
      `,
    ]);
    const [prunedPasswordResets, prunedIdempotencyRows] = pruneResult
      .split("|")
      .map(Number);
    const [freshPasswordResets, freshIdempotencyRows] = freshResult
      .split("|")
      .map(Number);
    if (
      prunedPasswordResets === undefined ||
      prunedIdempotencyRows === undefined ||
      freshPasswordResets === undefined ||
      freshIdempotencyRows === undefined
    ) {
      throw new Error(
        `invalid prune race results: ${pruneResult}; ${freshResult}`,
      );
    }
    return {
      freshIdempotencyRows,
      freshPasswordResets,
      prunedIdempotencyRows,
      prunedPasswordResets,
    };
  } finally {
    if (!sessionExited) {
      session.stdin.write("ROLLBACK;\n\\q\n");
      await exited.catch(() => {});
    }
    dockerExec("db-sgp", [
      "env",
      "PGPASSWORD=pgpassword",
      "dropdb",
      "-U",
      "pguser",
      "--force",
      databaseName,
    ]);
  }
}

async function waitForDatabaseLockWaiters(
  databaseName: string,
  applicationNames: string[],
): Promise<void> {
  const deadline = Date.now() + 10_000;
  while (Date.now() < deadline) {
    const count = Number(
      dockerExec("db-sgp", [
        "env",
        "PGPASSWORD=pgpassword",
        "psql",
        "-U",
        "pguser",
        "-d",
        "postgres",
        "-Atqc",
        `
          SELECT count(*)
          FROM pg_stat_activity
          WHERE datname = ${sqlLiteral(databaseName)}
            AND application_name IN (
              ${applicationNames.map(sqlLiteral).join(", ")}
            )
            AND wait_event_type = 'Lock';
        `,
      ]),
    );
    if (count === applicationNames.length) return;
    await new Promise((resolvePromise) => setTimeout(resolvePromise, 50));
  }
  throw new Error(
    "login creation statements did not reach the credential locks",
  );
}

export async function stalePasswordLoginCreationRace(): Promise<{
  challengesCreated: number;
  sessionsCreated: number;
}> {
  const databaseName = `e2e_migration_${randomBytes(16).toString("hex")}`;
  const marker = `password_changed_${randomBytes(8).toString("hex")}`;
  const directApplication = `e2e_direct_${randomBytes(8).toString("hex")}`;
  const totpApplication = `e2e_totp_${randomBytes(8).toString("hex")}`;
  dockerExec("db-sgp", [
    "env",
    "PGPASSWORD=pgpassword",
    "createdb",
    "-U",
    "pguser",
    databaseName,
  ]);
  runMigration(databaseName);

  let changeExited = false;
  const change = spawn(
    "docker",
    [
      "exec",
      "-i",
      ciContainer("db-sgp"),
      "env",
      "PGPASSWORD=pgpassword",
      "psql",
      "-X",
      "-q",
      "-A",
      "-t",
      "-U",
      "pguser",
      "-d",
      databaseName,
      "-v",
      "ON_ERROR_STOP=1",
    ],
    { cwd: repositoryRoot, stdio: ["pipe", "pipe", "pipe"] },
  );
  let stdout = "";
  let stderr = "";
  change.stdout.setEncoding("utf8");
  change.stderr.setEncoding("utf8");
  change.stdout.on("data", (chunk: string) => {
    stdout += chunk;
  });
  change.stderr.on("data", (chunk: string) => {
    stderr += chunk;
  });
  const exited = new Promise<void>((resolvePromise, reject) => {
    change.once("error", reject);
    change.once("exit", (code) => {
      changeExited = true;
      if (code === 0) resolvePromise();
      else
        reject(
          new Error(`password-change SQL session exited ${code}: ${stderr}`),
        );
    });
  });
  try {
    const changed = new Promise<void>((resolvePromise, reject) => {
      const timeout = setTimeout(
        () =>
          reject(
            new Error(
              `password change did not become ready: ${stdout} ${stderr}`,
            ),
          ),
        10_000,
      );
      const onData = () => {
        if (stdout.includes(marker)) {
          clearTimeout(timeout);
          change.stdout.off("data", onData);
          resolvePromise();
        }
      };
      change.stdout.on("data", onData);
      change.once("exit", () => {
        clearTimeout(timeout);
        reject(new Error(`password change exited before ready: ${stderr}`));
      });
    });
    change.stdin.write(`
      INSERT INTO vetchium.admin_users (
        email_address, display_name, password_hash
      ) VALUES
        ('direct-race@example.test', 'Direct Race', 'verified-old-hash'),
        ('totp-race@example.test', 'TOTP Race', 'verified-old-hash');
      UPDATE vetchium.admin_users
      SET totp_secret_ciphertext = decode('01', 'hex'), totp_enabled = true
      WHERE email_address = 'totp-race@example.test';
      BEGIN;
      UPDATE vetchium.admin_users
      SET password_hash = 'replacement-hash', updated_at = now()
      WHERE email_address IN (
        'direct-race@example.test', 'totp-race@example.test'
      );
      SELECT '${marker}';
    `);
    await changed;

    const psqlPrefix = (applicationName: string) => [
      "env",
      "PGPASSWORD=pgpassword",
      `PGAPPNAME=${applicationName}`,
      "psql",
      "-U",
      "pguser",
      "-d",
      databaseName,
      "-v",
      "ON_ERROR_STOP=1",
      "-Atqc",
    ];
    const directAttempt = dockerExecAsync(
      "db-sgp",
      [
        ...psqlPrefix(directApplication),
        `
        WITH eligible AS (
          UPDATE vetchium.admin_users
          SET last_login_at = now(), updated_at = now()
          WHERE email_address = 'direct-race@example.test'
            AND admin_user_state = 'active'
            AND password_hash = 'verified-old-hash'
            AND NOT totp_enabled
          RETURNING admin_user_id
        ), inserted AS (
          INSERT INTO vetchium.admin_sessions (
            session_token_hash, admin_user_id, expires_at, authenticated_at
          ) SELECT decode(repeat('55', 32), 'hex'), admin_user_id,
              now() + interval '1 hour', now()
            FROM eligible
          RETURNING 1
        )
        SELECT count(*) FROM inserted;
      `,
      ],
      30_000,
    );
    const totpAttempt = dockerExecAsync(
      "db-sgp",
      [
        ...psqlPrefix(totpApplication),
        `
        WITH eligible AS (
          SELECT admin_user_id
          FROM vetchium.admin_users
          WHERE email_address = 'totp-race@example.test'
            AND password_hash = 'verified-old-hash'
            AND admin_user_state = 'active'
            AND totp_enabled
          FOR UPDATE
        ), inserted AS (
          INSERT INTO vetchium.admin_login_challenges (
            admin_user_id, token_hash, expires_at
          ) SELECT admin_user_id, decode(repeat('66', 32), 'hex'),
              now() + interval '5 minutes'
            FROM eligible
          RETURNING 1
        )
        SELECT count(*) FROM inserted;
      `,
      ],
      30_000,
    );

    await waitForDatabaseLockWaiters(databaseName, [
      directApplication,
      totpApplication,
    ]);
    change.stdin.write("COMMIT;\n\\q\n");
    await exited;
    const [directResult, totpResult] = await Promise.all([
      directAttempt,
      totpAttempt,
    ]);
    return {
      sessionsCreated: Number(directResult),
      challengesCreated: Number(totpResult),
    };
  } finally {
    if (!changeExited) {
      change.stdin.write("ROLLBACK;\n\\q\n");
      await exited.catch(() => {});
    }
    dockerExec("db-sgp", [
      "env",
      "PGPASSWORD=pgpassword",
      "dropdb",
      "-U",
      "pguser",
      "--force",
      databaseName,
    ]);
  }
}

export type ReplacedAdminCredential =
  | "login-challenge"
  | "password-reset"
  | "totp-enrollment";

export async function staleCredentialReplacementRace(
  credential: ReplacedAdminCredential,
): Promise<{
  freshCredentialIntact: number;
  oldCredentialAccepted: number;
}> {
  const databaseName = `e2e_migration_${randomBytes(16).toString("hex")}`;
  const marker = `credential_replaced_${randomBytes(8).toString("hex")}`;
  const applicationName = `e2e_${credential.replaceAll("-", "_")}_${randomBytes(6).toString("hex")}`;
  const email = `${credential}@example.test`;
  const oldHash = "11";
  const newHash = "22";
  let setupSQL: string;
  let replacementSQL: string;
  let consumerSQL: string;
  let intactSQL: string;

  switch (credential) {
    case "password-reset":
      setupSQL = `
        INSERT INTO vetchium.admin_password_reset_tokens (
          admin_user_id, token_hash, expires_at
        ) SELECT admin_user_id, decode(repeat('${oldHash}', 32), 'hex'),
            now() + interval '30 minutes'
          FROM vetchium.admin_users WHERE email_address = ${sqlLiteral(email)};
      `;
      replacementSQL = `
        UPDATE vetchium.admin_password_reset_tokens
        SET token_hash = decode(repeat('${newHash}', 32), 'hex'),
            created_at = now(), expires_at = now() + interval '30 minutes'
        WHERE admin_user_id = (
          SELECT admin_user_id FROM vetchium.admin_users
          WHERE email_address = ${sqlLiteral(email)}
        );
      `;
      consumerSQL = `
        SELECT admin_user_id
        FROM vetchium.admin_password_reset_tokens
        WHERE token_hash = decode(repeat('${oldHash}', 32), 'hex')
          AND active AND consumed_at IS NULL AND expires_at > now();
        SELECT admin_user_id FROM vetchium.admin_users
        WHERE email_address = ${sqlLiteral(email)} FOR UPDATE;
        WITH token AS (
          SELECT t.admin_password_reset_token_id, t.admin_user_id
          FROM vetchium.admin_password_reset_tokens AS t
          JOIN vetchium.admin_users AS u USING (admin_user_id)
          WHERE t.token_hash = decode(repeat('${oldHash}', 32), 'hex')
            AND t.active AND t.consumed_at IS NULL AND t.expires_at > now()
            AND u.admin_user_state = 'active'
          FOR UPDATE OF t
        ), updated AS (
          UPDATE vetchium.admin_users
          SET password_hash = 'stale-consumer-password', updated_at = now()
          WHERE admin_user_id = (SELECT admin_user_id FROM token)
          RETURNING admin_user_id
        ), consumed AS (
          UPDATE vetchium.admin_password_reset_tokens
          SET consumed_at = now(), active = false
          WHERE admin_password_reset_token_id = (
            SELECT admin_password_reset_token_id FROM token
          ) AND EXISTS (SELECT 1 FROM updated)
          RETURNING 1
        )
        SELECT count(*) FROM consumed;
      `;
      intactSQL = `
        SELECT count(*)
        FROM vetchium.admin_password_reset_tokens AS t
        JOIN vetchium.admin_users AS u USING (admin_user_id)
        WHERE u.email_address = ${sqlLiteral(email)}
          AND u.password_hash = 'original-password-hash'
          AND t.token_hash = decode(repeat('${newHash}', 32), 'hex')
          AND t.active AND t.consumed_at IS NULL;
      `;
      break;
    case "login-challenge":
      setupSQL = `
        UPDATE vetchium.admin_users
        SET totp_secret_ciphertext = decode('01', 'hex'), totp_enabled = true
        WHERE email_address = ${sqlLiteral(email)};
        INSERT INTO vetchium.admin_login_challenges (
          admin_user_id, token_hash, expires_at
        ) SELECT admin_user_id, decode(repeat('${oldHash}', 32), 'hex'),
            now() + interval '5 minutes'
          FROM vetchium.admin_users WHERE email_address = ${sqlLiteral(email)};
      `;
      replacementSQL = `
        UPDATE vetchium.admin_login_challenges
        SET token_hash = decode(repeat('${newHash}', 32), 'hex'),
            created_at = now(), expires_at = now() + interval '5 minutes'
        WHERE admin_user_id = (
          SELECT admin_user_id FROM vetchium.admin_users
          WHERE email_address = ${sqlLiteral(email)}
        );
      `;
      consumerSQL = `
        SELECT admin_user_id
        FROM vetchium.admin_login_challenges
        WHERE token_hash = decode(repeat('${oldHash}', 32), 'hex')
          AND active AND consumed_at IS NULL AND expires_at > now();
        SELECT admin_user_id FROM vetchium.admin_users
        WHERE email_address = ${sqlLiteral(email)} FOR UPDATE;
        WITH challenge AS (
          SELECT c.admin_login_challenge_id
          FROM vetchium.admin_login_challenges AS c
          JOIN vetchium.admin_users AS u USING (admin_user_id)
          WHERE c.token_hash = decode(repeat('${oldHash}', 32), 'hex')
            AND c.active AND c.consumed_at IS NULL AND c.expires_at > now()
            AND u.admin_user_state = 'active' AND u.totp_enabled
          FOR UPDATE OF c
        ), consumed AS (
          UPDATE vetchium.admin_login_challenges
          SET consumed_at = now(), active = false
          WHERE admin_login_challenge_id IN (
            SELECT admin_login_challenge_id FROM challenge
          )
          RETURNING 1
        )
        SELECT count(*) FROM consumed;
      `;
      intactSQL = `
        SELECT count(*)
        FROM vetchium.admin_login_challenges AS c
        JOIN vetchium.admin_users AS u USING (admin_user_id)
        WHERE u.email_address = ${sqlLiteral(email)}
          AND c.token_hash = decode(repeat('${newHash}', 32), 'hex')
          AND c.active AND c.consumed_at IS NULL;
      `;
      break;
    case "totp-enrollment":
      setupSQL = `
        INSERT INTO vetchium.admin_totp_enrollments (
          admin_user_id, token_hash, secret_ciphertext, expires_at
        ) SELECT admin_user_id, decode(repeat('${oldHash}', 32), 'hex'),
            decode('01', 'hex'), now() + interval '10 minutes'
          FROM vetchium.admin_users WHERE email_address = ${sqlLiteral(email)};
      `;
      replacementSQL = `
        UPDATE vetchium.admin_totp_enrollments
        SET token_hash = decode(repeat('${newHash}', 32), 'hex'),
            secret_ciphertext = decode('02', 'hex'), created_at = now(),
            expires_at = now() + interval '10 minutes'
        WHERE admin_user_id = (
          SELECT admin_user_id FROM vetchium.admin_users
          WHERE email_address = ${sqlLiteral(email)}
        );
      `;
      consumerSQL = `
        SELECT admin_user_id
        FROM vetchium.admin_totp_enrollments
        WHERE token_hash = decode(repeat('${oldHash}', 32), 'hex')
          AND active AND consumed_at IS NULL AND expires_at > now();
        SELECT admin_user_id FROM vetchium.admin_users
        WHERE email_address = ${sqlLiteral(email)} FOR UPDATE;
        WITH enrollment AS (
          SELECT e.admin_totp_enrollment_id, e.admin_user_id,
              e.secret_ciphertext
          FROM vetchium.admin_totp_enrollments AS e
          JOIN vetchium.admin_users AS u USING (admin_user_id)
          WHERE e.token_hash = decode(repeat('${oldHash}', 32), 'hex')
            AND e.active AND e.consumed_at IS NULL AND e.expires_at > now()
            AND u.admin_user_state = 'active' AND NOT u.totp_enabled
          FOR UPDATE OF e
        ), updated AS (
          UPDATE vetchium.admin_users AS u
          SET totp_secret_ciphertext = enrollment.secret_ciphertext,
              totp_enabled = true, updated_at = now()
          FROM enrollment
          WHERE u.admin_user_id = enrollment.admin_user_id
          RETURNING 1
        )
        SELECT count(*) FROM updated;
      `;
      intactSQL = `
        SELECT count(*)
        FROM vetchium.admin_totp_enrollments AS e
        JOIN vetchium.admin_users AS u USING (admin_user_id)
        WHERE u.email_address = ${sqlLiteral(email)} AND NOT u.totp_enabled
          AND e.token_hash = decode(repeat('${newHash}', 32), 'hex')
          AND e.secret_ciphertext = decode('02', 'hex')
          AND e.active AND e.consumed_at IS NULL;
      `;
      break;
  }

  dockerExec("db-sgp", [
    "env",
    "PGPASSWORD=pgpassword",
    "createdb",
    "-U",
    "pguser",
    databaseName,
  ]);
  runMigration(databaseName);
  const replacement = spawn(
    "docker",
    [
      "exec",
      "-i",
      ciContainer("db-sgp"),
      "env",
      "PGPASSWORD=pgpassword",
      "psql",
      "-X",
      "-q",
      "-A",
      "-t",
      "-U",
      "pguser",
      "-d",
      databaseName,
      "-v",
      "ON_ERROR_STOP=1",
    ],
    { cwd: repositoryRoot, stdio: ["pipe", "pipe", "pipe"] },
  );
  let replacementExited = false;
  let stdout = "";
  let stderr = "";
  replacement.stdout.setEncoding("utf8");
  replacement.stderr.setEncoding("utf8");
  replacement.stdout.on("data", (chunk: string) => {
    stdout += chunk;
  });
  replacement.stderr.on("data", (chunk: string) => {
    stderr += chunk;
  });
  const exited = new Promise<void>((resolvePromise, reject) => {
    replacement.once("error", reject);
    replacement.once("exit", (code) => {
      replacementExited = true;
      if (code === 0) resolvePromise();
      else
        reject(new Error(`credential replacement exited ${code}: ${stderr}`));
    });
  });
  try {
    const ready = new Promise<void>((resolvePromise, reject) => {
      const timeout = setTimeout(
        () =>
          reject(
            new Error(
              `credential replacement was not ready: ${stdout} ${stderr}`,
            ),
          ),
        10_000,
      );
      const onData = () => {
        if (stdout.includes(marker)) {
          clearTimeout(timeout);
          replacement.stdout.off("data", onData);
          resolvePromise();
        }
      };
      replacement.stdout.on("data", onData);
      replacement.once("exit", () => {
        clearTimeout(timeout);
        reject(
          new Error(`credential replacement exited before ready: ${stderr}`),
        );
      });
    });
    replacement.stdin.write(`
      INSERT INTO vetchium.admin_users (
        email_address, display_name, password_hash
      ) VALUES (
        ${sqlLiteral(email)}, 'Credential Race', 'original-password-hash'
      );
      ${setupSQL}
      BEGIN;
      UPDATE vetchium.admin_users SET updated_at = now()
      WHERE email_address = ${sqlLiteral(email)};
      ${replacementSQL}
      SELECT '${marker}';
    `);
    await ready;

    const consumer = dockerExecAsync("db-sgp", [
      "env",
      "PGPASSWORD=pgpassword",
      `PGAPPNAME=${applicationName}`,
      "psql",
      "-X",
      "-q",
      "-A",
      "-t",
      "-U",
      "pguser",
      "-d",
      databaseName,
      "-v",
      "ON_ERROR_STOP=1",
      "-c",
      `BEGIN; ${consumerSQL} COMMIT;`,
    ]);
    await waitForDatabaseLockWaiters(databaseName, [applicationName]);
    replacement.stdin.write("COMMIT;\n\\q\n");
    await exited;
    const consumerResult = await consumer;
    const lastResult = consumerResult.trim().split(/\s+/).at(-1);
    return {
      oldCredentialAccepted: Number(lastResult),
      freshCredentialIntact: Number(
        dockerExec("db-sgp", [
          "env",
          "PGPASSWORD=pgpassword",
          "psql",
          "-U",
          "pguser",
          "-d",
          databaseName,
          "-v",
          "ON_ERROR_STOP=1",
          "-Atqc",
          intactSQL,
        ]),
      ),
    };
  } finally {
    if (!replacementExited) {
      replacement.stdin.write("ROLLBACK;\n\\q\n");
      await exited.catch(() => {});
    }
    dockerExec("db-sgp", [
      "env",
      "PGPASSWORD=pgpassword",
      "dropdb",
      "-U",
      "pguser",
      "--force",
      databaseName,
    ]);
  }
}

export function sqlScalar(sql: string): string {
  return sqlScalarForTenant("sgp", sql);
}

export function cleanupAdmin(emailAddress: string): void {
  assertOwnedEmail(emailAddress);
  const email = sqlLiteral(emailAddress);
  sqlScalar(`
    DELETE FROM vetchium.admin_email_outbox WHERE recipient_email_address = ${email};
    DELETE FROM vetchium.admin_invitations WHERE email_address = ${email};
    DELETE FROM vetchium.admin_users WHERE email_address = ${email};
  `);
}

export function createAdminForPendingInvitation(emailAddress: string): void {
  assertOwnedEmail(emailAddress);
  sqlScalar(`
    INSERT INTO vetchium.admin_users (
      email_address, display_name, password_hash
    ) VALUES (
      ${sqlLiteral(emailAddress)}, 'Concurrent Setup', 'unused-test-hash'
    );
  `);
}

export function seedHubSignupDomain(domain: string, tenant: TestTenant): void {
  assertOwnedDomain(domain);
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_signup_domains (domain)
     VALUES (${sqlLiteral(domain)});`,
  );
}

export function cleanupHubSignupDomain(
  domain: string,
  tenant: TestTenant = "sgp",
): void {
  assertOwnedDomain(domain);
  sqlScalarForTenant(
    tenant,
    `DELETE FROM vetchium.hub_signup_domains
     WHERE domain = ${sqlLiteral(domain)};`,
  );
}

export function cleanupHubUser(
  emailAddress: string,
  tenant: TestTenant = "sgp",
): void {
  cleanupHubUsers([emailAddress], tenant);
}

/**
 * cleanupHubUser for several accounts of one tenant in one statement batch.
 *
 * A federation event receiver still applying an event for the user upserts
 * a projection or agency pointer row, then inserts a notice, whose foreign
 * key share-locks the hub_users row. Deleting those rows before hub_users
 * takes the locks in the receiver's order; leaving them to the cascade
 * locks hub_users first and deadlocks with it.
 */
export function cleanupHubUsers(
  emailAddresses: string[],
  tenant: TestTenant = "sgp",
): void {
  if (emailAddresses.length === 0) return;
  for (const emailAddress of emailAddresses) assertOwnedHubEmail(emailAddress);
  const emails = emailAddresses.map(sqlLiteral).join(", ");
  const dids = `(SELECT hub_user_did::text FROM vetchium.hub_users
                 WHERE email_address IN (${emails}))`;
  sqlScalarForTenant(
    tenant,
    `
    DELETE FROM vetchium.audit_events
    WHERE idempotency_key IN (
      SELECT idempotency_key FROM vetchium.hub_signup_completions
      WHERE hub_signup_request_id IN (
        SELECT hub_signup_request_id FROM vetchium.hub_signup_requests
        WHERE email_address IN (${emails})
      )
    );
    DELETE FROM vetchium.hub_signup_completions
    WHERE hub_signup_request_id IN (
      SELECT hub_signup_request_id FROM vetchium.hub_signup_requests
      WHERE email_address IN (${emails})
    );
    DELETE FROM vetchium.hub_email_outbox
    WHERE recipient_email_address IN (${emails});
    DELETE FROM vetchium.hub_signup_requests
    WHERE email_address IN (${emails});
    DELETE FROM vetchium.audit_events
    WHERE entity_type = 'hub_user' AND entity_id IN ${dids};
    DELETE FROM vetchium.audit_events
    WHERE actor_type = 'hub_user' AND actor_id IN ${dids};
    DELETE FROM vetchium.hub_account_email_changes
    WHERE hub_user_did::text IN ${dids};
    DELETE FROM vetchium.federation_operations
    WHERE aggregate_id IN ${dids} OR
          (owner_principal_type = 'hub_user' AND owner_principal_id IN ${dids});
    DELETE FROM vetchium.hub_application_projections
    WHERE hub_user_did::text IN ${dids};
    DELETE FROM vetchium.hub_agency_pointers
    WHERE hub_user_did::text IN ${dids};
    DELETE FROM vetchium.hub_relationships
    WHERE local_hub_user_did::text IN ${dids};
    DELETE FROM vetchium.hub_relationship_copies
    WHERE local_hub_user_did::text IN ${dids};
    DELETE FROM vetchium.hub_users
    WHERE email_address IN (${emails});
    DELETE FROM vetchium.idempotency_ledger
    WHERE binding_id IN (${emails});
  `,
  );
}

/** Seeds one more active session for an already-seeded Hub user, so a test
 * can hold two independent bearer tokens for the same account. */
export function seedHubSession(tenant: TestTenant, hubUserDID: string): string {
  assertHubUserDID(hubUserDID);
  const sessionToken = randomBytes(32).toString("hex");
  const tokenHash = createHash("sha256").update(sessionToken).digest("hex");
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_sessions (
       hub_user_did, session_token_hash, expires_at, country_shard_id
     ) VALUES (
       ${sqlLiteral(hubUserDID)}::uuid, decode(${sqlLiteral(tokenHash)}, 'hex'),
       now() + interval '1 hour',
       ${hubShardSQL(`${sqlLiteral(hubUserDID)}::uuid`)}
     );`,
  );
  return sessionToken;
}

/**
 * Seeds a durable, still-live account email change for a Hub user, as a
 * confirm committed by another request would leave it. `notAfterSQL` sets its
 * reservation deadline; a past deadline makes the next drive cancel it. A
 * replay of confirm finds the change only when `idempotencyKey` and
 * `requestDigestHex` match that replay. cleanupHubUser removes both rows.
 */
export function seedLiveHubEmailChange(
  tenant: TestTenant,
  hubUserDID: string,
  options: {
    idempotencyKey: string;
    requestDigestHex: string;
    notAfterSQL: string;
  },
): string {
  assertHubUserDID(hubUserDID);
  const did = sqlLiteral(hubUserDID);
  return sqlScalarForTenant(
    tenant,
    `WITH operation AS (
       INSERT INTO vetchium.federation_operations (
         operation_id, command_id, kind, target_authority, aggregate_id,
         owner_principal_type, owner_principal_id, idempotency_key,
         request_digest, payload_bytes, expires_at, country_shard_id
       ) VALUES (
         gen_random_uuid(), gen_random_uuid(), 'hub-account-email-change',
         'global-directory', ${did}, 'hub_user', ${did},
         ${sqlLiteral(options.idempotencyKey)},
         decode(${sqlLiteral(options.requestDigestHex)}, 'hex'),
         ''::bytea, now() + interval '7 days', ${hubShardSQL(`${did}::uuid`)}
       )
       RETURNING operation_id
     )
     INSERT INTO vetchium.hub_account_email_changes (
       operation_id, hub_user_did, new_email_address, new_email_digest,
       old_email_digest, confirming_session_id, reserve_command_id,
       finalize_command_id, abandon_command_id, not_after, country_shard_id
     )
     SELECT
       operation.operation_id, ${did}::uuid,
       'e2e+' || gen_random_uuid() || '@seeded-change.example.test',
       sha256(gen_random_uuid()::text::bytea), hub_user.email_digest,
       gen_random_uuid(), gen_random_uuid(), gen_random_uuid(),
       gen_random_uuid(), ${options.notAfterSQL}, hub_user.country_shard_id
     FROM operation
     CROSS JOIN vetchium.hub_users AS hub_user
     WHERE hub_user.hub_user_did = ${did}::uuid
     RETURNING operation_id::text;`,
  );
}

/**
 * Directly seeds a fully active, loggable-in Hub user plus one authenticated
 * session, bypassing the signup-completion saga entirely. The only way to
 * get a real local account on a tenant whose global-coordinator path is
 * deliberately broken in CI (ind1): signup can never reach `completed`
 * there, so a test that needs to call authenticated local endpoints against
 * ind1 (email change, for instance) cannot get one through `signup()`. The
 * digest and password hash are synthetic — nothing exercised through a
 * seeded user reads them back through the global directory or `/login`.
 */
export function seedActiveHubUser(
  tenant: TestTenant,
  emailAddress: string,
  displayName: string,
  profileAlias?: string,
): { hubUserDID: string; handle: string; sessionToken: string } {
  assertOwnedHubEmail(emailAddress);
  const hubUserDID = `018f7e32-7b5a-7d31-8fd0-${randomBytes(6).toString("hex")}`;
  const handle = `${randomBytes(4).toString("hex")}-${randomBytes(6)
    .toString("hex")
    .slice(0, 11)}`;
  const digest = randomBytes(32).toString("hex");
  const sessionToken = randomBytes(32).toString("hex");
  const tokenHash = createHash("sha256").update(sessionToken).digest("hex");
  // One psql call: each costs a blocking docker exec.
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_users (
       hub_user_did, handle, email_address, email_digest, display_name,
       password_hash, resident_country, hub_plan_oid, profile_alias,
       country_shard_id
     ) VALUES (
       ${sqlLiteral(hubUserDID)}::uuid, ${sqlLiteral(handle)},
       ${sqlLiteral(emailAddress)}, decode(${sqlLiteral(digest)}, 'hex'),
       ${sqlLiteral(displayName)}, 'not-a-real-hash', 'US', 'hub-free-tier',
       ${profileAlias === undefined ? "NULL" : sqlLiteral(profileAlias)},
       ${tenantShardSQL(tenant)}
     );
     INSERT INTO vetchium.hub_sessions (
       hub_user_did, session_token_hash, expires_at, country_shard_id
     ) VALUES (
       ${sqlLiteral(hubUserDID)}::uuid, decode(${sqlLiteral(tokenHash)}, 'hex'),
       now() + interval '1 hour', ${tenantShardSQL(tenant)}
     );`,
  );
  return { hubUserDID, handle, sessionToken };
}

/** Browser APIs return only the public handle; tests that inspect database
 * rows keyed by DID resolve it here. */
export function hubUserDIDForHandle(
  handle: string,
  tenant: TestTenant = "sgp",
): string {
  if (!/^[a-z0-9]{8}-[0-9a-hjkmnp-tv-z]{11}$/.test(handle)) {
    throw new Error(`refusing Hub lookup for malformed handle: ${handle}`);
  }
  const did = sqlScalarForTenant(
    tenant,
    `SELECT hub_user_did::text FROM vetchium.hub_users
     WHERE handle = ${sqlLiteral(handle)};`,
  );
  assertHubUserDID(did);
  return did;
}

// The country whose number each CI tenant's test accounts carry.
const SHARD_COUNTRY: Record<string, string> = {
  deu: "DE",
  ind1: "IN",
  sgp: "SG",
  usa1: "US",
};

// Any country: no signup or test account uses the pair.
const ABSENT_TENANT_COUNTRY = "AQ";

const countryShardIDs = new Map<string, number>();

/**
 * The number of a tenant's test accounts in the global directory. A tenant
 * that does not exist, which tests use for one that does not answer, gets its
 * own number here.
 */
export function countryShardID(tenant: string): number {
  const known = countryShardIDs.get(tenant);
  if (known !== undefined) return known;
  const country = SHARD_COUNTRY[tenant];
  if (country === undefined) {
    globalSQLScalar(`
      SET session_replication_role = replica;
      INSERT INTO vetchium.country_shards (data_country, tenant_id)
      VALUES (${sqlLiteral(ABSENT_TENANT_COUNTRY)}, ${sqlLiteral(tenant)})
      ON CONFLICT (data_country, tenant_id) DO NOTHING;
      SET session_replication_role = DEFAULT;
    `);
  }
  const id = Number(
    globalSQLScalar(`
      SELECT country_shard_id::text FROM vetchium.country_shards
      WHERE data_country = ${sqlLiteral(country ?? ABSENT_TENANT_COUNTRY)}
        AND tenant_id = ${sqlLiteral(tenant)};
    `),
  );
  if (!Number.isInteger(id) || id < 101) {
    throw new Error(`no country_shard for tenant ${tenant}`);
  }
  countryShardIDs.set(tenant, id);
  return id;
}

export function removeTestCountryShards(): void {
  const tenants = Object.keys(SHARD_COUNTRY).map(sqlLiteral).join(", ");
  globalSQLScalar(`
    SET session_replication_role = replica;
    DELETE FROM vetchium.country_shards WHERE tenant_id NOT IN (${tenants});
    SET session_replication_role = DEFAULT;
  `);
}

/** The number of an account in its own tenant, or "" when it has no row. */
function ownShard(
  tenant: TestTenant,
  kind: "hub" | "org",
  did: string,
): string {
  const [table, key] =
    kind === "hub" ? ["hub_users", "hub_user_did"] : ["orgs", "org_did"];
  return sqlScalarForTenant(
    tenant,
    `SELECT country_shard_id FROM vetchium.${table}
     WHERE ${key} = ${sqlLiteral(did)}::uuid`,
  );
}

/** The number that a message about an existing account names. */
export function accountCountryShardID(
  tenant: TestTenant,
  kind: "hub" | "org",
  did: string,
): number {
  const own = ownShard(tenant, kind, did);
  if (own === "") throw new Error(`no ${kind} account ${did} in ${tenant}`);
  return Number(own);
}

/**
 * Makes the directory say that an account lives in another tenant. An account
 * never changes its number in the product, so this turns the trigger off.
 */
export function moveGlobalPrincipal(
  kind: "hub" | "org",
  did: string,
  tenant: string,
): void {
  const key = kind === "hub" ? "hub_user_did" : "org_did";
  // Back at its own tenant an account has its own number again, which need not
  // be that of the tenant's default country.
  const own =
    tenant in SHARD_COUNTRY ? ownShard(tenant as TestTenant, kind, did) : "";
  globalSQLScalar(`
    SET session_replication_role = replica;
    UPDATE vetchium.${kind}_principals
    SET country_shard_id = ${own === "" ? countryShardID(tenant) : Number(own)}
    WHERE ${key} = ${sqlLiteral(did)}::uuid;
    SET session_replication_role = DEFAULT;
  `);
  // Tenants keep a looked-up number for ever, so drop the copies too.
  for (const holder of Object.keys(SHARD_COUNTRY)) {
    sqlScalarForTenant(
      holder as TestTenant,
      `DELETE FROM vetchium.account_country_shards
       WHERE account_did = ${sqlLiteral(did)}::uuid`,
    );
  }
}

/**
 * Seeds an active global principal homed at `homeTenantID`, reachable through
 * `alias`, without going through signup. Federation tests use it to address a
 * home tenant that signup would never place a real user on. The slug is an
 * alias rather than a handle because a handle slug is permanent by design and
 * could not be cleaned up afterwards.
 */
export function seedGlobalHubPrincipal(
  hubUserDID: string,
  homeTenantID: TestTenant,
  alias: string,
  handle?: string,
): void {
  assertHubUserDID(hubUserDID);
  let handleInsert = "";
  if (handle) {
    handleInsert = `
    INSERT INTO vetchium.hub_profile_slugs (slug, hub_user_did, kind)
    VALUES (${sqlLiteral(handle)}, ${sqlLiteral(hubUserDID)}, 'handle')
    ON CONFLICT (slug) DO NOTHING;
    `;
  }
  globalSQLScalar(`
    INSERT INTO vetchium.hub_principals (
      hub_user_did, country_shard_id, state,
      directory_version, provisioning_operation_id, activated_at
    ) VALUES (
      ${sqlLiteral(hubUserDID)}, ${countryShardID(homeTenantID)}, 'active', 1,
      gen_random_uuid(), now()
    );
    INSERT INTO vetchium.hub_profile_slugs (slug, hub_user_did, kind)
    VALUES (${sqlLiteral(alias)}, ${sqlLiteral(hubUserDID)}, 'alias');
    ${handleInsert}
  `);
}

export function cleanupGlobalHubPrincipal(
  hubUserDID: string,
  alias: string,
  handle?: string,
): void {
  cleanupGlobalHubPrincipals([{ hubUserDID, alias, handle }]);
}

/** cleanupGlobalHubPrincipal for several principals in one statement batch. */
export function cleanupGlobalHubPrincipals(
  principals: Array<{
    hubUserDID: string;
    alias: string;
    handle?: string | undefined;
  }>,
): void {
  if (principals.length === 0) return;
  for (const principal of principals) assertHubUserDID(principal.hubUserDID);
  const slugs = principals
    .flatMap((principal) =>
      principal.handle
        ? [principal.alias, principal.handle]
        : [principal.alias],
    )
    .map(sqlLiteral)
    .join(", ");
  const dids = principals
    .map((principal) => sqlLiteral(principal.hubUserDID))
    .join(", ");
  globalSQLScalar(`
    SET session_replication_role = replica;
    DELETE FROM vetchium.hub_profile_slugs WHERE slug IN (${slugs});
    DELETE FROM vetchium.hub_principals WHERE hub_user_did IN (${dids});
    SET session_replication_role = DEFAULT;
  `);
}

export function globalHubPrincipal(hubUserDID: string): {
  handle: string;
  homeTenantID: string;
  state: "provisioning" | "active";
} {
  assertHubUserDID(hubUserDID);
  const value = globalSQLScalar(`
    SELECT json_build_object(
      'handle', slug.slug,
      'homeTenantID', shard.tenant_id,
      'state', principal.state
    )::text
    FROM vetchium.hub_principals AS principal
    JOIN vetchium.country_shards AS shard
      ON shard.country_shard_id = principal.country_shard_id
    JOIN vetchium.hub_profile_slugs AS slug
      ON slug.hub_user_did = principal.hub_user_did
      AND slug.kind = 'handle'
    WHERE principal.hub_user_did = ${sqlLiteral(hubUserDID)};
  `);
  if (value === "")
    throw new Error(`global principal not found: ${hubUserDID}`);
  return JSON.parse(value) as {
    handle: string;
    homeTenantID: string;
    state: "provisioning" | "active";
  };
}

export function cleanupHubAliasClaim(hubUserDID: string): void {
  assertHubUserDID(hubUserDID);
  globalSQLScalar(`
    WITH removed AS (
      DELETE FROM vetchium.hub_profile_slugs
      WHERE hub_user_did = ${sqlLiteral(hubUserDID)} AND kind = 'alias'
      RETURNING hub_user_did
    )
    UPDATE vetchium.hub_principals AS principal
    SET alias_revision = alias_revision + 1,
        directory_version = directory_version + 1,
        updated_at = now()
    WHERE principal.hub_user_did IN (SELECT hub_user_did FROM removed);
  `);
}

export function ageHubSession(token: string): void {
  if (!/^(?:[0-9a-f]{64}|[A-Za-z0-9_-]{43})$/.test(token)) {
    throw new Error("refusing to age a malformed Hub session token");
  }
  const tokenHash = createHash("sha256").update(token).digest("hex");
  sqlScalar(`
    UPDATE vetchium.hub_sessions
    SET created_at = now() - interval '7 minutes',
        authenticated_at = now() - interval '6 minutes'
    WHERE session_token_hash = decode('${tokenHash}', 'hex');
  `);
}

export function setHubUserState(
  emailAddress: string,
  state: "active" | "disabled",
): void {
  assertOwnedHubEmail(emailAddress);
  sqlScalar(`
    UPDATE vetchium.hub_users
    SET hub_user_state = ${sqlLiteral(state)}, updated_at = now()
    WHERE email_address = ${sqlLiteral(emailAddress)};
  `);
}

export function cleanupAdminIdempotency(keys: Iterable<string>): void {
  const uniqueKeys = [...new Set(keys)];
  if (uniqueKeys.length === 0) return;
  for (const key of uniqueKeys) {
    if (!/^e2e-[A-Za-z0-9_-]{22,124}$/.test(key)) {
      throw new Error(`refusing to delete non-test idempotency key: ${key}`);
    }
  }
  sqlScalar(`
    DELETE FROM vetchium.idempotency_ledger
    WHERE idempotency_key IN (${uniqueKeys.map(sqlLiteral).join(", ")});
  `);
}

export function cleanupHubIdempotency(
  keys: Iterable<string>,
  tenant: TestTenant = "sgp",
): void {
  const values = [...new Set(keys)];
  if (values.length === 0) return;
  for (const key of values) assertHubIdempotencyKey(key);
  sqlScalarForTenant(
    tenant,
    `DELETE FROM vetchium.idempotency_ledger WHERE idempotency_key IN (${values.map(sqlLiteral).join(", ")});`,
  );
}

export interface AuditEvent {
  audit_event_id: string;
  tenant_id: string;
  action: string;
  entity_type: string;
  entity_id: string;
  actor_type: string;
  actor_id: string | null;
  source: string;
  idempotency_key: string | null;
  payload: Record<string, unknown>;
  created_at: string;
}

function parseAuditEvents(value: string): AuditEvent[] {
  const parsed: unknown = JSON.parse(value);
  if (!Array.isArray(parsed)) {
    throw new Error("audit-event query did not return an array");
  }
  return parsed as AuditEvent[];
}

function auditEventJSON(where: string): AuditEvent[] {
  return auditEventJSONForTenant("sgp", where);
}

export function auditEventJSONForTenant(
  tenant: TestTenant,
  where: string,
): AuditEvent[] {
  const value = sqlScalarForTenant(
    tenant,
    `
    SELECT COALESCE(
      jsonb_agg(
        jsonb_build_object(
          'audit_event_id', audit_event_id,
          'tenant_id', tenant_id,
          'action', action,
          'entity_type', entity_type,
          'entity_id', entity_id,
          'actor_type', actor_type,
          'actor_id', actor_id,
          'source', source,
          'idempotency_key', idempotency_key,
          'payload', payload,
          'created_at', created_at
        ) ORDER BY created_at, audit_event_id
      ),
      '[]'::jsonb
    )::text
    FROM vetchium.audit_events
    WHERE ${where};
  `,
  );
  return parseAuditEvents(value);
}

function assertHubAuditAction(action: string): void {
  if (!/^hub\.[a-z0-9.-]+$/.test(action)) {
    throw new Error(
      `refusing to inspect malformed Hub audit action: ${action}`,
    );
  }
}

function assertAdminAuditAction(action: string): void {
  if (!/^admin\.[a-z0-9.-]+$/.test(action)) {
    throw new Error(
      `refusing to inspect malformed Admin audit action: ${action}`,
    );
  }
}

// Audited entities are identified by their random version 4 identifier,
// whether that is an administrator, a Hub signup domain, or anything later.
function assertAuditEntityID(entityID: string): void {
  if (
    !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(
      entityID,
    )
  ) {
    throw new Error(
      `refusing to inspect malformed audit entity ID: ${entityID}`,
    );
  }
}

function assertAdminUserID(adminUserID: string): void {
  if (
    !/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(
      adminUserID,
    )
  ) {
    throw new Error(
      `refusing to inspect malformed Admin user ID: ${adminUserID}`,
    );
  }
}

function assertHubUserDID(hubUserDID: string): void {
  if (
    !/^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/.test(
      hubUserDID,
    )
  ) {
    throw new Error(
      `refusing to inspect malformed Hub user DID: ${hubUserDID}`,
    );
  }
}

function assertHubIdempotencyKey(key: string): void {
  if (!/^e2e-[A-Za-z0-9_-]{22,124}$/.test(key)) {
    throw new Error(
      `refusing to inspect malformed Hub idempotency key: ${key}`,
    );
  }
}

function assertAdminIdempotencyKey(key: string): void {
  if (!/^e2e-[A-Za-z0-9_-]{22,124}$/.test(key)) {
    throw new Error(
      `refusing to inspect malformed Admin idempotency key: ${key}`,
    );
  }
}

export function adminAuditEventsByIdempotencyKey(key: string): AuditEvent[] {
  assertAdminIdempotencyKey(key);
  return auditEventJSON(`idempotency_key = ${sqlLiteral(key)}`);
}

export function adminAuditEventsForActor(
  adminUserID: string,
  action: string,
): AuditEvent[] {
  assertAdminUserID(adminUserID);
  assertAdminAuditAction(action);
  return auditEventJSON(
    `actor_id = ${sqlLiteral(adminUserID)} AND action = ${sqlLiteral(action)}`,
  );
}

export function adminAuditEventsForEntity(
  entityID: string,
  action: string,
): AuditEvent[] {
  assertAuditEntityID(entityID);
  assertAdminAuditAction(action);
  return auditEventJSON(
    `entity_id = ${sqlLiteral(entityID)} AND action = ${sqlLiteral(action)}`,
  );
}

export function adminPasswordHash(emailAddress: string): string {
  assertOwnedEmail(emailAddress);
  return sqlScalar(`
    SELECT password_hash
    FROM vetchium.admin_users
    WHERE email_address = ${sqlLiteral(emailAddress)};
  `);
}

export function adminInvitationArtifactCounts(
  emailAddress: string,
  key: string,
): {
  auditEvents: number;
  idempotencyRows: number;
  invitations: number;
  outboxItems: number;
} {
  assertOwnedEmail(emailAddress);
  assertAdminIdempotencyKey(key);
  const value = sqlScalar(`
    SELECT
      (SELECT count(*) FROM vetchium.audit_events
        WHERE idempotency_key = ${sqlLiteral(key)})::text || '|' ||
      (SELECT count(*) FROM vetchium.idempotency_ledger
        WHERE idempotency_key = ${sqlLiteral(key)})::text || '|' ||
      (SELECT count(*) FROM vetchium.admin_invitations
        WHERE email_address = ${sqlLiteral(emailAddress)})::text || '|' ||
      (SELECT count(*) FROM vetchium.admin_email_outbox
        WHERE recipient_email_address = ${sqlLiteral(emailAddress)})::text;
  `);
  const [auditEvents, idempotencyRows, invitations, outboxItems] = value
    .split("|")
    .map(Number);
  if (
    auditEvents === undefined ||
    idempotencyRows === undefined ||
    invitations === undefined ||
    outboxItems === undefined
  ) {
    throw new Error(`invalid Admin invitation artifact counts: ${value}`);
  }
  return { auditEvents, idempotencyRows, invitations, outboxItems };
}

export function installAdminAuditInsertFailure(match: {
  action: string;
  actorID?: string;
  idempotencyKey?: string;
}): () => void {
  assertAdminAuditAction(match.action);
  if (match.actorID !== undefined) assertAdminUserID(match.actorID);
  if (match.idempotencyKey !== undefined) {
    assertAdminIdempotencyKey(match.idempotencyKey);
  }
  if (match.actorID === undefined && match.idempotencyKey === undefined) {
    throw new Error("audit failure must be scoped to a test-owned identifier");
  }

  const suffix = randomBytes(8).toString("hex");
  const functionName = `e2e_fail_admin_audit_${suffix}`;
  const triggerName = `e2e_fail_admin_audit_${suffix}`;
  const predicates = [`NEW.action = ${sqlLiteral(match.action)}`];
  if (match.actorID !== undefined) {
    predicates.push(`NEW.actor_id = ${sqlLiteral(match.actorID)}`);
  }
  if (match.idempotencyKey !== undefined) {
    predicates.push(
      `NEW.idempotency_key = ${sqlLiteral(match.idempotencyKey)}`,
    );
  }
  sqlScalar(`
    ${AUDIT_FAULT_LOCK}
    CREATE FUNCTION vetchium.${functionName}()
    RETURNS trigger
    LANGUAGE plpgsql
    AS $function$
    BEGIN
      RAISE EXCEPTION 'injected Admin audit failure';
    END
    $function$;
    CREATE TRIGGER ${triggerName}
    BEFORE INSERT ON ${auditFaultTable()}
    FOR EACH ROW
    WHEN (${predicates.join(" AND ")})
    EXECUTE FUNCTION vetchium.${functionName}();
  `);

  let installed = true;
  return () => {
    if (!installed) return;
    sqlScalar(`
      ${AUDIT_FAULT_LOCK}
      DROP TRIGGER ${triggerName} ON ${auditFaultTable()};
      DROP FUNCTION vetchium.${functionName}();
    `);
    installed = false;
  };
}

export function hubAuditEventsByIdempotencyKey(key: string): AuditEvent[] {
  assertHubIdempotencyKey(key);
  return auditEventJSON(`idempotency_key = ${sqlLiteral(key)}`);
}

export function hubAuditEventsForActor(
  hubUserDID: string,
  action: string,
  tenant: TestTenant = "sgp",
): AuditEvent[] {
  assertHubUserDID(hubUserDID);
  assertHubAuditAction(action);
  return auditEventJSONForTenant(
    tenant,
    `actor_id = ${sqlLiteral(hubUserDID)} AND action = ${sqlLiteral(action)}`,
  );
}

export function hubSessionCount(hubUserDID: string): number {
  assertHubUserDID(hubUserDID);
  return Number(
    sqlScalar(`
      SELECT count(*)::text
      FROM vetchium.hub_sessions
      WHERE hub_user_did = ${sqlLiteral(hubUserDID)}::uuid;
    `),
  );
}

export function hubPasswordHash(emailAddress: string): string {
  assertOwnedHubEmail(emailAddress);
  return sqlScalar(`
    SELECT password_hash
    FROM vetchium.hub_users
    WHERE email_address = ${sqlLiteral(emailAddress)};
  `);
}

export function hubSignupArtifactCounts(
  emailAddress: string,
  key: string,
): {
  auditEvents: number;
  idempotencyRows: number;
  outboxItems: number;
  signupRequests: number;
} {
  assertOwnedHubEmail(emailAddress);
  assertHubIdempotencyKey(key);
  const value = sqlScalar(`
    SELECT
      (SELECT count(*) FROM vetchium.audit_events
        WHERE idempotency_key = ${sqlLiteral(key)})::text || '|' ||
      (SELECT count(*) FROM vetchium.idempotency_ledger
        WHERE idempotency_key = ${sqlLiteral(key)})::text || '|' ||
      (SELECT count(*) FROM vetchium.hub_email_outbox
        WHERE recipient_email_address = ${sqlLiteral(emailAddress)})::text || '|' ||
      (SELECT count(*) FROM vetchium.hub_signup_requests
        WHERE email_address = ${sqlLiteral(emailAddress)})::text;
  `);
  const [auditEvents, idempotencyRows, outboxItems, signupRequests] = value
    .split("|")
    .map(Number);
  if (
    auditEvents === undefined ||
    idempotencyRows === undefined ||
    outboxItems === undefined ||
    signupRequests === undefined
  ) {
    throw new Error(`invalid Hub signup artifact counts: ${value}`);
  }
  return { auditEvents, idempotencyRows, outboxItems, signupRequests };
}

/**
 * What a signup completion request committed. The workers resume the same
 * operation on their own schedule and can take a step before the request does,
 * so `auditActions` counts each action once, whichever of the two recorded it.
 */
export function hubSignupCompletionArtifactCounts(
  emailAddress: string,
  key: string,
): {
  activeSignupRequests: number;
  auditActions: number;
  hubUsers: number;
  idempotencyRows: number;
} {
  assertOwnedHubEmail(emailAddress);
  assertHubIdempotencyKey(key);
  const value = sqlScalar(`
    SELECT
      (SELECT count(*) FROM vetchium.hub_signup_requests
        WHERE email_address = ${sqlLiteral(emailAddress)}
          AND active AND consumed_at IS NULL)::text || '|' ||
      (SELECT count(DISTINCT action) FROM vetchium.audit_events
        WHERE idempotency_key = ${sqlLiteral(key)}
          AND source IN ('hub-api', 'workers'))::text || '|' ||
      (SELECT count(*) FROM vetchium.hub_users
        WHERE email_address = ${sqlLiteral(emailAddress)})::text || '|' ||
      (SELECT count(*) FROM vetchium.idempotency_ledger
        WHERE idempotency_key = ${sqlLiteral(key)})::text;
  `);
  const [activeSignupRequests, auditActions, hubUsers, idempotencyRows] = value
    .split("|")
    .map(Number);
  if (
    activeSignupRequests === undefined ||
    auditActions === undefined ||
    hubUsers === undefined ||
    idempotencyRows === undefined
  ) {
    throw new Error(`invalid Hub signup completion counts: ${value}`);
  }
  return { activeSignupRequests, auditActions, hubUsers, idempotencyRows };
}

/**
 * The durable signup-completion saga's own state for a given signup
 * request's email address, keyed via `hub_signup_requests` since
 * `hub_signup_completions` carries no email column of its own (GU-SIG-004).
 * Used to assert a registered-elsewhere failure left `attempt_count`
 * untouched (it is only ever bumped by handle-collision rotation, a
 * distinct code path) and that no local `hub_users` row was created.
 */
export function hubSignupCompletionState(
  emailAddress: string,
  tenant: TestTenant,
): {
  state: string;
  attemptCount: number;
  failureReason: string | null;
  conflictingHomeTenantID: string | null;
  localAccountCreated: boolean;
} | null {
  assertOwnedHubEmail(emailAddress);
  const value = sqlScalarForTenant(
    tenant,
    `
    SELECT COALESCE(
      (SELECT c.state::text || '|' || c.attempt_count::text || '|' ||
              coalesce(c.failure_reason, '') || '|' ||
              coalesce((SELECT s.tenant_id FROM vetchium.country_shards AS s
                WHERE s.country_shard_id = c.conflicting_country_shard_id),
                '') || '|' ||
              (EXISTS(
                SELECT 1 FROM vetchium.hub_users AS u
                WHERE u.email_address = r.email_address
              ))::text
       FROM vetchium.hub_signup_completions AS c
       JOIN vetchium.hub_signup_requests AS r
         ON r.hub_signup_request_id = c.hub_signup_request_id
       WHERE r.email_address = ${sqlLiteral(emailAddress)}),
      ''
    );
    `,
  );
  if (value === "") return null;
  const [state, attemptCount, failureReason, conflictingHomeTenantID, exists] =
    value.split("|");
  if (state === undefined || attemptCount === undefined) {
    throw new Error(`invalid Hub signup completion state: ${value}`);
  }
  return {
    state,
    attemptCount: Number(attemptCount),
    failureReason: failureReason === "" ? null : (failureReason ?? null),
    conflictingHomeTenantID:
      conflictingHomeTenantID === "" ? null : (conflictingHomeTenantID ?? null),
    localAccountCreated: exists === "t",
  };
}

export function installHubAuditInsertFailure(match: {
  action: string;
  actorID?: string;
  idempotencyKey?: string;
}): () => void {
  assertHubAuditAction(match.action);
  if (match.actorID !== undefined) assertHubUserDID(match.actorID);
  if (match.idempotencyKey !== undefined) {
    assertHubIdempotencyKey(match.idempotencyKey);
  }
  if (match.actorID === undefined && match.idempotencyKey === undefined) {
    throw new Error("audit failure must be scoped to a test-owned identifier");
  }

  const suffix = randomBytes(8).toString("hex");
  const functionName = `e2e_fail_hub_audit_${suffix}`;
  const triggerName = `e2e_fail_hub_audit_${suffix}`;
  const predicates = [`NEW.action = ${sqlLiteral(match.action)}`];
  if (match.actorID !== undefined) {
    predicates.push(`NEW.actor_id = ${sqlLiteral(match.actorID)}`);
  }
  if (match.idempotencyKey !== undefined) {
    predicates.push(
      `NEW.idempotency_key = ${sqlLiteral(match.idempotencyKey)}`,
    );
  }
  sqlScalar(`
    ${AUDIT_FAULT_LOCK}
    CREATE FUNCTION vetchium.${functionName}()
    RETURNS trigger
    LANGUAGE plpgsql
    AS $function$
    BEGIN
      RAISE EXCEPTION 'injected Hub audit failure';
    END
    $function$;
    CREATE TRIGGER ${triggerName}
    BEFORE INSERT ON ${auditFaultTable()}
    FOR EACH ROW
    WHEN (${predicates.join(" AND ")})
    EXECUTE FUNCTION vetchium.${functionName}();
  `);

  let installed = true;
  return () => {
    if (!installed) return;
    sqlScalar(`
      ${AUDIT_FAULT_LOCK}
      DROP TRIGGER ${triggerName} ON ${auditFaultTable()};
      DROP FUNCTION vetchium.${functionName}();
    `);
    installed = false;
  };
}

export function ageAdminInvitation(emailAddress: string): void {
  assertOwnedEmail(emailAddress);
  sqlScalar(`
    UPDATE vetchium.admin_invitations
    SET created_at = now() - interval '2 days',
        expires_at = now() - interval '1 day'
    WHERE email_address = ${sqlLiteral(emailAddress)} AND active;
  `);
}

export function ageSession(token: string): void {
  if (!/^(?:[0-9a-f]{64}|[A-Za-z0-9_-]{43})$/.test(token)) {
    throw new Error("refusing to age a malformed session token");
  }
  const tokenHash = createHash("sha256").update(token).digest("hex");
  sqlScalar(`
    UPDATE vetchium.admin_sessions
    SET authenticated_at = now() - interval '6 minutes'
    WHERE session_token_hash = decode('${tokenHash}', 'hex');
  `);
}

export function ageAdminLastLogin(emailAddress: string): void {
  assertOwnedEmail(emailAddress);
  sqlScalar(`
    UPDATE vetchium.admin_users
    SET last_login_at = timestamp with time zone '2000-01-01 00:00:00+00'
    WHERE email_address = ${sqlLiteral(emailAddress)};
  `);
}

export function adminLastLoginAt(emailAddress: string): number {
  assertOwnedEmail(emailAddress);
  const value = sqlScalar(`
    SELECT extract(epoch FROM last_login_at)::text
    FROM vetchium.admin_users
    WHERE email_address = ${sqlLiteral(emailAddress)};
  `);
  return Number(value) * 1000;
}

export function sessionAndReplayExpiry(
  sessionToken: string,
  operation: string,
  key: string,
): { session: number; replay: number } {
  if (!/^(?:[0-9a-f]{64}|[A-Za-z0-9_-]{43})$/.test(sessionToken)) {
    throw new Error("refusing to inspect a malformed session token");
  }
  if (!/^admin:[a-z-]+$/.test(operation) || !/^e2e-[A-Za-z0-9_-]+$/.test(key)) {
    throw new Error("refusing to inspect malformed idempotency identifiers");
  }
  const tokenHash = createHash("sha256").update(sessionToken).digest("hex");
  const value = sqlScalar(`
    SELECT
      extract(epoch FROM s.expires_at)::text || '|' ||
      extract(epoch FROM i.expires_at)::text
    FROM vetchium.admin_sessions AS s
    CROSS JOIN vetchium.idempotency_ledger AS i
    WHERE s.session_token_hash = decode('${tokenHash}', 'hex')
      AND i.operation = ${sqlLiteral(operation)}
      AND i.idempotency_key = ${sqlLiteral(key)};
  `);
  const parts = value.split("|").map(Number);
  const session = parts[0];
  const replay = parts[1];
  if (
    session === undefined ||
    replay === undefined ||
    !Number.isFinite(session) ||
    !Number.isFinite(replay)
  ) {
    throw new Error("session or replay expiry is unavailable");
  }
  return { session: session * 1000, replay: replay * 1000 };
}

export function adminIdempotencyCiphertextLength(
  operation: string,
  key: string,
): number | undefined {
  if (!/^admin:[a-z-]+$/.test(operation) || !/^e2e-[A-Za-z0-9_-]+$/.test(key)) {
    throw new Error("refusing to inspect malformed idempotency identifiers");
  }
  const value = sqlScalar(`
    SELECT octet_length(response_ciphertext)::text
    FROM vetchium.idempotency_ledger
    WHERE operation = ${sqlLiteral(operation)}
      AND idempotency_key = ${sqlLiteral(key)};
  `);
  return value === "" ? undefined : Number(value);
}

export function expireAdminIdempotency(operation: string, key: string): void {
  if (!/^admin:[a-z-]+$/.test(operation) || !/^e2e-[A-Za-z0-9_-]+$/.test(key)) {
    throw new Error("refusing to expire malformed idempotency identifiers");
  }
  sqlScalar(`
    UPDATE vetchium.idempotency_ledger
    SET created_at = now() - interval '2 minutes',
        expires_at = now() - interval '1 minute'
    WHERE operation = ${sqlLiteral(operation)}
      AND idempotency_key = ${sqlLiteral(key)};
  `);
}

export function seededManagerAdminUserID(tenant: TestTenant = "sgp"): string {
  const adminUserID = sqlScalarForTenant(
    tenant,
    `
    SELECT admin_user_id
    FROM vetchium.admin_users
    WHERE email_address = 'admin@${tenant}.test';
  `,
  ).trim();
  if (adminUserID.length === 0) {
    throw new Error("seeded manager is unavailable");
  }
  return adminUserID;
}

export function createSeededManagerSession(tenant: TestTenant = "sgp"): string {
  // Exercise compatibility with sessions issued before hexadecimal encoding.
  const token = randomBytes(32).toString("base64url");
  const tokenHash = createHash("sha256").update(token).digest("hex");
  const inserted = sqlScalarForTenant(
    tenant,
    `
    INSERT INTO vetchium.admin_sessions (
      admin_user_id, session_token_hash, authenticated_at, expires_at
    )
    SELECT admin_user_id, decode('${tokenHash}', 'hex'), now(), now() + interval '15 minutes'
    FROM vetchium.admin_users
    WHERE email_address = 'admin@${tenant}.test'
      AND EXISTS (
        SELECT 1 FROM vetchium.admin_permissions AS permission
        WHERE permission.admin_user_id = admin_users.admin_user_id
          AND permission.permission = 'admin:manage_users'
      )
    RETURNING admin_session_id;
  `,
  );
  if (inserted.length === 0) throw new Error("seeded manager is unavailable");
  return token;
}

/**
 * The seeded administrator of a tenant no other test touches. A tenant-wide
 * invariant such as keeping one administrator able to manage administrators
 * cannot be exercised where parallel tests create administrators of their own.
 */
export const ISOLATED_TENANT = "deu" satisfies TestTenant;

export function isolatedTenantBaseURL(): string {
  return `http://admin-ui.${ISOLATED_TENANT}.localhost`;
}

/** The permissions stored as grants, without the ones they imply. */
export function seededManagerGrants(tenant: TestTenant): string[] {
  const grants = sqlScalarForTenant(
    tenant,
    `SELECT permission FROM vetchium.admin_permissions AS p
     JOIN vetchium.admin_users AS u USING (admin_user_id)
     WHERE u.email_address = 'admin@${tenant}.test'
     ORDER BY permission;`,
  );
  return grants.length === 0 ? [] : grants.split("\n");
}

function credentialKey(): Buffer {
  const secret = process.env.ADMIN_CREDENTIAL_KEY ?? "dev_admin_credential_key";
  return createHash("sha256")
    .update(`vetchium-admin-credentials\0${tenantID}\0${secret}`)
    .digest();
}

function credentialSubkey(purpose: string): Buffer {
  return createHmac("sha256", credentialKey())
    .update(`vetchium-admin-subkey\0${purpose}`)
    .digest();
}

function decryptPayload(encodedCiphertext: string): Record<string, string> {
  const ciphertext = Buffer.from(
    encodedCiphertext.replaceAll(/\s/g, ""),
    "base64",
  );
  if (ciphertext[0] !== 1) {
    throw new Error("unsupported credential ciphertext version");
  }
  const nonce = ciphertext.subarray(1, 13);
  const authenticationTag = ciphertext.subarray(ciphertext.length - 16);
  const encrypted = ciphertext.subarray(13, ciphertext.length - 16);
  const decipher = createDecipheriv(
    "aes-256-gcm",
    credentialSubkey("outbox"),
    nonce,
  );
  decipher.setAuthTag(authenticationTag);
  const plaintext = Buffer.concat([
    decipher.update(encrypted),
    decipher.final(),
  ]);
  return JSON.parse(plaintext.toString("utf8")) as Record<string, string>;
}

// Two concurrent requests each queue an email, and their outbox timestamps
// are transaction start times, so the newest email can carry a token the
// later commit already replaced. Prefer the email whose token is active.
export function emailCredential(
  emailAddress: string,
  kind: "invitation" | "password-reset",
  property: "invitation_token" | "reset_token",
): string {
  assertOwnedEmail(emailAddress);
  const email = sqlLiteral(emailAddress);
  const ciphertexts = sqlScalar(`
    SELECT encode(payload_ciphertext, 'hex')
    FROM vetchium.admin_email_outbox
    WHERE recipient_email_address = ${email}
      AND kind = ${sqlLiteral(kind)}
    ORDER BY created_at DESC, admin_email_outbox_id DESC;
  `)
    .split("\n")
    .filter((line) => line.length > 0);
  if (ciphertexts.length === 0) {
    throw new Error(`no ${kind} outbox item for ${emailAddress}`);
  }
  const activeHash = sqlScalar(
    kind === "invitation"
      ? `SELECT encode(token_hash, 'hex')
         FROM vetchium.admin_invitations
         WHERE email_address = ${email} AND active;`
      : `SELECT encode(t.token_hash, 'hex')
         FROM vetchium.admin_password_reset_tokens AS t
         JOIN vetchium.admin_users AS u USING (admin_user_id)
         WHERE u.email_address = ${email} AND t.active;`,
  );
  const values = ciphertexts.map((ciphertext) => {
    const value = decryptPayload(
      Buffer.from(ciphertext, "hex").toString("base64"),
    )[property];
    if (value === undefined) {
      throw new Error(`${kind} payload did not contain ${property}`);
    }
    return value;
  });
  return (
    values.find(
      (value) =>
        createHash("sha256").update(value).digest("hex") === activeHash,
    ) ?? (values[0] as string)
  );
}

function decodeBase32(value: string): Buffer {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = "";
  for (const character of value.toUpperCase()) {
    const index = alphabet.indexOf(character);
    if (index < 0) throw new Error("invalid base32 TOTP secret");
    bits += index.toString(2).padStart(5, "0");
  }
  const bytes: number[] = [];
  for (let offset = 0; offset + 8 <= bits.length; offset += 8) {
    bytes.push(Number.parseInt(bits.slice(offset, offset + 8), 2));
  }
  return Buffer.from(bytes);
}

export function currentTOTP(secret: string, timestamp = Date.now()): string {
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(timestamp / 30_000)));
  const digest = createHmac("sha1", decodeBase32(secret))
    .update(counter)
    .digest();
  const offset = (digest.at(-1) ?? 0) & 0x0f;
  const value = (digest.readUInt32BE(offset) & 0x7fffffff) % 1_000_000;
  return value.toString().padStart(6, "0");
}

export function seedPendingHubSignup(
  emailAddress: string,
  token: string,
  tenant: TestTenant,
): void {
  assertOwnedHubEmail(emailAddress);
  if (!/^[0-9a-f]{64}$/.test(token))
    throw new Error("invalid test signup token");
  const hash = createHash("sha256").update(token).digest("hex");
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_signup_requests (email_address, display_name, preferred_language, data_country, token_hash, expires_at, country_shard_id) VALUES (${sqlLiteral(emailAddress)}, 'Pending Signup', 'en-US', 'DE', decode('${hash}', 'hex'), now() + interval '10 minutes', ${tenantShardSQL(tenant)});`,
  );
}

export interface SubscriptionPeriod {
  anchor: Date;
  start: Date;
  end: Date;
}

function subscriptionPeriodSQL(
  did: string,
  period: SubscriptionPeriod,
): string {
  assertHubUserDID(did);
  return `
    UPDATE vetchium.hub_users
    SET subscription_anchor_at = ${sqlLiteral(period.anchor.toISOString())},
        subscription_period_start = ${sqlLiteral(period.start.toISOString())},
        subscription_period_end = ${sqlLiteral(period.end.toISOString())}
    WHERE hub_user_did = ${sqlLiteral(did)}::uuid;
  `;
}

export function setHubSubscriptionPeriod(
  did: string,
  tenant: TestTenant,
  period: SubscriptionPeriod,
): void {
  sqlScalarForTenant(tenant, subscriptionPeriodSQL(did, period));
}

/** Applies several period updates in one psql invocation. */
export function setHubSubscriptionPeriods(
  tenant: TestTenant,
  entries: Array<[string, SubscriptionPeriod]>,
): void {
  sqlScalarForTenant(
    tenant,
    entries
      .map(([did, period]) => subscriptionPeriodSQL(did, period))
      .join("\n"),
  );
}

export function hubSubscriptionAuditEvents(
  did: string,
  tenant: TestTenant,
): AuditEvent[] {
  assertHubUserDID(did);
  return auditEventJSONForTenant(
    tenant,
    `entity_type = 'hub_subscription' AND entity_id = ${sqlLiteral(did)}`,
  );
}

export function cleanupHubSubscriptionAudit(
  did: string,
  tenant: TestTenant = "sgp",
): void {
  assertHubUserDID(did);
  sqlScalarForTenant(
    tenant,
    `DELETE FROM vetchium.audit_events
     WHERE entity_type = 'hub_subscription' AND entity_id = ${sqlLiteral(did)};`,
  );
}

/**
 * Deletes every audit_events row naming did as either the entity or the
 * actor, regardless of entity_type or actor_type, so a test does not need to
 * enumerate every action that can reference a Hub user's DID.
 */
export function cleanupHubUserAuditEvents(
  did: string,
  tenant: TestTenant = "sgp",
): void {
  assertHubUserDID(did);
  sqlScalarForTenant(
    tenant,
    `DELETE FROM vetchium.audit_events
     WHERE entity_id = ${sqlLiteral(did)} OR actor_id = ${sqlLiteral(did)};`,
  );
}

/**
 * Inserts live top-level posts for one author, created now, to fill the
 * 24-hour post cap without 100 API calls. Posts cascade away with the user.
 */
export function insertHubPosts(
  did: string,
  tenant: TestTenant,
  count: number,
): void {
  assertHubUserDID(did);
  if (!Number.isInteger(count) || count < 1) {
    throw new Error(`refusing to insert ${count} posts`);
  }
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_posts (post_id, author_hub_user_did, kind, body,
       country_shard_id)
     SELECT substr(md5(random()::text || n::text) ||
         md5(random()::text || n::text), 1, 40),
       ${sqlLiteral(did)}::uuid, 'post', 'Filler ' || n,
       ${hubShardSQL(`${sqlLiteral(did)}::uuid`)}
     FROM generate_series(1, ${count}) AS n;`,
  );
}

/** Moves one post's creation time back, to close or open the edit window. */
export function moveHubPostCreatedAtBack(
  postID: string,
  tenant: TestTenant,
  minutes: number,
): void {
  if (!/^[0-9a-v]{20}[0-9a-z]{20}$/.test(postID)) {
    throw new Error(`refusing to move a malformed post ID: ${postID}`);
  }
  if (!Number.isInteger(minutes) || minutes < 1) {
    throw new Error(`refusing to move a post back ${minutes} minutes`);
  }
  sqlScalarForTenant(
    tenant,
    `UPDATE vetchium.hub_posts
     SET created_at = created_at - make_interval(mins => ${minutes})
     WHERE post_id = ${sqlLiteral(postID)};`,
  );
}

/**
 * Inserts live reply rows for one author, created now, to fill the 500-reply
 * cap without 500 API calls. They point at no post and cascade away with the
 * user.
 */
export function insertHubReplyTexts(
  did: string,
  tenant: TestTenant,
  count: number,
): void {
  assertHubUserDID(did);
  if (!Number.isInteger(count) || count < 1) {
    throw new Error(`refusing to insert ${count} replies`);
  }
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_reply_texts (
       reply_id, author_hub_user_did, post_owner_hub_user_did,
       post_owner_handle, post_owner_country_shard_id, post_id, body, state,
       country_shard_id)
     SELECT substr(md5(random()::text || n::text) ||
         md5(random()::text || n::text), 1, 40),
       ${sqlLiteral(did)}::uuid, gen_random_uuid(), 'filler',
       ${tenantShardSQL(tenant)},
       substr(md5(random()::text || n::text) ||
         md5(random()::text || n::text), 1, 40),
       'Filler ' || n, 'live', ${hubShardSQL(`${sqlLiteral(did)}::uuid`)}
     FROM generate_series(1, ${count}) AS n;`,
  );
}

/**
 * Adds `count` follows sent in the last hour to the user's follow log, so a
 * test reaches the 200-a-day cap without 200 API calls. They cascade away with
 * the user.
 */
export function insertHubFollowLog(
  did: string,
  tenant: TestTenant,
  count: number,
): void {
  assertHubUserDID(did);
  if (!Number.isInteger(count) || count < 1) {
    throw new Error(`refusing to insert ${count} follow log rows`);
  }
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_follow_log (hub_user_did, followed_at,
       country_shard_id)
     SELECT ${sqlLiteral(did)}::uuid, now() - interval '1 hour',
       ${hubShardSQL(`${sqlLiteral(did)}::uuid`)}
     FROM generate_series(1, ${count});`,
  );
}

/**
 * Gives the user `count` follows of made-up users, so a test reaches the
 * 5,000-follow cap without 5,000 API calls. They cascade away with the user.
 */
export function insertHubFollowingCopies(
  did: string,
  tenant: TestTenant,
  count: number,
): void {
  assertHubUserDID(did);
  if (!Number.isInteger(count) || count < 1) {
    throw new Error(`refusing to insert ${count} follows`);
  }
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_relationship_copies (
       local_hub_user_did, remote_hub_user_did, remote_handle,
       remote_country_shard_id, follow_state, follow_seq, followed_at,
       country_shard_id)
     SELECT ${sqlLiteral(did)}::uuid, gen_random_uuid(), 'filler',
       ${tenantShardSQL(tenant)}, 'following', 1, now(),
       ${hubShardSQL(`${sqlLiteral(did)}::uuid`)}
     FROM generate_series(1, ${count});`,
  );
}

/**
 * Deletes one user's copy of a relationship, as the idle scrub does, so the
 * next follow sends a `follow_seq` the followed user's tenant has passed.
 */
export function deleteHubRelationshipCopy(
  tenant: TestTenant,
  localDID: string,
  remoteDID: string,
): void {
  assertHubUserDID(localDID);
  assertHubUserDID(remoteDID);
  sqlScalarForTenant(
    tenant,
    `DELETE FROM vetchium.hub_relationship_copies
     WHERE local_hub_user_did = ${sqlLiteral(localDID)}::uuid
       AND remote_hub_user_did = ${sqlLiteral(remoteDID)}::uuid;`,
  );
}

function assertPostID(id: string): void {
  if (!/^[0-9a-v]{20}[0-9a-z]{20}$/.test(id)) {
    throw new Error(`refusing a malformed post or reply ID: ${id}`);
  }
}

/** Moves one reply's creation time back in the author's tenant, to close the
 * edit window. */
export function moveHubReplyCreatedAtBack(
  replyID: string,
  tenant: TestTenant,
  minutes: number,
): void {
  assertPostID(replyID);
  if (!Number.isInteger(minutes) || minutes < 1) {
    throw new Error(`refusing to move a reply back ${minutes} minutes`);
  }
  sqlScalarForTenant(
    tenant,
    `UPDATE vetchium.hub_reply_texts
     SET created_at = created_at - make_interval(mins => ${minutes})
     WHERE reply_id = ${sqlLiteral(replyID)};`,
  );
}

/** Moves the post owner's tenant's structure row of one reply back, so the
 * thread shows the reply as older. */
export function moveHubPostReplyCreatedAtBack(
  replyID: string,
  tenant: TestTenant,
  minutes: number,
): void {
  assertPostID(replyID);
  if (!Number.isInteger(minutes) || minutes < 1) {
    throw new Error(`refusing to move a reply back ${minutes} minutes`);
  }
  sqlScalarForTenant(
    tenant,
    `UPDATE vetchium.hub_post_replies
     SET created_at = created_at - make_interval(mins => ${minutes})
     WHERE reply_id = ${sqlLiteral(replyID)};`,
  );
}

export interface HubReplyRow {
  state: string;
  body: string | null;
  revision: number;
}

function replyRow(sql: string, tenant: TestTenant): HubReplyRow | null {
  const value = sqlScalarForTenant(tenant, sql);
  return value === "" ? null : (JSON.parse(value) as HubReplyRow);
}

/** The reply as its author's tenant keeps it (`hub_reply_texts`). */
export function hubReplyText(
  replyID: string,
  tenant: TestTenant,
): HubReplyRow | null {
  assertPostID(replyID);
  return replyRow(
    `SELECT json_build_object('state', state, 'body', body,
       'revision', revision)::text
     FROM vetchium.hub_reply_texts WHERE reply_id = ${sqlLiteral(replyID)};`,
    tenant,
  );
}

/** The reply copy and structure row in the post owner's tenant
 * (`hub_post_replies`). */
export function hubPostReply(
  replyID: string,
  tenant: TestTenant,
): HubReplyRow | null {
  assertPostID(replyID);
  return replyRow(
    `SELECT json_build_object('state', state, 'body', body,
       'revision', revision)::text
     FROM vetchium.hub_post_replies WHERE reply_id = ${sqlLiteral(replyID)};`,
    tenant,
  );
}

/** Moves a removed post's `removed_at` back past the minute that post cleanup
 * waits after a removal (PST-RPL-013), so a test need not wait for it. */
export function moveHubPostRemovedAtBack(
  postID: string,
  tenant: TestTenant,
): void {
  assertPostID(postID);
  sqlScalarForTenant(
    tenant,
    `UPDATE vetchium.hub_posts
     SET removed_at = now() - interval '2 minutes'
     WHERE post_id = ${sqlLiteral(postID)} AND state <> 'live';`,
  );
}

/** How many structure rows the post owner's tenant keeps for a post. */
export function hubPostReplyRowCount(
  postID: string,
  tenant: TestTenant,
): number {
  assertPostID(postID);
  return Number(
    sqlScalarForTenant(
      tenant,
      `SELECT count(*) FROM vetchium.hub_post_replies
       WHERE post_id = ${sqlLiteral(postID)};`,
    ),
  );
}

/** The database's own clock, so tests compute instants on the database's
 * clock rather than the test runner's. */
export function databaseNow(tenant: TestTenant): Date {
  return new Date(
    Number(
      sqlScalarForTenant(tenant, "SELECT extract(epoch FROM now())::text;"),
    ) * 1000,
  );
}

export interface HeldRowLock {
  holderPID: number;
  lockedAt: Date;
  /** Idempotent: does nothing once the session has exited. */
  release: (period?: SubscriptionPeriod) => Promise<void>;
}

export interface HeldOrgRowLock {
  holderPID: number;
  /** Idempotent: does nothing once the session has exited. */
  release: () => Promise<void>;
}

/**
 * Holds a `FOR NO KEY UPDATE` lock on one Hub user's row in a spawned psql
 * session, following the pattern `credentialRefreshPruneRace` uses.
 * `clock_timestamp()` is taken after the lock is granted, so `lockedAt`
 * reflects when the lock actually took effect rather than the transaction's
 * start.
 */
export async function holdHubUserRowLock(
  did: string,
  tenant: TestTenant,
): Promise<HeldRowLock> {
  assertHubUserDID(did);
  const lock = await holdRowLock(
    tenant,
    `SELECT 1 FROM vetchium.hub_users
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid FOR NO KEY UPDATE;`,
  );
  return {
    ...lock,
    release: (period) =>
      lock.release(
        period === undefined ? undefined : subscriptionPeriodSQL(did, period),
      ),
  };
}

/** Holds a `FOR NO KEY UPDATE` lock on one Org's row, as `holdHubUserRowLock`
 * does for a Hub user. */
export async function holdOrgRowLock(
  orgDID: string,
  tenant: TestTenant,
): Promise<HeldOrgRowLock> {
  if (
    !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(
      orgDID,
    )
  ) {
    throw new Error(`refusing to lock malformed Org DID: ${orgDID}`);
  }
  const lock = await holdRowLock(
    tenant,
    `SELECT 1 FROM vetchium.orgs
     WHERE org_did = ${sqlLiteral(orgDID)}::uuid FOR NO KEY UPDATE;`,
  );
  return { holderPID: lock.holderPID, release: () => lock.release() };
}

async function holdRowLock(
  tenant: TestTenant,
  lockStatement: string,
): Promise<{
  holderPID: number;
  lockedAt: Date;
  release: (beforeCommit?: string) => Promise<void>;
}> {
  const session = openLockSession(tenant);
  session.write(`
    BEGIN;
    ${lockStatement}
    SELECT 'locked|' || pg_backend_pid() || '|' ||
      extract(epoch FROM clock_timestamp())::text;
  `);
  const ready = await session.output(
    /^locked\|(\d+)\|(\S+)$/m,
    "row lock session did not become ready",
  );
  return {
    holderPID: Number(ready[1]),
    lockedAt: new Date(Number(ready[2]) * 1000),
    release: session.commit,
  };
}

export interface QueuedAdvisoryLock {
  holderPID: number;
  /** Resolves once the owner's transaction ends and this session holds the
   * lock. */
  acquired: Promise<void>;
  /** Idempotent: does nothing once the session has exited. */
  release: () => Promise<void>;
}

/**
 * Queues a session for the one advisory lock that ownerPID's open transaction
 * holds, and resolves once the session waits behind it. The session takes the
 * lock when that transaction ends, so the owner's next transaction taking the
 * same lock waits until `release`.
 */
export async function queueBehindAdvisoryLock(
  tenant: TestTenant,
  ownerPID: number,
): Promise<QueuedAdvisoryLock> {
  if (!/^\d+$/.test(String(ownerPID))) {
    throw new Error(`invalid owner PID: ${ownerPID}`);
  }
  const session = openLockSession(tenant);
  // \gset fails unless exactly one advisory lock is held, and a bigint key
  // is held as its high and low halves in classid and objid.
  session.write(`
    BEGIN;
    SELECT 'queued|' || pg_backend_pid();
    SELECT (classid::bigint << 32) | objid::bigint AS advisory_key
    FROM pg_locks
    WHERE pid = ${ownerPID} AND locktype = 'advisory' AND granted \\gset
    SELECT pg_advisory_xact_lock(:advisory_key);
    SELECT 'acquired';
  `);
  const queued = await session.output(
    /^queued\|(\d+)$/m,
    "advisory lock session did not start",
  );
  const pid = Number(queued[1]);
  const acquired = session
    .output(/^acquired$/m, "advisory lock was not acquired", 60_000)
    .then(() => undefined);
  // Observed by the poll below until the caller awaits it.
  acquired.catch(() => {});
  const deadline = Date.now() + 15_000;
  while (Date.now() < deadline) {
    if (session.exited()) await acquired;
    const waiting = sqlScalarForTenant(
      tenant,
      `SELECT (${ownerPID} = ANY (pg_blocking_pids(${pid})))::text;`,
    );
    if (waiting === "true") {
      return { holderPID: pid, acquired, release: () => session.commit() };
    }
    await new Promise((resolvePromise) => setTimeout(resolvePromise, 100));
  }
  await session.commit();
  throw new Error(`advisory lock session ${pid} never waited for ${ownerPID}`);
}

/** A psql session that stays in one transaction until `commit`. */
function openLockSession(tenant: TestTenant): {
  write: (sql: string) => void;
  output: (
    pattern: RegExp,
    failure: string,
    timeoutMS?: number,
  ) => Promise<RegExpMatchArray>;
  exited: () => boolean;
  /** Idempotent: does nothing once the session has exited. */
  commit: (beforeCommit?: string) => Promise<void>;
} {
  const session = spawn(
    "docker",
    [
      "exec",
      "-i",
      ciContainer(`db-${tenant}`),
      "env",
      "PGPASSWORD=pgpassword",
      "psql",
      "-X",
      "-q",
      "-A",
      "-t",
      "-U",
      "pguser",
      "-d",
      "tenant_db",
      "-v",
      "ON_ERROR_STOP=1",
    ],
    { cwd: repositoryRoot, stdio: ["pipe", "pipe", "pipe"] },
  );
  let sessionExited = false;
  let stdout = "";
  let stderr = "";
  session.stdout.setEncoding("utf8");
  session.stderr.setEncoding("utf8");
  session.stdout.on("data", (chunk: string) => {
    stdout += chunk;
  });
  session.stderr.on("data", (chunk: string) => {
    stderr += chunk;
  });
  const exited = new Promise<void>((resolvePromise, reject) => {
    session.once("error", reject);
    session.once("exit", (code) => {
      sessionExited = true;
      if (code === 0) resolvePromise();
      else reject(new Error(`lock session exited ${code}: ${stderr}`));
    });
  });
  let committed = false;
  return {
    write: (sql) => {
      session.stdin.write(sql);
    },
    output: (pattern, failure, timeoutMS = 10_000) =>
      new Promise((resolvePromise, reject) => {
        const settle = (match: RegExpMatchArray | null) => {
          if (match === null && !sessionExited) return false;
          clearTimeout(timeout);
          session.stdout.off("data", check);
          session.off("exit", check);
          if (match === null) {
            reject(new Error(`${failure}: session exited: ${stderr}`));
          } else {
            resolvePromise(match);
          }
          return true;
        };
        const check = () => settle(stdout.match(pattern));
        const timeout = setTimeout(() => {
          session.stdout.off("data", check);
          session.off("exit", check);
          reject(new Error(`${failure}: ${stdout} ${stderr}`));
        }, timeoutMS);
        if (check()) return;
        session.stdout.on("data", check);
        session.once("exit", check);
      }),
    exited: () => sessionExited,
    commit: async (beforeCommit) => {
      if (committed || sessionExited) return;
      committed = true;
      if (beforeCommit !== undefined) session.stdin.write(beforeCommit);
      session.stdin.write("COMMIT;\n\\q\n");
      await exited.catch(() => {});
    },
  };
}

export type HubUserSubscriptionViolation =
  | "free-with-anchor"
  | "free-with-period-start"
  | "free-with-period-end"
  | "free-with-interval"
  | "paid-missing-anchor"
  | "paid-missing-period-start"
  | "paid-missing-period-end"
  | "paid-missing-interval"
  | "period-start-not-before-end"
  | "anchor-after-start"
  | "scheduled-paid-without-interval"
  | "scheduled-free-with-interval"
  | "scheduled-interval-without-plan"
  | "scheduled-change-on-free-plan"
  | "scheduled-change-equals-current";

const hubUserSubscriptionViolationSQL: Record<
  HubUserSubscriptionViolation,
  (did: string) => string
> = {
  "free-with-anchor": (did) =>
    `UPDATE vetchium.hub_users SET subscription_anchor_at = now()
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "free-with-period-start": (did) =>
    `UPDATE vetchium.hub_users SET subscription_period_start = now()
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "free-with-period-end": (did) =>
    `UPDATE vetchium.hub_users SET subscription_period_end = now()
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "free-with-interval": (did) =>
    `UPDATE vetchium.hub_users SET subscription_billing_interval = 'month'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "paid-missing-anchor": (did) =>
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_billing_interval = 'month',
         subscription_period_start = now(),
         subscription_period_end = now() + interval '1 month'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "paid-missing-period-start": (did) =>
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_billing_interval = 'month',
         subscription_anchor_at = now(),
         subscription_period_end = now() + interval '1 month'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "paid-missing-period-end": (did) =>
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_billing_interval = 'month',
         subscription_anchor_at = now(),
         subscription_period_start = now()
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "paid-missing-interval": (did) =>
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_anchor_at = now(),
         subscription_period_start = now(),
         subscription_period_end = now() + interval '1 month'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "period-start-not-before-end": (did) =>
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_billing_interval = 'month',
         subscription_anchor_at = now(),
         subscription_period_start = now(),
         subscription_period_end = now()
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "anchor-after-start": (did) =>
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_billing_interval = 'month',
         subscription_anchor_at = now() + interval '1 day',
         subscription_period_start = now(),
         subscription_period_end = now() + interval '1 month'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "scheduled-paid-without-interval": (did) =>
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_billing_interval = 'month',
         subscription_anchor_at = now(),
         subscription_period_start = now(),
         subscription_period_end = now() + interval '1 month',
         scheduled_hub_plan_oid = 'hub-silver-tier'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "scheduled-free-with-interval": (did) =>
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_billing_interval = 'month',
         subscription_anchor_at = now(),
         subscription_period_start = now(),
         subscription_period_end = now() + interval '1 month',
         scheduled_hub_plan_oid = 'hub-free-tier',
         scheduled_billing_interval = 'month'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "scheduled-interval-without-plan": (did) =>
    `UPDATE vetchium.hub_users
     SET scheduled_billing_interval = 'month'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "scheduled-change-on-free-plan": (did) =>
    `UPDATE vetchium.hub_users
     SET scheduled_hub_plan_oid = 'hub-free-tier'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
  "scheduled-change-equals-current": (did) =>
    `UPDATE vetchium.hub_users
     SET hub_plan_oid = 'hub-silver-tier',
         subscription_billing_interval = 'month',
         subscription_anchor_at = now(),
         subscription_period_start = now(),
         subscription_period_end = now() + interval '1 month',
         scheduled_hub_plan_oid = 'hub-silver-tier',
         scheduled_billing_interval = 'month'
     WHERE hub_user_did = ${sqlLiteral(did)}::uuid;`,
};

const hubUserSubscriptionViolationConstraint: Record<
  HubUserSubscriptionViolation,
  string
> = {
  "free-with-anchor": "hub_users_free_plan_has_no_period",
  "free-with-period-start": "hub_users_free_plan_has_no_period",
  "free-with-period-end": "hub_users_free_plan_has_no_period",
  "free-with-interval": "hub_users_free_plan_has_no_period",
  "paid-missing-anchor": "hub_users_free_plan_has_no_period",
  "paid-missing-period-start": "hub_users_free_plan_has_no_period",
  "paid-missing-period-end": "hub_users_free_plan_has_no_period",
  "paid-missing-interval": "hub_users_free_plan_has_no_period",
  "period-start-not-before-end": "hub_users_subscription_period_ordered",
  "anchor-after-start": "hub_users_subscription_period_ordered",
  "scheduled-paid-without-interval": "hub_users_scheduled_plan_consistent",
  "scheduled-free-with-interval": "hub_users_scheduled_plan_consistent",
  "scheduled-interval-without-plan": "hub_users_scheduled_plan_consistent",
  "scheduled-change-on-free-plan": "hub_users_scheduled_plan_consistent",
  "scheduled-change-equals-current": "hub_users_scheduled_plan_consistent",
};

/**
 * Asserts that a named `hub_users` subscription-shape violation is rejected
 * by the specific database constraint it targets. No API can produce these
 * rows, so the schema itself is the subject here, not setup; the SQL is a
 * fixed named statement, never caller-supplied.
 */
export function expectHubUserSubscriptionRejected(
  did: string,
  tenant: TestTenant,
  violation: HubUserSubscriptionViolation,
): void {
  assertHubUserDID(did);
  const sql = hubUserSubscriptionViolationSQL[violation](did);
  const constraint = hubUserSubscriptionViolationConstraint[violation];
  try {
    sqlScalarForTenant(tenant, sql);
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error);
    if (!message.includes(constraint)) {
      throw new Error(
        `expected ${violation} to violate ${constraint}, got: ${message}`,
      );
    }
    return;
  }
  throw new Error(`expected ${violation} to violate ${constraint}`);
}

/**
 * Polls until at least n backends are transitively blocked by holderPID,
 * following the blocking chain so a second waiter queued behind the first
 * still counts toward the holder, and returns their PIDs.
 */
export async function waitForBlockedBy(
  tenant: TestTenant,
  holderPID: number,
  n: number,
): Promise<number[]> {
  if (!/^\d+$/.test(String(holderPID))) {
    throw new Error(`invalid holder PID: ${holderPID}`);
  }
  const deadline = Date.now() + 15_000;
  while (Date.now() < deadline) {
    const blocked = sqlScalarForTenant(
      tenant,
      `
        WITH RECURSIVE blocked(pid) AS (
            SELECT pid FROM pg_stat_activity
            WHERE ${holderPID} = ANY (pg_blocking_pids(pid))
            UNION
            SELECT a.pid FROM pg_stat_activity AS a
            JOIN blocked AS b ON b.pid = ANY (pg_blocking_pids(a.pid))
        )
        SELECT coalesce(string_agg(pid::text, ','), '') FROM blocked;
      `,
    );
    const pids = blocked === "" ? [] : blocked.split(",").map(Number);
    if (pids.length >= n) return pids;
    await new Promise((resolvePromise) => setTimeout(resolvePromise, 100));
  }
  throw new Error(`fewer than ${n} backends blocked by PID ${holderPID}`);
}

export interface HubPostQuoteRow {
  quote_post_id: string;
}

/** The quote index row in the target owner's tenant (`hub_post_quotes`). */
export function hubPostQuoteRow(
  quotePostID: string,
  tenant: TestTenant,
): HubPostQuoteRow | null {
  assertPostID(quotePostID);
  const value = sqlScalarForTenant(
    tenant,
    `SELECT json_build_object('quote_post_id', quote_post_id)::text
     FROM vetchium.hub_post_quotes
     WHERE quote_post_id = ${sqlLiteral(quotePostID)};`,
  );
  return value === "" ? null : (JSON.parse(value) as HubPostQuoteRow);
}

/** Deletes the quote index row only, as if `hub-post-quoted` had not arrived
 * yet. The quote count stays as it is. */
export function deleteHubPostQuoteRow(
  quotePostID: string,
  tenant: TestTenant,
): void {
  assertPostID(quotePostID);
  sqlScalarForTenant(
    tenant,
    `DELETE FROM vetchium.hub_post_quotes
     WHERE quote_post_id = ${sqlLiteral(quotePostID)};`,
  );
}

/** Inserts empty drafts, to fill the Article limit without 200 API calls.
 * They cascade away with the user. */
export function insertHubArticleDrafts(
  did: string,
  tenant: TestTenant,
  count: number,
): void {
  assertHubUserDID(did);
  if (!Number.isInteger(count) || count < 1) {
    throw new Error(`refusing to insert ${count} Articles`);
  }
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_articles (article_id, author_hub_user_did, title,
       country_shard_id)
     SELECT substr(md5(random()::text || n::text) ||
         md5(random()::text || n::text), 1, 40),
       ${sqlLiteral(did)}::uuid, 'Filler ' || n,
       ${hubShardSQL(`${sqlLiteral(did)}::uuid`)}
     FROM generate_series(1, ${count}) AS n;`,
  );
}

/** Inserts image rows that no Article names, to fill the unused-image limit.
 * They hold no stored object and cascade away with the user. */
export function insertUnusedHubArticleImages(
  did: string,
  tenant: TestTenant,
  count: number,
): void {
  assertHubUserDID(did);
  if (!Number.isInteger(count) || count < 1) {
    throw new Error(`refusing to insert ${count} images`);
  }
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.hub_article_image_objects (hub_user_did, format,
       byte_size, width, height, content_sha256, state, unreferenced_at,
       country_shard_id)
     SELECT ${sqlLiteral(did)}::uuid, 'png', 1, 16, 16, sha256('x'::bytea),
       'active', now(), ${hubShardSQL(`${sqlLiteral(did)}::uuid`)}
     FROM generate_series(1, ${count}) AS n;`,
  );
}

function assertImageID(imageID: string): void {
  if (!/^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(imageID)) {
    throw new Error(`refusing a malformed image ID: ${imageID}`);
  }
}

/** Ages an unused image past the hour that the deletion job waits. It returns
 * false while an Article still names the image. */
export function ageUnusedHubArticleImage(
  imageID: string,
  tenant: TestTenant,
): boolean {
  assertImageID(imageID);
  return (
    sqlScalarForTenant(
      tenant,
      `WITH aged AS (
         UPDATE vetchium.hub_article_image_objects
         SET unreferenced_at = now() - interval '2 hours'
         WHERE object_id = ${sqlLiteral(imageID)}::uuid
           AND unreferenced_at IS NOT NULL
         RETURNING 1
       ) SELECT count(*) FROM aged;`,
    ) === "1"
  );
}

export function hubArticleImageRows(
  imageID: string,
  tenant: TestTenant,
): number {
  assertImageID(imageID);
  return Number(
    sqlScalarForTenant(
      tenant,
      `SELECT count(*) FROM vetchium.hub_article_image_objects
       WHERE object_id = ${sqlLiteral(imageID)}::uuid;`,
    ),
  );
}
