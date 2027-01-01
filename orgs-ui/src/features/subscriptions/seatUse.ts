import type { OrgSubscription } from "typespec/orgs/subscriptions/subscriptions";

/** Share of the seat cap from which the portal warns. */
const warningPercent = 80;

/** How close the Org is to its seat cap. A cap of zero belongs to a plan this
 * portal does not know, which it cannot judge. */
export function seatUse({
  seats_in_use: used,
  seat_limit: limit,
}: Pick<OrgSubscription, "seats_in_use" | "seat_limit">):
  | "normal"
  | "low"
  | "full" {
  if (limit <= 0) return "normal";
  if (used >= limit) return "full";
  return used * 100 >= limit * warningPercent ? "low" : "normal";
}
