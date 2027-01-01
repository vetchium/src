export type SetupStep = "opening" | "people" | "plan";

export interface SetupState {
  /** Openings the Org ever created; undefined when the user may not create
   * one or the count is not known. */
  openings: number | undefined;
  /** Seats in use; undefined when the user may not invite anyone or the count
   * is not known. */
  seats: number | undefined;
  changesPlan: boolean;
  paid: boolean;
}

/**
 * The steps to show on Home, or none when nothing is left to set up. Free is
 * a plan an Org may keep, so the plan step alone never holds the card open.
 */
export function setupSteps({
  openings,
  seats,
  changesPlan,
  paid,
}: SetupState): { key: SetupStep; done: boolean }[] {
  const work: { key: SetupStep; done: boolean }[] = [];
  if (openings !== undefined) {
    work.push({ key: "opening", done: openings > 0 });
  }
  if (seats !== undefined) work.push({ key: "people", done: seats > 1 });
  if (work.every((step) => step.done)) return [];
  return changesPlan ? [...work, { key: "plan", done: paid }] : work;
}
