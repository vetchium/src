import "@typespec/http";

import "../common/authentication.tsp";
import "../directory/directory.tsp";
import "../problem/common.tsp";
import "../problem/details.tsp";
import "../problem/federation/events.tsp";
import "../problem/global-coordinator/authentication.tsp";

using TypeSpec.Http;

namespace Vetchium.Federation;

/** A kind the owning feature registers at every tenant; the receiver looks
 * up its handler by this name. */
@pattern("^[a-z][a-z0-9]*(-[a-z0-9]+)*$")
@maxLength(100)
scalar EventKind extends string;

@format("uuid")
scalar EventID extends string;

@pattern("^[a-z][a-z0-9]*(_[a-z0-9]+)*$")
@maxLength(100)
scalar AggregateType extends string;

/** An effect of a committed change at the source tenant, for the home tenant
 * of its destination principal, or for the country_shard it names. Every
 * delivery of one event carries identical values. Exactly one destination is
 * set: `destination_country_shard_id`, or both `destination_principal_type`
 * and `destination_principal_did`. The relay sends a country_shard destination
 * to the tenant that holds the number, without a directory lookup, and a
 * tenant accepts one only when it holds the number. */
model DeliverEventRequest {
  event_id: EventID;
  kind: EventKind;
  destination_principal_type?: Vetchium.Directory.PrincipalType;
  destination_principal_did?: Vetchium.Directory.PrincipalDID;
  destination_country_shard_id?: Vetchium.Directory.CountryShardID;
  aggregate_type: AggregateType;

  @minLength(1)
  @maxLength(200)
  aggregate_id: string;

  /** Increases with every change of the aggregate; an event older than one
   * already applied is recorded but not applied. */
  @minValue(1)
  aggregate_version: int64;

  /** The payload the kind defines. */
  payload: Record<unknown>;
}

enum EventDeliveryOutcome {
  /** The receiver applied the event. */
  Applied: "applied",

  /** A newer version of the aggregate was already applied. */
  Superseded: "superseded",

  /** The event was received before; nothing changed. */
  Duplicate: "duplicate",
}

/** Events of one source tenant. Each is received in a transaction of its own,
 * so one refused event never fails the others. */
model DeliverEventsRequest {
  @minItems(1)
  @maxItems(100)
  events: DeliverEventRequest[];
}

/** What became of one event. Exactly one of `outcome` and `problem` is
 * present. A problem is one the single-event answer would have been:
 * `federation-event-conflict`, `federation-destination-misdirected`,
 * `federation-event-origin-mismatch`, `federation-destination-not-found`
 * (relay), `validation-failed` for an unregistered kind, or
 * `federation-event-undelivered` when routing or the peer failed. None of them
 * recorded or applied the event except a receipt's outcome. */
model EventDeliveryResult {
  event_id: EventID;
  outcome?: EventDeliveryOutcome;
  problem?: Vetchium.Problem.Details;
}

model DeliverEventsResponse {
  /** One result for each request event, in request order. */
  results: EventDeliveryResult[];
}

alias DeliveredResponse = {
  @statusCode status_code: 200;
  @header("Cache-Control") cache_control: "no-store";
  @body body: DeliverEventsResponse;
};

/** Refusals of the whole request, before any event is routed. */
alias DeliveryErrors =
  | Vetchium.Problem.InvalidJSONErrorResponse
  | Vetchium.Problem.ValidationFailedErrorResponse
  | Vetchium.Problem.InternalServerErrorResponse;

/** Resolves each distinct destination principal's home tenant once, then
 * delivers the events there: in mesh-api for this tenant, otherwise in one
 * call to each other tenant's peer. */
@route("/mesh/events")
@tag("Tenant-local outbox event relay")
@useAuth(BearerAuth)
interface EventRelayOperations {
  @route("/deliver-batch")
  @post
  deliverBatch(@body request: DeliverEventsRequest):
    | DeliveredResponse
    | DeliveryErrors
    | Vetchium.Problem.MeshRelayAuthenticationRequiredErrorResponse;
}

@route("/api/mesh/events")
@tag("Authenticated peer outbox event delivery")
@useAuth(Vetchium.Authentication.MutualTLSAuth)
interface EventPeerOperations {
  @route("/deliver-batch")
  @post
  deliverBatch(@body request: DeliverEventsRequest):
    | DeliveredResponse
    | DeliveryErrors
    | Vetchium.Problem.MeshPeerAuthenticationRequiredErrorResponse;
}
