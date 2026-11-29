/**
 * How long to wait before reading a pending follow's relationship state
 * again: every 5 seconds for the first minute, every 30 seconds for the next
 * four minutes, then never. A reload or a return to the window reads it
 * again. `updates` counts the reads so far.
 */
export const pendingPollSchedule = {
  fastUpdates: 12,
  fastMilliseconds: 5000,
  slowUpdates: 8,
  slowMilliseconds: 30000,
} as const;

export function pendingPollInterval(updates: number): number | false {
  const { fastUpdates, fastMilliseconds, slowUpdates, slowMilliseconds } =
    pendingPollSchedule;
  if (updates < fastUpdates) return fastMilliseconds;
  if (updates < fastUpdates + slowUpdates) return slowMilliseconds;
  return false;
}
