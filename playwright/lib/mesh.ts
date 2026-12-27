import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import type {
  DeliverEventRequest,
  DeliverEventsResponse,
  RelayEventRequest,
} from "typespec/federation/events";
import { sqlLiteral, sqlScalarForTenant, type TestTenant } from "./admin-db.ts";
import type { APIObservation } from "./admin-fixtures.ts";
import { ciLoopbackPort } from "./ci-stack.ts";
import { tenantShardSQL } from "./country-shard-sql.ts";

const secretsDirectory = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "..",
  "..",
  ".dev-secrets",
);

function secretPath(name: string): string {
  return resolve(secretsDirectory, name);
}

export interface MeshResponse {
  status: number;
  body: unknown;
}

/**
 * The CI stack publishes each tenant's relay and peer listener on loopback
 * only for this suite. curl presents client certificates and keeps the body of
 * a problem response; it prints the status last, `000` when no response
 * arrived (a refused handshake).
 */
function request(
  url: string,
  body: unknown,
  curlArguments: string[],
  observations: APIObservation[],
  path: string,
): MeshResponse {
  const result = spawnSync(
    "curl",
    [
      "-s",
      "-o",
      "-",
      "-w",
      "\\n%{http_code}",
      "-X",
      "POST",
      "-H",
      "Content-Type: application/json",
      ...curlArguments,
      "--data",
      "@-",
      url,
    ],
    {
      encoding: "utf8",
      input: JSON.stringify(body),
    },
  );
  if (result.error) {
    throw result.error;
  }
  const output = result.stdout;
  const newline = output.lastIndexOf("\n");
  const status = Number(output.slice(newline + 1));
  const raw = output.slice(0, Math.max(newline, 0));
  let parsed: unknown;
  try {
    parsed = raw === "" ? undefined : JSON.parse(raw);
  } catch {
    parsed = raw;
  }
  const problem =
    typeof parsed === "object" && parsed !== null && "type" in parsed
      ? (parsed as { type?: unknown }).type
      : undefined;
  observations.push({
    method: "POST",
    path,
    status,
    ...(typeof problem === "string" ? { problemType: problem } : {}),
  });
  return { status, body: parsed };
}

/**
 * Calls a tenant's own mesh relay. `authorization` defaults to the mounted
 * relay credential; pass null to omit it and observe the rejection.
 */
export function meshRelayRequest(
  tenant: TestTenant,
  path: string,
  body: unknown,
  observations: APIObservation[],
  options: { authorization?: string | null; rawBody?: string } = {},
): MeshResponse {
  const credential =
    options.authorization === undefined
      ? readFileSync(secretPath("mesh_credential"), "utf8").trim()
      : options.authorization;
  const headers =
    credential === null ? [] : ["-H", `Authorization: Bearer ${credential}`];
  const port = ciLoopbackPort(`mesh-api-${tenant}`, 8080);
  return request(
    `http://127.0.0.1:${port}${path}`,
    options.rawBody ?? body,
    headers,
    observations,
    path,
  );
}

/**
 * Calls another tenant's peer listener, presenting the calling tenant's
 * private-CA client certificate exactly as its mesh-api does, and verifying the
 * peer's server certificate for `<tenant>.mesh.vetchium.com`.
 * `certificate: "health"` presents the coordinator healthcheck certificate
 * instead: private-CA signed, but naming no tenant.
 */
export function meshPeerRequest(
  from: TestTenant,
  to: TestTenant,
  body: unknown,
  observations: APIObservation[],
  options: {
    rawBody?: string;
    path?: string;
    withoutCertificate?: boolean;
    certificate?: "tenant" | "health";
  } = {},
): MeshResponse {
  const path = options.path ?? "/api/mesh/profile/read";
  const prefix =
    options.certificate === "health"
      ? "global_coordinator_health"
      : `mesh_client_${from}`;
  const host = `${to}.mesh.vetchium.com`;
  const port = ciLoopbackPort(`mesh-api-${to}`, 8443);
  return request(
    `https://${host}:8443${path}`,
    options.rawBody ?? body,
    [
      "--connect-to",
      `${host}:8443:127.0.0.1:${port}`,
      "--cacert",
      secretPath("mesh_ca_certificate"),
      ...(options.withoutCertificate
        ? []
        : [
            "--cert",
            secretPath(`${prefix}_certificate`),
            "--key",
            secretPath(`${prefix}_key`),
          ]),
    ],
    observations,
    path,
  );
}

export const EVENT_RELAY_PATH = "/mesh/events/deliver-batch";
export const EVENT_PEER_PATH = "/api/mesh/events/deliver-batch";

/**
 * Reads the answer for a one-event batch as a single delivery: a receipt
 * answers 200 with its outcome, a problem answers its own status, and a
 * refusal of the whole request passes through.
 */
function singleEventAnswer(response: MeshResponse): MeshResponse {
  if (response.status !== 200) return response;
  const [result] = (response.body as DeliverEventsResponse).results;
  if (result === undefined) {
    throw new Error("a one-event batch was answered with no result");
  }
  return result.problem === undefined
    ? { status: 200, body: { outcome: result.outcome } }
    : { status: result.problem.status, body: result.problem };
}

/** Delivers one event through the relay's batch route. */
export function meshRelayDeliverEvent(
  tenant: TestTenant,
  event: RelayEventRequest,
  observations: APIObservation[],
): MeshResponse {
  return singleEventAnswer(
    meshRelayRequest(
      tenant,
      EVENT_RELAY_PATH,
      { events: [event] },
      observations,
    ),
  );
}

/** Delivers one event through the peer's batch route as the `from` tenant. */
export function meshPeerDeliverEvent(
  from: TestTenant,
  to: TestTenant,
  event: DeliverEventRequest,
  observations: APIObservation[],
): MeshResponse {
  return singleEventAnswer(
    meshPeerRequest(from, to, { events: [event] }, observations, {
      path: EVENT_PEER_PATH,
    }),
  );
}

// The receiver's digest: kind, both numbers, destination, and aggregate, each
// followed by NUL, the version as a big-endian int64, then the payload re-encoded with
// sorted keys, which JSON.stringify matches for a flat ASCII payload.
function eventDigest(request: DeliverEventRequest): string {
  const version = Buffer.alloc(8);
  version.writeBigInt64BE(BigInt(request.aggregate_version));
  return createHash("sha256")
    .update(
      [
        request.kind,
        request.source_country_shard_id,
        request.destination_country_shard_id,
        request.destination_principal_type,
        request.destination_principal_did,
        request.aggregate_type,
        request.aggregate_id,
      ]
        .map((part) => `${part}\0`)
        .join(""),
    )
    .update(version)
    .update(JSON.stringify(request.payload))
    .digest("hex");
}

export function seedEventReceipt(
  tenant: TestTenant,
  request: DeliverEventRequest,
): void {
  sqlScalarForTenant(
    tenant,
    `INSERT INTO vetchium.federation_inbox (
       event_id, source_country_shard_id, kind, aggregate_type, aggregate_id,
       aggregate_version, payload_digest, applied, country_shard_id
     ) VALUES (
       ${sqlLiteral(request.event_id)}, ${request.source_country_shard_id},
       ${sqlLiteral(request.kind)}, ${sqlLiteral(request.aggregate_type)},
       ${sqlLiteral(request.aggregate_id)}, ${request.aggregate_version},
       decode(${sqlLiteral(eventDigest(request))}, 'hex'), true,
       ${tenantShardSQL(tenant)}
     )`,
  );
}
