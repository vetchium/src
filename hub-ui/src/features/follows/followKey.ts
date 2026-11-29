import {
  HubFollowBlockedByYouError,
  HubFollowConflictError,
  HubFollowLimitReachedError,
  HubFollowRefusedError,
} from "typespec/problem/hub/follows";

const definiteFailures: ReadonlySet<string> = new Set([
  HubFollowRefusedError.type,
  HubFollowBlockedByYouError.type,
  HubFollowLimitReachedError.type,
  HubFollowConflictError.type,
]);

/**
 * Whether a follow that failed with this problem ended for good, so the next
 * follow needs a new Idempotency-Key: a stored refusal, the block, the limits,
 * and a lost conflict replay the same answer under the same key. A network
 * error or an unavailable region (no problem type here) is not definite: the
 * retry must repeat the same key and replay the same operation.
 */
export function followFailureEndsKey(problemType: string | undefined): boolean {
  return problemType !== undefined && definiteFailures.has(problemType);
}
