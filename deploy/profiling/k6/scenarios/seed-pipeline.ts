import exec from "k6/execution";
import { newOrgUserCount, seedOptions, seedOrgUser } from "../lib/seeding.ts";

// A content phase (PRF-LOAD-005): the new Org users move candidacies, schedule
// interviews, and make offers.
export const options = seedOptions(newOrgUserCount());

export default function (): void {
  seedOrgUser(exec.scenario.iterationInTest);
}
