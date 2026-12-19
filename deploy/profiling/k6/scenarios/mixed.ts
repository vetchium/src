import { arrivalScenario, loadOptions } from "../lib/options.ts";
import {
  openingsIteration,
  pipelineIteration,
  timelineIteration,
} from "../lib/workloads.ts";

// 60% of RATE reads and writes the Timeline, 30% browses Openings, and 10%
// works the hiring pipeline (PRF-LOAD-009).
export const options = loadOptions({
  timeline: arrivalScenario("timeline", 0.6),
  openings: arrivalScenario("openings", 0.3),
  pipeline: arrivalScenario("pipeline", 0.1),
});

export function timeline(): void {
  timelineIteration();
}

export function openings(): void {
  openingsIteration();
}

export function pipeline(): void {
  pipelineIteration();
}
