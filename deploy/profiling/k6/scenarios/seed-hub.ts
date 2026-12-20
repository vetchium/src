import exec from "k6/execution";
import { newHubUserCount, seedHubUser, seedOptions } from "../lib/seeding.ts";

// A content phase (PRF-LOAD-005): the new Hub users post, follow, reply, and
// apply.
export const options = seedOptions(newHubUserCount());

export default function (): void {
  seedHubUser(exec.scenario.iterationInTest);
}
