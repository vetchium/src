import { durationSeconds } from "../lib/env.ts";
import { arrivalScenario, hold, loadOptions, warmup } from "../lib/options.ts";
import {
  openingsIteration,
  pipelineIteration,
  timelineIteration,
} from "../lib/workloads.ts";

// The measured traffic: 60% of RATE reads and writes the Timeline, 30% browses
// Openings, and 10% works the hiring pipeline (PRF-LOAD-009). Every share ramps
// over WARMUP, then holds for HOLD.
export const options = loadOptions({
  timeline: arrivalScenario("timeline", 0.6),
  openings: arrivalScenario("openings", 0.3),
  pipeline: arrivalScenario("pipeline", 0.1),
});

// The scenarios start when setup() returns, so the hold begins one WARMUP
// later. load.sh reads these lines from the k6 log to bound the evaluation.
export function setup(): void {
  const start = Math.floor(Date.now() / 1000) + durationSeconds(warmup);
  console.log(`PROFILING_HOLD_START=${start}`);
  console.log(`PROFILING_HOLD_END=${start + durationSeconds(hold)}`);
}

export function timeline(): void {
  timelineIteration();
}

export function openings(): void {
  openingsIteration();
}

export function pipeline(): void {
  pipelineIteration();
}
