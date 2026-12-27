// The copy of one data country to another tenant, for the test of R4
// (docs/shard-design, sections 10 and 13 step 7). This is not a migration
// tool. Which tables and file buckets hold data of a country comes from the
// catalog, so a table or a file type added later is covered without a change.
import { execFileSync } from "node:child_process";
import {
  createCipheriv,
  createDecipheriv,
  createHash,
  createHmac,
  randomBytes,
} from "node:crypto";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { sqlLiteral, type TestTenant } from "./admin-db.ts";
import { ciContainer } from "./ci-stack.ts";

const repositoryRoot = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../..",
);

const SOURCE_DATABASE = "tenant_db";
const COPY_DATABASE = "country_copy";
const PUBLICATION = "country_copy_publication";
const SUBSCRIPTION = "country_copy_subscription";
const SLOT = "country_copy_slot";
const BUCKET_PREFIX = "country-copy-";
const FILER = "http://127.0.0.1:8888";

// The two copies of the directory. A real tenant loads country_shards from the
// directory when it starts (CS-CPY-001) and adds an account_country_shards row
// when it looks an account up (CS-CPY-002), so a copy of a country carries
// neither.
const DIRECTORY_COPIES = "('country_shards', 'account_country_shards')";

/** Runs SQL as the database owner, in its own psql, so that a statement which
 * cannot run in a transaction block (CREATE DATABASE, DROP SUBSCRIPTION) can
 * run here. A string of several statements is one transaction. */
function psql(tenant: TestTenant, database: string, sql: string): string {
  return execFileSync(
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
      "-v",
      "ON_ERROR_STOP=1",
      "-U",
      "pguser",
      "-d",
      database,
      "-f",
      "-",
    ],
    {
      encoding: "utf8",
      input: sql,
      maxBuffer: 64 * 1024 * 1024,
      stdio: ["pipe", "pipe", "pipe"],
      timeout: 60_000,
    },
  ).trim();
}

export function sourceSQL(tenant: TestTenant, sql: string): string {
  return psql(tenant, SOURCE_DATABASE, sql);
}

export function copySQL(tenant: TestTenant, sql: string): string {
  return psql(tenant, COPY_DATABASE, sql);
}

function lines(output: string): string[] {
  return output === "" ? [] : output.split("\n");
}

/** Every table of the schema that holds rows of an account: all that have the
 * number. A partition is read through its parent. */
export function ownedTables(tenant: TestTenant): string[] {
  return lines(
    sourceSQL(
      tenant,
      `SELECT c.relname FROM pg_class AS c
       JOIN pg_attribute AS a ON a.attrelid = c.oid
         AND a.attname = 'country_shard_id' AND NOT a.attisdropped
       WHERE c.relnamespace = 'vetchium'::regnamespace
         AND c.relkind IN ('r', 'p') AND NOT c.relispartition
         AND c.relname NOT IN ${DIRECTORY_COPIES}
       ORDER BY 1;`,
    ),
  );
}

/**
 * What would make a copy by number incomplete or unsafe, as one line each: a
 * key without the number, a row of an account reachable only through a table
 * without it, and anything that two tenants would number the same way.
 */
export function copyHazards(tenant: TestTenant): string[] {
  return lines(
    sourceSQL(
      tenant,
      `WITH owned AS (
         SELECT c.oid, c.relname, a.attnum
         FROM pg_class AS c
         JOIN pg_attribute AS a ON a.attrelid = c.oid
           AND a.attname = 'country_shard_id' AND NOT a.attisdropped
         WHERE c.relnamespace = 'vetchium'::regnamespace
           AND c.relkind IN ('r', 'p') AND NOT c.relispartition
           AND c.relname NOT IN ${DIRECTORY_COPIES}
       )
       SELECT o.relname || ': the primary key does not end in the number'
       FROM owned AS o
       WHERE NOT EXISTS (
         SELECT 1 FROM pg_constraint AS k
         WHERE k.conrelid = o.oid AND k.contype = 'p'
           AND k.conkey[cardinality(k.conkey)] = o.attnum
       )
       UNION ALL
       SELECT c.relname || ': no number, but a foreign key to ' || o.relname
       FROM pg_constraint AS k
       JOIN owned AS o ON o.oid = k.confrelid
       JOIN pg_class AS c ON c.oid = k.conrelid
       WHERE k.contype = 'f' AND k.conparentid = 0
         AND c.oid NOT IN (SELECT oid FROM owned)
         AND NOT c.relispartition
       UNION ALL
       SELECT o.relname || '.' || a.attname || ': a tenant numbers it itself'
       FROM owned AS o
       JOIN pg_attribute AS a ON a.attrelid = o.oid AND a.attnum > 0
         AND NOT a.attisdropped
       LEFT JOIN pg_attrdef AS d ON d.adrelid = o.oid AND d.adnum = a.attnum
       WHERE a.attidentity <> ''
         OR pg_get_expr(d.adbin, d.adrelid) LIKE '%nextval%'
       UNION ALL
       SELECT o.relname || ': ' || i.indexrelid::regclass::text
         || ' is unique without the number or a global value'
       FROM owned AS o
       JOIN pg_index AS i ON i.indrelid = o.oid AND i.indisunique
       WHERE NOT EXISTS (
         SELECT 1 FROM pg_attribute AS a
         JOIN pg_type AS t ON t.oid = a.atttypid
         WHERE a.attrelid = o.oid AND a.attnum = ANY (i.indkey)
           AND (a.attnum = o.attnum
             OR coalesce(nullif(t.typbasetype, 0), t.oid)
               IN ('uuid'::regtype, 'text'::regtype, 'bytea'::regtype))
       ) AND 0 <> ALL (i.indkey)
       ORDER BY 1;`,
    ),
  );
}

function bootstrapStatements(): string {
  // The new database needs what db/bootstrap gives a tenant, except the role,
  // which the server already has.
  const bootstrap = readFileSync(
    resolve(repositoryRoot, "db/bootstrap/init.sql"),
    "utf8",
  );
  const statements = bootstrap
    .replace(/^\\getenv.*$/m, "")
    .replace(/CREATE ROLE vetchium_app[\s\S]*?;/, "");
  if (statements === bootstrap) {
    throw new Error("db/bootstrap/init.sql no longer creates the role");
  }
  return statements;
}

/** Creates an empty tenant database beside the source and migrates it with the
 * tenant's migration image. */
export function createCopyDatabase(tenant: TestTenant): void {
  sourceSQL(tenant, `CREATE DATABASE ${COPY_DATABASE};`);
  copySQL(tenant, bootstrapStatements());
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
      `GOOSE_DBSTRING=postgres://pguser:pgpassword@db-${tenant}:5432/${COPY_DATABASE}?sslmode=disable`,
      `migrate-${tenant}`,
    ],
    {
      cwd: repositoryRoot,
      stdio: ["ignore", "pipe", "pipe"],
      timeout: 120_000,
    },
  );
  // What the new tenant would load from the directory at start.
  const shards = sourceSQL(
    tenant,
    `SELECT string_agg(format('(%s, %L, %L, %s)', country_shard_id,
       data_country, tenant_id, version), ', ')
     FROM vetchium.country_shards;`,
  );
  copySQL(
    tenant,
    `INSERT INTO vetchium.country_shards
       (country_shard_id, data_country, tenant_id, version)
     VALUES ${shards};`,
  );
}

/** Copies the rows of one number with logical replication and waits until
 * every table has arrived. */
export async function replicate(
  tenant: TestTenant,
  countryShardID: number,
  tables: string[],
): Promise<void> {
  const published = tables
    .map(
      (table) =>
        `vetchium."${table}" WHERE (country_shard_id = ${countryShardID})`,
    )
    .join(", ");
  sourceSQL(
    tenant,
    `CREATE PUBLICATION ${PUBLICATION} FOR TABLE ${published}
     WITH (publish_via_partition_root = true);`,
  );
  // Both databases are in one server: CREATE SUBSCRIPTION would wait for ever
  // for its own transaction if it created the slot itself.
  sourceSQL(
    tenant,
    `SELECT pg_create_logical_replication_slot('${SLOT}', 'pgoutput');`,
  );
  copySQL(
    tenant,
    `CREATE SUBSCRIPTION ${SUBSCRIPTION}
     CONNECTION 'host=127.0.0.1 port=5432 dbname=${SOURCE_DATABASE} user=pguser password=pgpassword'
     PUBLICATION ${PUBLICATION}
     WITH (create_slot = false, slot_name = '${SLOT}');`,
  );
  const deadline = Date.now() + 90_000;
  for (;;) {
    const waiting = copySQL(
      tenant,
      `SELECT count(*) FILTER (WHERE r.srsubstate <> 'r') || ' ' || count(*)
       FROM pg_subscription_rel AS r
       JOIN pg_subscription AS s ON s.oid = r.srsubid
       WHERE s.subname = '${SUBSCRIPTION}';`,
    );
    if (waiting === `0 ${tables.length}`) return;
    if (Date.now() > deadline) {
      throw new Error(`the copy did not finish: ${waiting} tables waiting`);
    }
    await new Promise((done) => setTimeout(done, 500));
  }
}

/** Ends replication, so that later writes to the copy stay in it. */
export function stopReplication(tenant: TestTenant): void {
  const subscribed = sourceSQL(
    tenant,
    `SELECT count(*) FROM pg_subscription AS s
     JOIN pg_database AS d ON d.oid = s.subdbid
     WHERE d.datname = '${COPY_DATABASE}' AND s.subname = '${SUBSCRIPTION}';`,
  );
  if (subscribed !== "0") {
    copySQL(tenant, `ALTER SUBSCRIPTION ${SUBSCRIPTION} DISABLE;`);
    copySQL(
      tenant,
      `ALTER SUBSCRIPTION ${SUBSCRIPTION} SET (slot_name = NONE);`,
    );
    copySQL(tenant, `DROP SUBSCRIPTION ${SUBSCRIPTION};`);
  }
  // A table synchronization has slots of its own. A slot that stays keeps WAL
  // for ever, so wait until each one can be dropped.
  const slots = `FROM pg_replication_slots
    WHERE database = '${SOURCE_DATABASE}'
      AND (slot_name = '${SLOT}' OR slot_name ~ '^pg_[0-9]+_sync_')`;
  const deadline = Date.now() + 30_000;
  for (;;) {
    sourceSQL(
      tenant,
      `SELECT pg_drop_replication_slot(slot_name) ${slots} AND NOT active;`,
    );
    if (sourceSQL(tenant, `SELECT count(*) ${slots};`) === "0") break;
    if (Date.now() > deadline) {
      throw new Error("a replication slot of the copy stays");
    }
    execFileSync("sleep", ["0.5"]);
  }
  sourceSQL(tenant, `DROP PUBLICATION IF EXISTS ${PUBLICATION};`);
}

/** Removes everything the copy made. It is safe to call at any point. */
export function removeCopy(tenant: TestTenant): void {
  const exists = sourceSQL(
    tenant,
    `SELECT count(*) FROM pg_database WHERE datname = '${COPY_DATABASE}';`,
  );
  try {
    stopReplication(tenant);
  } finally {
    if (exists !== "0") {
      sourceSQL(tenant, `DROP DATABASE ${COPY_DATABASE} WITH (FORCE);`);
    }
    for (const bucket of listBuckets(tenant)) {
      if (bucket.startsWith(BUCKET_PREFIX)) {
        filer(tenant, [
          "-X",
          "DELETE",
          `${FILER}/buckets/${bucket}?recursive=true&ignoreRecursiveError=true`,
        ]);
      }
    }
  }
}

export function copyLeftovers(tenant: TestTenant): string[] {
  return [
    ...lines(
      sourceSQL(
        tenant,
        `SELECT 'slot ' || slot_name FROM pg_replication_slots
         UNION ALL SELECT 'publication ' || pubname FROM pg_publication
         UNION ALL SELECT 'subscription ' || subname FROM pg_subscription
         UNION ALL SELECT 'database ' || datname FROM pg_database
           WHERE datname = '${COPY_DATABASE}';`,
      ),
    ),
    ...listBuckets(tenant)
      .filter((bucket) => bucket.startsWith(BUCKET_PREFIX))
      .map((bucket) => `bucket ${bucket}`),
  ];
}

/** The row count and a checksum of each table's rows of one number, or of the
 * whole table when no number is given. */
function checksums(
  run: (sql: string) => string,
  tables: string[],
  countryShardID?: number,
): Record<string, string> {
  const filter =
    countryShardID === undefined
      ? ""
      : ` WHERE t.country_shard_id = ${countryShardID}`;
  const query = tables
    .map(
      (table) =>
        `SELECT '${table}', count(*) || ' ' || coalesce(md5(string_agg(
           t::text, E'\\n' ORDER BY t::text COLLATE "C")), '')
         FROM vetchium."${table}" AS t${filter}`,
    )
    .join(" UNION ALL ");
  return Object.fromEntries(
    lines(run(`${query};`)).map((line) => line.split("|") as [string, string]),
  );
}

export function sourceChecksums(
  tenant: TestTenant,
  tables: string[],
  countryShardID: number,
): Record<string, string> {
  return checksums((sql) => sourceSQL(tenant, sql), tables, countryShardID);
}

/** Over every row of the copy, so a row of another number would differ. */
export function copyChecksums(
  tenant: TestTenant,
  tables: string[],
): Record<string, string> {
  return checksums((sql) => copySQL(tenant, sql), tables);
}

export function rowsOfOtherNumbers(
  tenant: TestTenant,
  tables: string[],
  countryShardID: number,
): string[] {
  const query = tables
    .map(
      (table) =>
        `SELECT '${table}' FROM vetchium."${table}"
         WHERE country_shard_id <> ${countryShardID}`,
    )
    .join(" UNION ");
  return lines(copySQL(tenant, `${query};`));
}

/** An anti-join for every foreign key of the copy, from its catalog, because
 * replication applies rows without checking them. */
export function brokenForeignKeys(tenant: TestTenant): {
  checked: number;
  broken: string[];
} {
  const queries = lines(
    copySQL(
      tenant,
      `SELECT format(
         'SELECT %L WHERE EXISTS (SELECT 1 FROM %s AS c WHERE %s
            AND NOT EXISTS (SELECT 1 FROM %s AS p WHERE %s))',
         k.conname, k.conrelid::regclass,
         string_agg(format('c.%I IS NOT NULL', child.attname), ' AND '
           ORDER BY pair.position),
         k.confrelid::regclass,
         string_agg(format('p.%I = c.%I', parent.attname, child.attname),
           ' AND ' ORDER BY pair.position))
       FROM pg_constraint AS k
       CROSS JOIN LATERAL unnest(k.conkey, k.confkey) WITH ORDINALITY
         AS pair (child_number, parent_number, position)
       JOIN pg_attribute AS child ON child.attrelid = k.conrelid
         AND child.attnum = pair.child_number
       JOIN pg_attribute AS parent ON parent.attrelid = k.confrelid
         AND parent.attnum = pair.parent_number
       WHERE k.contype = 'f' AND k.conparentid = 0
         AND k.connamespace = 'vetchium'::regnamespace
       GROUP BY k.oid, k.conname, k.conrelid, k.confrelid
       ORDER BY k.conname;`.replaceAll(/\n\s+/g, " "),
    ),
  );
  return {
    checked: queries.length,
    broken: lines(copySQL(tenant, `${queries.join(" UNION ALL ")};`)),
  };
}

function filer(tenant: TestTenant, args: string[], input?: Buffer): Buffer {
  return execFileSync(
    "docker",
    [
      "exec",
      ...(input ? ["-i"] : []),
      ciContainer(`seaweedfs-${tenant}`),
      "curl",
      "--silent",
      "--show-error",
      "--fail",
      ...args,
    ],
    {
      input,
      maxBuffer: 64 * 1024 * 1024,
      // A file that is not there is an answer, not noise for the report.
      stdio: ["pipe", "pipe", "pipe"],
      timeout: 30_000,
    },
  );
}

function listBuckets(tenant: TestTenant): string[] {
  const listed = JSON.parse(
    filer(tenant, [
      "-H",
      "Accept: application/json",
      `${FILER}/buckets/?limit=1000`,
    ]).toString("utf8"),
  ) as { Entries: { FullPath: string }[] | null };
  // A name that starts with a dot is SeaweedFS's own.
  return (listed.Entries ?? [])
    .map((entry) => entry.FullPath.replace("/buckets/", ""))
    .filter((bucket) => !bucket.startsWith("."));
}

/** The table that names a bucket's files: `org_logo_objects` names the files
 * of `org-logos`. */
function bucketOf(table: string): string {
  return `${table.replace(/_objects$/, "").replaceAll("_", "-")}s`;
}

export interface FileRow {
  table: string;
  bucket: string;
  objectID: string;
  sha256: string;
  /** Whether the row promises that the file is there: not before the upload
   * finished, and not after its removal was requested. */
  required: boolean;
}

/**
 * The files that the copied rows name, after checking that each bucket of the
 * tenant belongs to a table of the catalog, so a new kind of file cannot be
 * left behind.
 */
export function filesOfCopy(tenant: TestTenant, tables: string[]): FileRow[] {
  const objectTables = tables.filter((table) => table.endsWith("_objects"));
  const unnamed = listBuckets(tenant).filter(
    (bucket) =>
      !bucket.startsWith(BUCKET_PREFIX) &&
      !objectTables.map(bucketOf).includes(bucket),
  );
  if (unnamed.length > 0) {
    throw new Error(`no table names the files of: ${unnamed.join(", ")}`);
  }
  return objectTables.flatMap((table) =>
    lines(
      copySQL(
        tenant,
        `SELECT object_id, encode(content_sha256, 'hex'),
           state::text <> 'uploading' AND delete_requested_at IS NULL
         FROM vetchium."${table}" ORDER BY object_id;`,
      ),
    ).map((line) => {
      const [objectID = "", sha256 = "", required = ""] = line.split("|");
      return {
        table,
        bucket: bucketOf(table),
        objectID,
        sha256,
        required: required === "t",
      };
    }),
  );
}

function readFile(
  tenant: TestTenant,
  bucket: string,
  objectID: string,
): Buffer | undefined {
  try {
    return filer(tenant, [`${FILER}/buckets/${bucket}/${objectID}`]);
  } catch (error) {
    // curl exits 22 for an HTTP error, which here is a file that is not there.
    if ((error as { status?: number }).status === 22) return undefined;
    throw error;
  }
}

/** Copies each named file to the new tenant's buckets and returns what is
 * wrong with any: a file that is missing, or one whose bytes differ. */
export function copyFiles(tenant: TestTenant, files: FileRow[]): string[] {
  const problems: string[] = [];
  for (const file of files) {
    const name = `${file.bucket}/${file.objectID}`;
    const bytes = readFile(tenant, file.bucket, file.objectID);
    if (bytes === undefined) {
      if (file.required) problems.push(`${name}: not in the source`);
      continue;
    }
    const target = `${BUCKET_PREFIX}${file.bucket}`;
    filer(
      tenant,
      [
        "-X",
        "PUT",
        "--data-binary",
        "@-",
        "-H",
        "Content-Type: application/octet-stream",
        `${FILER}/buckets/${target}/${file.objectID}`,
      ],
      bytes,
    );
    const copied = readFile(tenant, target, file.objectID);
    if (copied === undefined || !copied.equals(bytes)) {
      problems.push(`${name}: the copy differs`);
    }
    if (createHash("sha256").update(bytes).digest("hex") !== file.sha256) {
      problems.push(`${name}: not the bytes that the row describes`);
    }
  }
  return problems;
}

// The key handling of backend/internal/credentials and shardkeys. A wrong copy
// of it here cannot pass: it would not open what the tenant sealed.

export type Portal = "hub" | "orgs";

function hmac(key: Buffer, domain: string, purpose: string): Buffer {
  return createHmac("sha256", key).update(`${domain}\0${purpose}`).digest();
}

/** The key that seals a number's key in one tenant, from the portal's root
 * secret of that tenant. */
export function wrappingKey(
  portal: Portal,
  tenantID: string,
  rootSecret: string,
): Buffer {
  const root = createHash("sha256")
    .update(`vetchium-${portal}-credentials\0${tenantID}\0${rootSecret}`)
    .digest();
  return hmac(root, `vetchium-${portal}-subkey`, "country-shard-key");
}

export function ciRootSecret(portal: Portal): string {
  return readFileSync(
    resolve(repositoryRoot, `.dev-secrets/${portal}_credential_key`),
    "utf8",
  );
}

function open(key: Buffer, sealed: Buffer, binding?: string): Buffer {
  const decipher = createDecipheriv("aes-256-gcm", key, sealed.subarray(1, 13));
  if (binding !== undefined) decipher.setAAD(Buffer.from(binding));
  decipher.setAuthTag(sealed.subarray(sealed.length - 16));
  return Buffer.concat([
    decipher.update(sealed.subarray(13, sealed.length - 16)),
    decipher.final(),
  ]);
}

function seal(key: Buffer, plaintext: Buffer, binding: string): Buffer {
  const nonce = randomBytes(12);
  const cipher = createCipheriv("aes-256-gcm", key, nonce);
  cipher.setAAD(Buffer.from(binding));
  const body = Buffer.concat([cipher.update(plaintext), cipher.final()]);
  return Buffer.concat([Buffer.from([1]), nonce, body, cipher.getAuthTag()]);
}

function numberKey(
  tenant: TestTenant,
  portal: Portal,
  countryShardID: number,
  wrapping: Buffer,
): Buffer {
  const sealed = copySQL(
    tenant,
    `SELECT encode(sealed_key, 'hex') FROM vetchium.country_shard_keys
     WHERE portal = ${sqlLiteral(portal)}
       AND country_shard_id = ${countryShardID};`,
  );
  return open(
    wrapping,
    Buffer.from(sealed, "hex"),
    `${portal}\0${countryShardID}`,
  );
}

/** Seals each copied key of the number for the new tenant, as the old tenant's
 * admin would hand it over, and returns how many there were. */
export function sealKeysForNewTenant(
  tenant: TestTenant,
  countryShardID: number,
  oldKey: (portal: Portal) => Buffer,
  newKey: (portal: Portal) => Buffer,
): number {
  const portals = lines(
    copySQL(tenant, "SELECT portal FROM vetchium.country_shard_keys;"),
  ) as Portal[];
  for (const portal of portals) {
    const key = numberKey(tenant, portal, countryShardID, oldKey(portal));
    const sealed = seal(newKey(portal), key, `${portal}\0${countryShardID}`);
    copySQL(
      tenant,
      `BEGIN;
       SELECT vetchium.use_country_shard(${countryShardID});
       UPDATE vetchium.country_shard_keys
       SET sealed_key = decode('${sealed.toString("hex")}', 'hex')
       WHERE portal = ${sqlLiteral(portal)}
         AND country_shard_id = ${countryShardID};
       COMMIT;`,
    );
  }
  return portals.length;
}

/** Reads a user's TOTP secret in the copy with the new tenant's key, as that
 * tenant's hub-api would. */
export function copiedTOTPSecret(
  tenant: TestTenant,
  hubUserDID: string,
  countryShardID: number,
  newKey: Buffer,
): string {
  const ciphertext = copySQL(
    tenant,
    `SELECT encode(totp_secret_ciphertext, 'hex') FROM vetchium.hub_users
     WHERE hub_user_did = ${sqlLiteral(hubUserDID)}::uuid;`,
  );
  const subkey = hmac(
    numberKey(tenant, "hub", countryShardID, newKey),
    "vetchium-hub-shard-subkey",
    "totp",
  );
  return open(subkey, Buffer.from(ciphertext, "hex")).toString("utf8");
}
