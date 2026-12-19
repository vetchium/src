import type { Options, Scenario } from "k6/options";
import { durationEnv, durationSeconds, intEnv } from "./env.ts";

/** Iterations per second and run length of every load scenario. */
export const rate = intEnv("RATE", 50);
export const duration = durationEnv("DURATION", "10m");

// The thresholds report; they never stop a run, so one slow minute still leaves
// the whole run's dashboards (PRF-LOAD-010).
export const thresholds: NonNullable<Options["thresholds"]> = {
  http_req_failed: [{ threshold: "rate<0.01", abortOnFail: false }],
  http_req_duration: [{ threshold: "p(99)<1000", abortOnFail: false }],
};

/**
 * A scenario that ramps to `share` of RATE over the first 20% of DURATION and
 * holds. The rate is counted per 10 seconds, so a small share of a small RATE
 * stays a whole number.
 */
export function arrivalScenario(exec: string, share: number): Scenario {
  const total = durationSeconds(duration);
  const ramp = Math.max(1, Math.floor(total * 0.2));
  const perSecond = rate * share;
  const target = Math.max(1, Math.round(perSecond * 10));
  const stages = [{ duration: `${ramp}s`, target }];
  if (total > ramp) stages.push({ duration: `${total - ramp}s`, target });
  return {
    executor: "ramping-arrival-rate",
    exec,
    startRate: 0,
    timeUnit: "10s",
    stages,
    preAllocatedVUs: Math.max(10, Math.ceil(perSecond)),
    maxVUs: Math.max(100, Math.ceil(perSecond * 20)),
  };
}

export function loadOptions(scenarios: Record<string, Scenario>): Options {
  return {
    scenarios,
    thresholds,
    summaryTrendStats: ["avg", "min", "med", "max", "p(90)", "p(95)", "p(99)"],
  };
}
