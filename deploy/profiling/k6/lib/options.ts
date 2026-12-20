import type { Options, Scenario } from "k6/options";
import { durationEnv, intEnv } from "./env.ts";

/** Iterations per second, the ramp, and the hold of the measured traffic. */
export const rate = intEnv("RATE", 50);
export const warmup = durationEnv("WARMUP", "2m");
export const hold = durationEnv("HOLD", "10m");

// The thresholds report; they never stop a run, so one slow minute still leaves
// the whole run's dashboards (PRF-LOAD-010).
export const thresholds: NonNullable<Options["thresholds"]> = {
  http_req_failed: [{ threshold: "rate<0.01", abortOnFail: false }],
  http_req_duration: [{ threshold: "p(99)<1000", abortOnFail: false }],
};

/**
 * A scenario that ramps from 0 to `share` of RATE over WARMUP, then holds that
 * rate for HOLD. The rate is counted per 10 seconds, so a small share of a
 * small RATE stays a whole number. k6 starts with a few VUs and adds more up
 * to 20 for each iteration per second, so iterations of up to 20 s keep the
 * rate. k6 drops an iteration only when every VU waits, which then fails the
 * sizing (PRF-SIZ-005).
 */
export function arrivalScenario(exec: string, share: number): Scenario {
  const perSecond = rate * share;
  const target = Math.max(1, Math.round(perSecond * 10));
  return {
    executor: "ramping-arrival-rate",
    exec,
    startRate: 0,
    timeUnit: "10s",
    stages: [
      { duration: warmup, target },
      { duration: hold, target },
    ],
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
