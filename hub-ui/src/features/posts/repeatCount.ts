/**
 * A Repeat or Undo repeat the viewer made that the server's count does not
 * show yet: the post owner's tenant counts it after the answer (PST-RPT-007).
 */
export interface PendingRepeatCount {
  /** The server's count when the viewer acted. */
  stale: number;
  shown: number;
}

/** The pending number holds only while the server still answers the old one. */
export function shownRepeatCount(
  server: number,
  pending: PendingRepeatCount | undefined,
): number {
  return pending?.stale === server ? pending.shown : server;
}

export function countRepeat(
  server: number,
  pending: PendingRepeatCount | undefined,
  change: 1 | -1,
): PendingRepeatCount {
  return {
    stale: server,
    shown: Math.max(0, shownRepeatCount(server, pending) + change),
  };
}
