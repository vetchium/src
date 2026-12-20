import { check } from "k6";
import type { Options } from "k6/options";
import type {
  ApplicationReference,
  ApplyToOpeningRequest,
} from "typespec/hub/applications/applications";
import type { FollowUserRequest } from "typespec/hub/follows/follows";
import type {
  ListOrgOpeningsRequest,
  ListOrgOpeningsResponse,
} from "typespec/hub/openings/public";
import type {
  CreatePostRequest,
  ListPostsRequest,
  ListPostsResponse,
  Post,
} from "typespec/hub/posts/posts";
import type { ReplyRequest } from "typespec/hub/posts/replies";
import type {
  ApplicationDetail,
  ApplicationSummary,
  ListApplicationsRequest,
  ListApplicationsResponse,
} from "typespec/orgs/applications/applications";
import type {
  CreatePipelineTemplateRequest,
  PipelineTemplate,
} from "typespec/orgs/hiring/pipelines";
import type {
  CreateOpeningRequest,
  ListOpeningsRequest,
  ListOpeningsResponse,
  RequestOpeningChangeRequest,
} from "typespec/orgs/openings/openings";
import type { OrgOpening } from "typespec/orgs/openings/types";
import {
  type HubUser,
  hubUsers,
  type OrgAccount,
  type OrgUser,
  orgs,
  regions,
} from "./accounts.ts";
import { hub, orgs as orgsApi } from "./client.ts";
import { openingContent } from "./content.ts";
import { crossRegion, intEnv } from "./env.ts";
import {
  extendOffer,
  openingStages,
  scheduleInterview,
  shortlist,
} from "./pipeline.ts";

// The content phases of a sizing (PRF-LOAD-005). Each phase is one k6 run:
// the new Orgs create and publish Openings (seed-orgs), the new Hub users
// follow, post, reply, and apply (seed-hub), and the new Org users work the
// applications that arrived (seed-pipeline). load.sh runs them in that order,
// so each Opening and application exists before the phase that needs it.

const openingsPerOrg = intEnv("OPENINGS_PER_ORG", 10);
const postsPerUser = intEnv("POSTS_PER_USER", 3);
const followsPerUser = intEnv("FOLLOWS_PER_USER", 10);
const applicationsPerUser = intEnv("APPLICATIONS_PER_USER", 2);
const seedVUs = intEnv("SEED_VUS", 20);
// Candidacies one Org user moves through the pipeline.
const candidaciesPerOrgUser = 20;

// The accounts the previous sizing already holds have their content; a phase
// creates content only for the accounts after them. Follows and applications
// may still target any account or Opening.
const prevHubUsers = intEnv("PREV_HUB_USERS", 0);
const prevOrgs = intEnv("PREV_ORGS", 0);

/**
 * Runs a phase's iterations on SEED_VUS VUs. An iteration that maxDuration
 * cuts short is not counted, so a phase that runs out of time fails its
 * iterations threshold, and k6 exits 99, as for a failed check.
 */
export function seedOptions(iterations: number): Options {
  if (iterations < 1) {
    throw new Error("the phase has no new account: check PREV_* and accounts");
  }
  return {
    scenarios: {
      seed: {
        executor: "shared-iterations",
        vus: Math.max(1, Math.min(seedVUs, iterations)),
        iterations,
        maxDuration: "6h",
      },
    },
    thresholds: {
      checks: [{ threshold: "rate==1", abortOnFail: false }],
      iterations: [{ threshold: `count>=${iterations}`, abortOnFail: false }],
    },
  };
}

function newOrgs(region: string): number {
  return Math.max(0, orgs(region).length - prevOrgs);
}

function newHubUsers(region: string): number {
  return Math.max(0, hubUsers(region).length - prevHubUsers);
}

// Every Org has the same number of users (PRF-SEED-005).
function usersPerOrg(): number {
  for (const region of regions) {
    const first = orgs(region)[0];
    if (first !== undefined) return first.users.length;
  }
  return 0;
}

export function newOrgCount(): number {
  return regions.reduce((sum, region) => sum + newOrgs(region), 0);
}

export function newHubUserCount(): number {
  return regions.reduce((sum, region) => sum + newHubUsers(region), 0);
}

export function newOrgUserCount(): number {
  return newOrgCount() * usersPerOrg();
}

// The iteration number picks the account, so every new account of every
// region runs exactly once.
function orgAt(iteration: number): { region: string; index: number } {
  let remaining = iteration;
  for (const region of regions) {
    const count = newOrgs(region);
    if (remaining < count) return { region, index: prevOrgs + remaining };
    remaining -= count;
  }
  throw new Error(`iteration ${iteration} is past the last Org`);
}

function hubUserAt(iteration: number): { region: string; index: number } {
  let remaining = iteration;
  for (const region of regions) {
    const count = newHubUsers(region);
    if (remaining < count) return { region, index: prevHubUsers + remaining };
    remaining -= count;
  }
  throw new Error(`iteration ${iteration} is past the last Hub user`);
}

function otherRegion(region: string): string {
  const others = regions.filter((candidate) => candidate !== region);
  return (others[0] ?? region) as string;
}

/** One new Org creates a pipeline template and its Openings, and publishes them. */
export function seedOrg(iteration: number): void {
  const { region, index: orgIndex } = orgAt(iteration);
  const org = orgs(region)[orgIndex] as OrgAccount;
  const admin = orgsApi(region, (org.users[0] as OrgUser).token);
  const manager = (org.users[0] as OrgUser).email;
  const recruiter = (org.users[1 % org.users.length] as OrgUser).email;
  const template = admin.post<PipelineTemplate>(
    "create-pipeline-template",
    {
      name: "Profiling pipeline",
      stages: [
        { name: "Screen", kind: "review" },
        { name: "Interview", kind: "interview" },
      ],
    } satisfies CreatePipelineTemplateRequest,
    { expect: 201 },
  ).body as PipelineTemplate;
  for (let index = 0; index < openingsPerOrg; index++) {
    const request: CreateOpeningRequest = {
      content: openingContent(orgIndex, index),
      hiring_manager_email: manager,
      recruiter_email: recruiter,
      team_member_emails: [],
      pipeline_template_id: template.id,
    };
    const created = admin.post<OrgOpening>("create-opening", request, {
      expect: 201,
    }).body as OrgOpening;
    const publish: RequestOpeningChangeRequest = {
      opening_number: created.opening_number,
      version: created.version,
      kind: "publish",
    };
    admin.post("request-opening-change", publish);
  }
}

/** One new Hub user posts, follows, replies, and applies. */
export function seedHubUser(iteration: number): void {
  const { region, index } = hubUserAt(iteration);
  const self = hubUsers(region)[index] as HubUser;
  const api = hub(region, self.token);

  let ownPost: Post | undefined;
  for (let n = 0; n < postsPerUser; n++) {
    const request: CreatePostRequest = {
      body: `Profiling post ${n + 1} from ${self.handle}: sharing what I am learning about hiring and networking.`,
    };
    const post = api.post<Post>("posts/create", request, { expect: 201 }).body;
    ownPost ??= post;
  }

  // Distinct follow targets: a counter per region walks that region's users
  // from the follower's own position, skipping the follower.
  const walked: Record<string, number> = {};
  let firstTarget: { region: string; handle: string } | undefined;
  for (let n = 0; n < followsPerUser; n++) {
    const targetRegion = crossRegion(index, n) ? otherRegion(region) : region;
    const users = hubUsers(targetRegion);
    const step = (walked[targetRegion] ?? 0) + 1;
    if (step >= users.length) continue;
    walked[targetRegion] = step;
    const target = users[(index + step) % users.length] as HubUser;
    const request: FollowUserRequest = { user: target.handle };
    api.post("follows/follow", request, {
      expect: [202, 204],
      target: targetRegion,
    });
    firstTarget ??= { region: targetRegion, handle: target.handle };
  }

  // A reply under a followed user's first post, or under one's own.
  if (firstTarget !== undefined) {
    const list: ListPostsRequest = { owner: firstTarget.handle, limit: 1 };
    const theirs = api.post<ListPostsResponse>("posts/list", list, {
      target: firstTarget.region,
    }).body?.posts[0];
    if (theirs !== undefined) {
      const reply: ReplyRequest = {
        owner: firstTarget.handle,
        post_id: theirs.post_id,
        body: "Thanks for sharing this.",
      };
      api.post("posts/reply", reply, {
        expect: [200, 202],
        target: firstTarget.region,
      });
    }
  }
  if (ownPost !== undefined) {
    const reply: ReplyRequest = {
      owner: self.handle,
      post_id: ownPost.post_id,
      body: "Adding a note to my own post.",
    };
    api.post("posts/reply", reply, { expect: [200, 202] });
  }

  // Applications: distinct (Org, Opening) pairs, a third of them in the other
  // region. An Org without a published Opening is skipped, which the check
  // below reports.
  const applied = new Set<string>();
  for (let n = 0; n < applicationsPerUser; n++) {
    const targetRegion = crossRegion(index, n + followsPerUser)
      ? otherRegion(region)
      : region;
    const candidates = orgs(targetRegion);
    const org = candidates[(index * 3 + n * 5) % candidates.length] as {
      domain: string;
    };
    const list: ListOrgOpeningsRequest = { domain: org.domain };
    const openings =
      api.post<ListOrgOpeningsResponse>("list-org-openings", list, {
        target: targetRegion,
      }).body?.openings ?? [];
    const found = check(openings, {
      "an Org has a published Opening to apply to": (list) => list.length > 0,
    });
    if (!found) continue;
    for (let tries = 0; tries < openings.length; tries++) {
      const opening = openings[(index + n + tries) % openings.length] as {
        opening_number: number;
      };
      const key = `${targetRegion}/${org.domain}/${opening.opening_number}`;
      if (applied.has(key)) continue;
      applied.add(key);
      const request: ApplyToOpeningRequest = {
        domain: org.domain,
        opening_number: opening.opening_number,
        cover_note: `Applying from ${self.handle}.`,
      };
      api.post<ApplicationReference>("apply-to-opening", request, {
        expect: [201, 202],
        target: targetRegion,
      });
      break;
    }
  }
}

/**
 * One user of a new Org takes the submitted applications whose number leaves
 * its own position as remainder, so no two users move the same one: a third
 * stay in review, a third get an interview, and a third an offer.
 */
export function seedOrgUser(iteration: number): void {
  const perOrg = usersPerOrg();
  const { region, index: orgIndex } = orgAt(Math.floor(iteration / perOrg));
  const position = iteration % perOrg;
  const org = orgs(region)[orgIndex] as OrgAccount;
  const user = org.users[position] as OrgUser;
  const api = orgsApi(region, user.token);
  const listed =
    api.post<ListOpeningsResponse>("list-openings", {
      states: ["published"],
    } satisfies ListOpeningsRequest).body?.openings ?? [];
  let handled = 0;
  for (const opening of listed) {
    if (handled >= candidaciesPerOrgUser) break;
    const stages = openingStages(api, opening.opening_number);
    const request: ListApplicationsRequest = {
      opening_number: opening.opening_number,
      view: "applicants",
      limit: 50,
    };
    const applications: ApplicationSummary[] =
      api.post<ListApplicationsResponse>("list-applications", request).body
        ?.applications ?? [];
    for (const application of applications) {
      if (handled >= candidaciesPerOrgUser) break;
      if (application.state !== "submitted") continue;
      if (application.application_number % perOrg !== position) continue;
      handled++;
      const kind = application.application_number % 3;
      const stage = kind === 0 ? stages.screen : stages.interview;
      const detail = shortlist(
        api,
        opening.opening_number,
        application.application_number,
        application.version,
        stage,
      ) as ApplicationDetail;
      if (kind === 1) scheduleInterview(api, detail, user.email);
      if (kind === 2) extendOffer(api, org.domain, detail);
    }
  }
}
