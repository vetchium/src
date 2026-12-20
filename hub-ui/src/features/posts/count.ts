/**
 * A reply, quote, or Repeat count as the Hub portal shows it: exact below
 * 1,000, then compact in the active locale (`1.2K`, `3.4M`). Counts lag by up
 * to a minute, so a precise figure would claim more than the server knows.
 */
export function formatCount(count: number, locale: string): string {
  return new Intl.NumberFormat(locale, { notation: "compact" }).format(count);
}
