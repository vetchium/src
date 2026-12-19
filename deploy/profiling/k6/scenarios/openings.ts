import { arrivalScenario, loadOptions } from "../lib/options.ts";
import { openingsIteration } from "../lib/workloads.ts";

export const options = loadOptions({
  openings: arrivalScenario("openings", 1),
});

export function openings(): void {
  openingsIteration();
}
