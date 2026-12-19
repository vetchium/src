import { arrivalScenario, loadOptions } from "../lib/options.ts";
import { timelineIteration } from "../lib/workloads.ts";

export const options = loadOptions({
  timeline: arrivalScenario("timeline", 1),
});

export function timeline(): void {
  timelineIteration();
}
