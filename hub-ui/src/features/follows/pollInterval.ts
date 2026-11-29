/**
 * How long to wait before reading a pending follow's relationship state
 * again: every 5 seconds for the first minute after the follow became
 * pending, every 30 seconds for the next four minutes, then never. A reload
 * or a return to the window reads it again.
 */
export const pendingPollSchedule = {
  fastWindowMilliseconds: 60_000,
  fastMilliseconds: 5000,
  slowWindowMilliseconds: 240_000,
  slowMilliseconds: 30_000,
} as const;

/** The wait for a follow that has been pending for `elapsed` milliseconds. */
export function pendingPollInterval(elapsed: number): number | false {
  const {
    fastWindowMilliseconds,
    fastMilliseconds,
    slowWindowMilliseconds,
    slowMilliseconds,
  } = pendingPollSchedule;
  if (elapsed < fastWindowMilliseconds) return fastMilliseconds;
  if (elapsed < fastWindowMilliseconds + slowWindowMilliseconds) {
    return slowMilliseconds;
  }
  return false;
}

/**
 * Times each pending follow from the moment it became pending, so a second
 * follow gets its own budget after the first one used up its budget.
 * `pendingUser` is the user whose follow is pending, or null when no follow
 * is pending. Call it after every read.
 */
export function pendingPollTracker(): (
  pendingUser: string | null,
  now: number,
) => number | false {
  let user: string | null = null;
  let since = 0;
  return (pendingUser, now) => {
    if (pendingUser === null) {
      user = null;
      return false;
    }
    if (pendingUser !== user) {
      user = pendingUser;
      since = now;
    }
    return pendingPollInterval(now - since);
  };
}
