import { useCallback, useEffect, useRef } from "react";

// A broken image fails again at once, so it must not start a loop. A page that
// stays open for hours outlives several one-hour URLs.
const pause = 5 * 60_000;

/** Calls `renew` when an image fails to load, at most once in five minutes
 * (ART-IMG-007). The result keeps its identity. */
export function useImageRenewal(renew: () => void): () => void {
  const latest = useRef(renew);
  useEffect(() => {
    latest.current = renew;
  });
  const renewedAt = useRef(Number.NEGATIVE_INFINITY);
  return useCallback(() => {
    const now = Date.now();
    if (now - renewedAt.current < pause) return;
    renewedAt.current = now;
    latest.current();
  }, []);
}
