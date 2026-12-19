// k6 passes only the variables the Compose service lists, so every tunable a
// scenario reads is named here.

export function intEnv(name: string, fallback: number): number {
  const raw = __ENV[name];
  if (raw === undefined || raw === "") return fallback;
  const value = Number(raw);
  if (!Number.isInteger(value) || value < 0) {
    throw new Error(`${name} must be a non-negative integer, got ${raw}`);
  }
  return value;
}

export function stringEnv(name: string, fallback: string): string {
  const raw = __ENV[name];
  return raw === undefined || raw === "" ? fallback : raw;
}

/** A k6 duration such as 30s, 5m, or 1h. */
export function durationEnv(name: string, fallback: string): string {
  const value = stringEnv(name, fallback);
  if (!/^\d+(ms|s|m|h)$/.test(value)) {
    throw new Error(
      `${name} must be a duration such as 90s or 5m, got ${value}`,
    );
  }
  return value;
}

/** The share of follows, applications, and reads that cross regions. */
export const crossRegionShare = 0.3;

// A stable pseudo-random draw from small integers, so a seeding run decides
// the same way for the same user and step.
export function crossRegion(user: number, step: number): boolean {
  return (user * 7 + step * 3) % 10 < crossRegionShare * 10;
}

const unitSeconds: Record<string, number> = { ms: 0.001, s: 1, m: 60, h: 3600 };

/** Whole seconds of a duration made by `durationEnv`, at least 1. */
export function durationSeconds(duration: string): number {
  const match = /^(\d+)(ms|s|m|h)$/.exec(duration);
  if (match === null) throw new Error(`not a duration: ${duration}`);
  const unit = unitSeconds[match[2] as string] as number;
  return Math.max(1, Math.round(Number(match[1]) * unit));
}
