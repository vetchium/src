import {
  type CountryShardID,
  isCommandID,
  isCountryShardID,
  isPrincipalDID,
  isPrincipalType,
  type PrincipalDID,
  type PrincipalType,
} from "../directory/directory.ts";
import type { Details } from "../problem/details.ts";
import { isCommandKind } from "./commands.ts";

export type EventKind = string;
export type EventID = string;
export type AggregateType = string;

export function isEventKind(value: unknown): value is EventKind {
  return isCommandKind(value);
}

export function isEventID(value: unknown): value is EventID {
  return isCommandID(value);
}

export function isAggregateType(value: unknown): value is AggregateType {
  return (
    typeof value === "string" &&
    value.length <= 100 &&
    /^[a-z][a-z0-9]*(_[a-z0-9]+)*$/.test(value)
  );
}

export interface DeliverEventRequest {
  event_id: EventID;
  kind: EventKind;
  destination_principal_type?: PrincipalType;
  destination_principal_did?: PrincipalDID;
  /** Addresses a country_shard instead of a principal; excludes the two
   * principal fields. */
  destination_country_shard_id?: CountryShardID;
  aggregate_type: AggregateType;
  aggregate_id: string;
  aggregate_version: number;
  payload: Record<string, unknown>;
}

export function validateDeliverEventRequest(
  request: DeliverEventRequest,
): string[] {
  const fields: string[] = [];
  if (!isEventID(request.event_id)) fields.push("event_id");
  if (!isEventKind(request.kind)) fields.push("kind");
  if (request.destination_country_shard_id !== undefined) {
    if (!isCountryShardID(request.destination_country_shard_id)) {
      fields.push("destination_country_shard_id");
    }
    if (request.destination_principal_type !== undefined) {
      fields.push("destination_principal_type");
    }
    if (request.destination_principal_did !== undefined) {
      fields.push("destination_principal_did");
    }
  } else if (!isPrincipalType(request.destination_principal_type)) {
    fields.push("destination_principal_type");
  } else if (!isPrincipalDID(request.destination_principal_did)) {
    fields.push("destination_principal_did");
  }
  if (!isAggregateType(request.aggregate_type)) fields.push("aggregate_type");
  const length = [...request.aggregate_id].length;
  if (length < 1 || length > 200 || request.aggregate_id.trim() === "") {
    fields.push("aggregate_id");
  }
  if (
    !Number.isSafeInteger(request.aggregate_version) ||
    request.aggregate_version < 1
  ) {
    fields.push("aggregate_version");
  }
  if (
    typeof request.payload !== "object" ||
    request.payload === null ||
    Array.isArray(request.payload)
  ) {
    fields.push("payload");
  }
  return fields;
}

export const EventApplied = "applied" as const;
export const EventSuperseded = "superseded" as const;
export const EventDuplicate = "duplicate" as const;
export type EventDeliveryOutcome =
  | typeof EventApplied
  | typeof EventSuperseded
  | typeof EventDuplicate;

export function isEventDeliveryOutcome(
  value: unknown,
): value is EventDeliveryOutcome {
  return (
    value === EventApplied ||
    value === EventSuperseded ||
    value === EventDuplicate
  );
}

export const MaxDeliverEvents = 100;

export interface DeliverEventsRequest {
  events: DeliverEventRequest[];
}

/** Names a field of an event as `events[i].field`. */
export function validateDeliverEventsRequest(
  request: DeliverEventsRequest,
): string[] {
  if (
    !Array.isArray(request.events) ||
    request.events.length < 1 ||
    request.events.length > MaxDeliverEvents
  ) {
    return ["events"];
  }
  return request.events.flatMap((event, index) =>
    validateDeliverEventRequest(event).map(
      (field) => `events[${index}].${field}`,
    ),
  );
}

/** A receipt's outcome or the problem that refused the event; exactly one is
 * present. */
export interface EventDeliveryResult {
  event_id: EventID;
  outcome?: EventDeliveryOutcome;
  problem?: Details;
}

/** One result for each request event, in request order. */
export interface DeliverEventsResponse {
  results: EventDeliveryResult[];
}
