import { check } from "k6";
import exec from "k6/execution";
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
import { hubUsers, type OrgAccount, orgs, regions } from "../lib/accounts.ts";
import { hub, orgs as orgsApi } from "../lib/client.ts";
import { openingContent } from "../lib/content.ts";
import { crossRegion, intEnv } from "../lib/env.ts";
import {
  extendOffer,
  openingStages,
  scheduleInterview,
  shortlist,
} from "../lib/pipeline.ts";

const openingsPerOrg = intEnv("OPENINGS_PER_ORG", 10);
const postsPerUser = intEnv("POSTS_PER_USER", 3);
const followsPerUser = intEnv("FOLLOWS_PER_USER", 10);
const applicationsPerUser = intEnv("APPLICATIONS_PER_USER", 2);
// Candidacies one Org user moves through the pipeline in the last phase.
const candidaciesPerOrgUser = 20;

// The accounts the previous sizing already holds have their content; this run
// creates content only for the accounts after them (PRF-LOAD-005). Follows and
// applications may still target any account or Opening.
const prevHubUsers = intEnv("PREV_HUB_USERS", 0);
const prevOrgs = intEnv("PREV_ORGS", 0);

const newHubUsers = regions.reduce(
  (sum, region) => sum + Math.max(0, hubUsers(region).length - prevHubUsers),
  0,
);

// Three phases in order: the new Orgs create and publish Openings (setup), the
// new Hub users follow, post, reply, and apply (the scenario), and the new
// Org users work the applications that arrived (teardown). Each Opening and
// application exists before the phase that needs it starts.
export const options: Options = {
  scenarios: {
    hub: {
      executor: "shared-iterations",
      vus: intEnv("SEED_VUS", 20),
      iterations: newHubUsers,
      maxDuration: "6h",
    },
  },
  setupTimeout: "6h",
  teardownTimeout: "6h",
  thresholds: {
    checks: [{ threshold: "rate==1", abortOnFail: false }],
  },
};

export function setup(): void {
  for (const region of regions) {
    const list = orgs(region);
    for (let orgIndex = prevOrgs; orgIndex < list.length; orgIndex++) {
      const org = list[orgIndex] as OrgAccount;
      const admin = orgsApi(region, (org.users[0] as { token: string }).token);
      const manager = (org.users[0] as { email: string }).email;
      const recruiter = (org.users[1 % org.users.length] as { email: string })
        .email;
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
  }
}

// The global iteration number picks the user, so every new Hub user of every
// region runs exactly once.
function userAt(iteration: number): { region: string; index: number } {
  let remaining = iteration;
  for (const region of regions) {
    const count = Math.max(0, hubUsers(region).length - prevHubUsers);
    if (remaining < count) return { region, index: prevHubUsers + remaining };
    remaining -= count;
  }
  throw new Error(`iteration ${iteration} is past the last Hub user`);
}

function otherRegion(region: string): string {
  const others = regions.filter((candidate) => candidate !== region);
  return (others[0] ?? region) as string;
}

export default function (): void {
  const { region, index } = userAt(exec.scenario.iterationInTest);
  const self = hubUsers(region)[index] as { handle: string; token: string };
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
    const target = users[(index + step) % users.length] as { handle: string };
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
  // region. An Org that has no published Opening yet is skipped, which the
  // check below reports.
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

// Each Org user takes the submitted applications whose number leaves its own
// remainder, so no two users move the same one: a third stay in review, a
// third get an interview, and a third an offer.
export function teardown(): void {
  for (const region of regions) {
    const list = orgs(region);
    for (let orgIndex = prevOrgs; orgIndex < list.length; orgIndex++) {
      const org = list[orgIndex] as OrgAccount;
      org.users.forEach((user, position) => {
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
            api.post<ListApplicationsResponse>("list-applications", request)
              .body?.applications ?? [];
          for (const application of applications) {
            if (handled >= candidaciesPerOrgUser) break;
            if (application.state !== "submitted") continue;
            if (application.application_number % org.users.length !== position)
              continue;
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
      });
    }
  }
}
