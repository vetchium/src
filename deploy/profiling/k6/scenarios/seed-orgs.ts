import exec from "k6/execution";
import { newOrgCount, seedOptions, seedOrg } from "../lib/seeding.ts";

// A content phase (PRF-LOAD-005): the new Orgs create and publish Openings.
export const options = seedOptions(newOrgCount());

export default function (): void {
  seedOrg(exec.scenario.iterationInTest);
}
