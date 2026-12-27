import { Counter } from "k6/metrics";
import type { ApplyToOpeningRequest } from "typespec/hub/applications/applications";
import type { FollowUserRequest } from "typespec/hub/follows/follows";
import type {
  GetOrgOpeningRequest,
  ListOrgOpeningsRequest,
  ListOrgOpeningsResponse,
} from "typespec/hub/openings/public";
import type {
  SearchOpeningsRequest,
  SearchOpeningsResponse,
} from "typespec/hub/openings/search";
import type { CreatePostRequest } from "typespec/hub/posts/posts";
import type { ReplyRequest } from "typespec/hub/posts/replies";
import type {
  ListTimelineRequest,
  ListTimelineResponse,
} from "typespec/hub/posts/timeline";
import type {
  ListApplicationsRequest,
  ListApplicationsResponse,
} from "typespec/orgs/applications/applications";
import type {
  ListOpeningsRequest,
  ListOpeningsResponse,
} from "typespec/orgs/openings/openings";
import {
  hubUsers,
  orgs,
  pickHubUser,
  pickOrg,
  pickOrgUser,
  pickRegion,
  regions,
} from "./accounts.ts";
import { hub, orgs as orgsApi } from "./client.ts";
import { crossRegionShare } from "./env.ts";
import {
  extendOffer,
  getApplication,
  moveStage,
  openingStages,
  raced,
  type Stages,
  scheduleInterview,
  shortlist,
} from "./pipeline.ts";

// Iterations that found no candidacy to move; the Pipeline dashboards show them
// beside the iteration rate, because a run that mostly finds nothing measures
// nothing.
const pipelineEmpty = new Counter("pipeline_empty");

function randomRegion(): string {
  return regions[Math.floor(Math.random() * regions.length)] as string;
}

function randomIndex(length: number): number {
  return Math.floor(Math.random() * length);
}

// A handle names its home region: `prf<region>00-<number>`.
function regionOfHandle(handle: string): string {
  return regions.find((region) => handle.startsWith(`prf${region}00-`)) ?? "";
}

/** Reads the Timeline 80%, posts 10%, replies 5%, and follows 5% (PRF-LOAD-006). */
export function timelineIteration(): void {
  const region = randomRegion();
  const user = pickHubUser(region);
  const api = hub(region, user.token);
  const roll = Math.random();
  const timeline: ListTimelineRequest = { limit: 20 };
  if (roll < 0.8) {
    api.post<ListTimelineResponse>("timeline/list", timeline);
  } else if (roll < 0.9) {
    const request: CreatePostRequest = {
      body: `Profiling post from ${user.handle} at ${Date.now()}.`,
    };
    api.post("posts/create", request, { expect: 201 });
  } else if (roll < 0.95) {
    // Replies go under a post the Timeline just showed, which may belong to a
    // user of the other region.
    const first = api.post<ListTimelineResponse>("timeline/list", timeline).body
      ?.posts[0];
    if (first === undefined) return;
    const request: ReplyRequest = {
      owner: first.owner.handle,
      post_id: first.post_id,
      body: "Thanks for sharing this.",
    };
    api.post("posts/reply", request, {
      expect: [200, 202],
      target: regionOfHandle(first.owner.handle),
    });
  } else {
    const targetRegion = pickRegion(region, crossRegionShare);
    const users = hubUsers(targetRegion);
    const target = users[randomIndex(users.length)] as { handle: string };
    if (target.handle === user.handle) return;
    const request: FollowUserRequest = { user: target.handle };
    // 204 when the follow is in place, 202 while the other region answers.
    api.post("follows/follow", request, {
      expect: [202, 204],
      target: targetRegion,
    });
  }
}

interface KnownOpening {
  region: string;
  domain: string;
  opening: number;
}

// What this VU has seen of the Openings, so a view or an apply names a real
// Opening without a lookup of its own. Module state is per VU.
const knownOpenings: KnownOpening[] = [];
const knownOpeningsLimit = 200;

function remember(entry: KnownOpening): void {
  if (knownOpenings.length >= knownOpeningsLimit) {
    knownOpenings[randomIndex(knownOpenings.length)] = entry;
  } else {
    knownOpenings.push(entry);
  }
}

// A search result names no region; the seeded Org with its domain does.
let orgRegions: Map<string, string> | undefined;

function regionOfDomain(domain: string, home: string): string {
  orgRegions ??= new Map(
    regions.flatMap((region) =>
      orgs(region).map((org): [string, string] => [org.domain, region]),
    ),
  );
  return orgRegions.get(domain) ?? home;
}

// Searches the Openings of every region, or lists an Org's Openings, 30% of
// those in the other region.
function browseOpenings(home: string, api: ReturnType<typeof hub>): void {
  if (Math.random() < 0.5) {
    const request: SearchOpeningsRequest = { limit: 20 };
    const found = api.post<SearchOpeningsResponse>("search-openings", request)
      .body?.openings;
    for (const result of found ?? []) {
      remember({
        region: regionOfDomain(result.org.domain, home),
        domain: result.org.domain,
        opening: result.opening.opening_number,
      });
    }
    return;
  }
  const targetRegion = pickRegion(home, crossRegionShare);
  const candidates = orgs(targetRegion);
  const org = candidates[randomIndex(candidates.length)] as { domain: string };
  const request: ListOrgOpeningsRequest = { domain: org.domain, limit: 20 };
  const listed = api.post<ListOrgOpeningsResponse>(
    "list-org-openings",
    request,
    { target: targetRegion },
  ).body?.openings;
  for (const opening of listed ?? []) {
    remember({
      region: targetRegion,
      domain: org.domain,
      opening: opening.opening_number,
    });
  }
}

/** Lists or searches Openings 60%, views one 30%, applies 10% (PRF-LOAD-007). */
export function openingsIteration(): void {
  const region = randomRegion();
  const api = hub(region, pickHubUser(region).token);
  const roll = Math.random();
  if (roll < 0.6) {
    browseOpenings(region, api);
    return;
  }
  if (knownOpenings.length === 0) browseOpenings(region, api);
  const known = knownOpenings[randomIndex(knownOpenings.length)];
  if (known === undefined) return;
  if (roll < 0.9) {
    const request: GetOrgOpeningRequest = {
      domain: known.domain,
      opening_number: known.opening,
    };
    api.post("get-org-opening", request, { target: known.region });
    return;
  }
  const request: ApplyToOpeningRequest = {
    domain: known.domain,
    opening_number: known.opening,
    cover_note: "Applying during a profiling run.",
  };
  // 202 while the other region answers; 409 when this user already applied to
  // the Opening, as the seeded users did.
  api.post("apply-to-opening", request, {
    expect: [201, 202, 409],
    target: known.region,
  });
}

// Published Openings of an Org and their stages, read once per VU.
const orgOpenings = new Map<string, { opening: number; stages: Stages }[]>();

function openingsOf(
  api: ReturnType<typeof orgsApi>,
  domain: string,
): { opening: number; stages: Stages }[] {
  const cached = orgOpenings.get(domain);
  if (cached !== undefined) return cached;
  const request: ListOpeningsRequest = { states: ["published"], limit: 50 };
  const listed =
    api.post<ListOpeningsResponse>("list-openings", request).body?.openings ??
    [];
  const entries = listed.map((summary) => ({
    opening: summary.opening_number,
    stages: openingStages(api, summary.opening_number),
  }));
  orgOpenings.set(domain, entries);
  return entries;
}

/**
 * An Org user lists the applications of an Opening, views one, and takes it one
 * step on: shortlist, move to the interview stage, schedule the interview, then
 * extend the offer (PRF-LOAD-008).
 */
export function pipelineIteration(): void {
  const region = randomRegion();
  const org = pickOrg(region, randomIndex(orgs(region).length));
  const user = pickOrgUser(org);
  const api = orgsApi(region, user.token);
  const entries = openingsOf(api, org.domain);
  const entry = entries[randomIndex(entries.length)];
  if (entry === undefined) {
    pipelineEmpty.add(1, { region });
    return;
  }
  // New applications wait in the applicants view; shortlisting moves them to
  // the candidates view, where the later steps (move, interview, offer) apply.
  const view = Math.random() < 0.3 ? "applicants" : "candidates";
  const wanted = view === "applicants" ? "submitted" : "in_pipeline";
  const request: ListApplicationsRequest = {
    opening_number: entry.opening,
    view,
    limit: 50,
  };
  let page = api.post<ListApplicationsResponse>(
    "list-applications",
    request,
  ).body;
  let candidates = (page?.applications ?? []).filter(
    (application) => application.state === wanted,
  );
  if (candidates.length === 0 && page?.next_pagination_key !== undefined) {
    page = api.post<ListApplicationsResponse>("list-applications", {
      ...request,
      pagination_key: page.next_pagination_key,
    }).body;
    candidates = (page?.applications ?? []).filter(
      (application) => application.state === wanted,
    );
  }
  const chosen = candidates[randomIndex(candidates.length)];
  if (chosen === undefined) {
    pipelineEmpty.add(1, { region });
    return;
  }
  const detail = getApplication(api, entry.opening, chosen.application_number);
  if (detail.state === "submitted") {
    shortlist(
      api,
      entry.opening,
      detail.application_number,
      detail.version,
      entry.stages.screen,
      raced,
    );
  } else if (detail.current_stage?.kind === "review") {
    moveStage(
      api,
      entry.opening,
      detail.application_number,
      detail.version,
      entry.stages.interview,
      raced,
    );
  } else if (detail.interviews.length === 0) {
    scheduleInterview(api, detail, user.email, raced);
  } else if (detail.offers.length === 0) {
    extendOffer(api, org.domain, detail, raced);
  } else {
    pipelineEmpty.add(1, { region });
  }
}
