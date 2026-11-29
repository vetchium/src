import type { FollowerRange } from "typespec/hub/profile/public";

/** The locale key of each follower range (PST-UI-015). */
export const followerRangeKeys: Record<FollowerRange, string> = {
  none: "follows.range.none",
  "1-9": "follows.range.from1",
  "10-99": "follows.range.from10",
  "100-999": "follows.range.from100",
  "1000-9999": "follows.range.from1000",
  "10000-99999": "follows.range.from10000",
  "100000+": "follows.range.from100000",
};
