import { arrivalScenario, loadOptions } from "../lib/options.ts";
import { pipelineIteration } from "../lib/workloads.ts";

export const options = loadOptions({
  pipeline: arrivalScenario("pipeline", 1),
});

export function pipeline(): void {
  pipelineIteration();
}
