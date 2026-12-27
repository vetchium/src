import { randomUUID } from "node:crypto";
import type { DeliverEventRequest } from "typespec/federation/events";
import { EventOriginMismatchError } from "typespec/problem/federation/events";
import {
  cleanupGlobalHubPrincipal,
  cleanupHubUser,
  countryShardID,
  globalSQLScalar,
  seedActiveHubUser,
  seedGlobalHubPrincipal,
  sqlLiteral,
  sqlScalarForTenant,
  type TestTenant,
} from "../lib/admin-db.ts";
import { expect, test } from "../lib/admin-fixtures.ts";
import {
  type MeshResponse,
  meshPeerDeliverEvent,
  seedEventReceipt,
} from "../lib/mesh.ts";

// These tests change which tenant the directory says holds a number, which
// every other test depends on, so they run alone with the container tests.

function setHolder(id: number, tenant: TestTenant): void {
  globalSQLScalar(`
    SET session_replication_role = replica;
    UPDATE vetchium.country_shards
    SET tenant_id = ${sqlLiteral(tenant)}, version = version + 1
    WHERE country_shard_id = ${id} AND tenant_id <> ${sqlLiteral(tenant)};
    SET session_replication_role = DEFAULT;
  `);
}

function outcome(response: MeshResponse): { status: number; body: string } {
  return { status: response.status, body: JSON.stringify(response.body) };
}

function expectOriginMismatch(sent: { status: number; body: string }): void {
  expect(sent.status, sent.body).toBe(EventOriginMismatchError.status);
  expect(JSON.parse(sent.body).type).toBe(EventOriginMismatchError.type);
}

test("a number is refused from a tenant that does not hold it, and follows its holder between two attempts of one message", async ({
  apiCoverage,
}) => {
  const email = `e2e+${randomUUID()}@e2e-numbers.example.test`;
  const alias = `e2e-${randomUUID().slice(0, 12)}`;
  const reader = seedActiveHubUser("usa1", email, "Event Destination");
  const aggregate = `e2e-${randomUUID()}`;
  const sgp = countryShardID("sgp");
  const event: DeliverEventRequest = {
    event_id: randomUUID(),
    kind: "e2e-probe-projected",
    source_country_shard_id: sgp,
    destination_country_shard_id: countryShardID("usa1"),
    destination_principal_type: "hub_user",
    destination_principal_did: reader.hubUserDID,
    aggregate_type: "e2e_probe",
    aggregate_id: aggregate,
    aggregate_version: 1,
    payload: { probe: randomUUID() },
  };
  const deliver = (from: TestTenant) =>
    outcome(meshPeerDeliverEvent(from, "usa1", event, apiCoverage));
  const receipts = () =>
    sqlScalarForTenant(
      "usa1",
      `SELECT count(*) FROM vetchium.federation_inbox
       WHERE aggregate_id = ${sqlLiteral(aggregate)}`,
    );
  try {
    seedGlobalHubPrincipal(reader.hubUserDID, "usa1", alias);

    // deu claims sgp's number.
    expectOriginMismatch(deliver("deu"));
    expect(receipts()).toBe("0");

    // sgp sent it once before and usa1 kept the receipt.
    seedEventReceipt("usa1", event);
    expect(deliver("sgp").body).toContain('"duplicate"');

    // The number moves: the same message from its new holder is the same
    // message (CS-MSG-004), and the old holder no longer speaks for it.
    setHolder(sgp, "deu");
    expect(deliver("deu").body).toContain('"duplicate"');
    expectOriginMismatch(deliver("sgp"));
    expect(receipts()).toBe("1");
  } finally {
    setHolder(sgp, "sgp");
    // The receiver loads the table again when a sender's number does not
    // match its copy, which restores the copy.
    deliver("sgp");
    sqlScalarForTenant(
      "usa1",
      `DELETE FROM vetchium.federation_inbox
         WHERE aggregate_id = ${sqlLiteral(aggregate)};
       DELETE FROM vetchium.federation_event_watermarks
         WHERE aggregate_id = ${sqlLiteral(aggregate)};`,
    );
    cleanupGlobalHubPrincipal(reader.hubUserDID, alias);
    cleanupHubUser(email, "usa1");
  }
});
