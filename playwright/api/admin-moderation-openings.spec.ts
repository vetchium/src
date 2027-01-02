import type { APIResponse } from "@playwright/test";
import type { ListOrgOpeningsResponse } from "typespec/hub/openings/public";
import type { SearchOpeningsResponse } from "typespec/hub/openings/search";
import type {
  ApplicationDetail,
  ListApplicationHistoryResponse,
} from "typespec/orgs/applications/applications";
import type { ListWorkQueueResponse } from "typespec/orgs/marketplace/work/work";
import type {
  ListOpeningHistoryResponse,
  ListOpeningsResponse,
} from "typespec/orgs/openings/openings";
import type { OrgOpening } from "typespec/orgs/openings/types";
import { OpeningNotAcceptingError } from "typespec/problem/hub/applications";
import {
  OpeningHiddenError as HubOpeningHiddenError,
  OpeningNotFoundError,
} from "typespec/problem/hub/openings";
import { OpeningHiddenError } from "typespec/problem/orgs/openings";
import { expect, test } from "../lib/admin-fixtures.ts";
import { seedApplication } from "../lib/hiring-seed.ts";
import { HubAPI, hubIdempotencyKey } from "../lib/hub-api.ts";
import { type Applicant, myApplication } from "../lib/hub-applicant.ts";
import {
  Cast,
  expectPost,
  expectProblem,
  HubPostsAPI,
  HubQuotesAPI,
  type PostUser,
} from "../lib/hub-posts.ts";
import {
  AdminModerationAPI,
  cleanupCastCases,
  cleanupModerationCases,
} from "../lib/moderation.ts";
import { detailOf, openingContent, utcDate } from "../lib/orgs-applications.ts";
import { activate, asProvider } from "../lib/orgs-marketplace.ts";
import {
  assign,
  candidate,
  routed,
  type World,
  withWorld,
} from "../lib/orgs-routing.ts";
import { HUB_PORTAL } from "../lib/portals.ts";

async function opening(world: World): Promise<OrgOpening> {
  const { consumer } = world.pair;
  const response = await consumer.api.getOpening(consumer.owner, {
    opening_number: world.opening.opening_number,
  });
  expect(response.status(), await response.text()).toBe(200);
  return (await response.json()) as OrgOpening;
}

async function listed(world: World) {
  const { consumer } = world.pair;
  const response = await consumer.api.listOpenings(consumer.owner);
  expect(response.status(), await response.text()).toBe(200);
  return ((await response.json()) as ListOpeningsResponse).openings.find(
    (item) => item.opening_number === world.opening.opening_number,
  );
}

/** Which of the Hub's three reads of Openings show this one to `viewer`. */
async function hubReads(world: World, viewer: PostUser) {
  const hub = new HubAPI(world.request, viewer.tenant);
  const domain = world.hiring.domain;
  const number = world.opening.opening_number;
  const detail = await hub.getOrgOpening(
    { domain, opening_number: number },
    viewer.token,
  );
  if (detail.status() !== 200) {
    await expectProblem(detail, 404, OpeningNotFoundError.type);
  }
  const list = await hub.listOrgOpenings({ domain }, viewer.token);
  expect(list.status(), await list.text()).toBe(200);
  // A keyword search is never cached (OPN-SRCH-018), so it asks the Org's
  // region now.
  const search = await hub.searchOpenings(
    { org_domain: domain, keyword: "Engineer" },
    viewer.token,
  );
  expect(search.status(), await search.text()).toBe(200);
  return {
    detail: detail.status() === 200,
    list: ((await list.json()) as ListOrgOpeningsResponse).openings.some(
      (item) => item.opening_number === number,
    ),
    search: ((await search.json()) as SearchOpeningsResponse).openings.some(
      (item) => item.opening.opening_number === number,
    ),
  };
}

const shown = { detail: true, list: true, search: true };
const leftOut = { detail: false, list: false, search: false };

const options = (applicant: Applicant) => ({
  token: applicant.token,
  idempotencyKey: hubIdempotencyKey(),
});

test("hides, restores, and deletes an Opening", async ({ request }) => {
  test.setTimeout(300_000);
  const cast = new Cast(request);
  const admin = new AdminModerationAPI(request);
  try {
    await withWorld(request, async (world) => {
      const { pair, hiring, panel, check } = world;
      const { consumer, provider } = pair;
      const api = consumer.api;
      const owner = consumer.owner;
      const domain = hiring.domain;
      const number = world.opening.opening_number;
      try {
        const engagement = await activate(pair, "assessment");
        await asProvider(pair, engagement.id, engagement.version);
        await assign(world, engagement.id, world.assess);
        const sourcing = await activate(pair, "sourcing");
        await asProvider(pair, sourcing.id, sourcing.version);
        await assign(world, sourcing.id);
        // The job owner is the agency's own record (MOD-OPN-003).
        const setJobOwner = async (owner_version: number) => {
          const response = await provider.api.setJobOwner(provider.owner, {
            engagement_id: sourcing.id,
            opening_number: number,
            owner_version,
            owner_email: provider.org.emailAddress,
          });
          expect(response.status(), await response.text()).toBe(200);
        };
        const assessed = await routed(
          world,
          await candidate(world, world.assess, "Assessed Applicant"),
          engagement.id,
        );
        const queue = await provider.api.listWorkQueue(provider.owner, {});
        expect(queue.status(), await queue.text()).toBe(200);
        const [work] = ((await queue.json()) as ListWorkQueueResponse).items;
        if (work === undefined) throw new Error("the work queue is empty");

        const submitted = await seedApplication(hiring, number);
        const leaver = await seedApplication(hiring, number);
        const offered = await seedApplication(hiring, number, {
          state: "offered",
          stageId: panel.id,
          applicantTenant: "usa1",
        });
        const interviewed = await seedApplication(hiring, number, {
          state: "in_pipeline",
          stageId: panel.id,
        });
        const checked = await seedApplication(hiring, number, {
          state: "in_pipeline",
          stageId: check.id,
        });
        const at = (application: number, version = 1) => ({
          opening_number: number,
          application_number: application,
          version,
        });
        const interview = {
          start_time: new Date(Date.now() + 7_200_000).toISOString(),
          duration_minutes: 45 as const,
          mode: "video" as const,
          video_url: "https://meet.example.com/room",
          interviewer_emails: [consumer.org.emailAddress],
        };
        const scheduled = await api.scheduleInterview(owner, {
          ...at(interviewed.number, interviewed.version),
          ...interview,
        });
        expect(scheduled.status(), await scheduled.text()).toBe(200);
        const asked = await api.requestBackgroundCheckConsent(owner, {
          ...at(checked.number, checked.version),
          check_types: ["identity"],
        });
        expect(asked.status(), await asked.text()).toBe(200);

        const near = await cast.silver("sgp", "Near Reader");
        const far = await cast.user("usa1", "Far Reader");
        const quotes = new HubQuotesAPI(new HubAPI(request, "sgp"));
        const quoteIt = () =>
          quotes.create(
            {
              target: {
                type: "opening",
                org_domain: domain,
                opening_number: number,
              },
              body: "Look at this job",
            },
            near,
          );
        const quote = await expectPost(await quoteIt(), 201);
        const embed = async () =>
          (
            await expectPost(
              await new HubPostsAPI(new HubAPI(request, "sgp")).get(
                { owner: near.handle, post_id: quote.post_id },
                near.token,
              ),
              200,
            )
          ).embed?.state;
        for (const viewer of [near, far]) {
          expect(await hubReads(world, viewer)).toEqual(shown);
        }

        const moderator = admin.moderator(["admin:moderate_content"]);
        const remover = admin.moderator(["admin:delete_content"]);
        const found = await admin.openCase(
          `${HUB_PORTAL}/org/${domain}/openings/${number}`,
          moderator,
        );
        const deadline = async () =>
          Date.parse(
            (await myApplication(offered.applicant, reference(offered.number)))
              .offer?.respond_by ?? "",
          );
        function reference(application: number) {
          return {
            domain,
            opening_number: number,
            application_number: application,
          };
        }
        const respondBy = await deadline();
        await admin.hideCase(found.case_id, moderator, {
          reason_code: "V201",
          author_text: "This breaks a rule.",
          notify: true,
        });

        // The Org still reads its Opening, with why it is hidden.
        const hidden = await opening(world);
        expect(hidden.moderation).toMatchObject({
          reason_code: "V201",
          author_text: "This breaks a rule.",
        });
        expect(hidden.state).toBe("published");
        expect(await listed(world)).toMatchObject({ hidden: true });
        for (const viewer of [near, far]) {
          expect(await hubReads(world, viewer)).toEqual(leftOut);
        }
        expect(await embed()).toBe("unavailable");
        await expectProblem(await quoteIt(), 404, OpeningNotFoundError.type);

        const newcomer = await cast.user("sgp", "Late Applicant");
        await expectProblem(
          await new HubAPI(request, "sgp").applyToOpening(
            { domain, opening_number: number },
            { token: newcomer.token, idempotencyKey: cast.key(newcomer) },
          ),
          409,
          OpeningNotAcceptingError.type,
        );

        const { version } = hidden;
        const target = { opening_number: number, version };
        const id = at(submitted.number);
        const interviewAt = {
          ...at(interviewed.number, interviewed.version + 1),
          interview_number: 1,
        };
        const letter = "01890000-0000-7000-8000-000000000001";
        const job = {
          engagement_id: work.engagement_id,
          work_id: work.work_id,
        };
        const providerInterview = {
          ...interview,
          interviewer_emails: [provider.org.emailAddress],
        };
        const writes: Record<string, () => Promise<APIResponse>> = {
          saveWorkingCopy: () =>
            api.saveOpeningWorkingCopy(owner, {
              ...target,
              content: openingContent("Changed"),
            }),
          discardWorkingCopy: () =>
            api.discardOpeningWorkingCopy(owner, target),
          discard: () => api.discardOpening(owner, target),
          setTeam: () =>
            api.setOpeningTeam(owner, {
              ...target,
              team_member_emails: [],
            }),
          requestChange: () =>
            api.requestOpeningChange(owner, { ...target, kind: "close" }),
          decideRequest: () =>
            api.decideOpeningRequest(owner, {
              ...target,
              decision: "approve",
            }),
          withdrawRequest: () => api.withdrawOpeningRequest(owner, target),
          replacePipeline: () =>
            api.replaceOpeningPipeline(owner, {
              ...target,
              stages: [{ name: "Call", kind: "review" }],
            }),
          assignProvider: () =>
            api.assignOpeningProvider(owner, {
              opening_number: number,
              engagement_id: engagement.id,
              stage_id: world.assess.id,
            }),
          unassignProvider: () =>
            api.unassignOpeningProvider(owner, {
              opening_number: number,
              engagement_id: engagement.id,
              stage_id: world.assess.id,
            }),
          shortlist: () =>
            api.shortlistApplication(owner, { ...id, stage_id: panel.id }),
          move: () =>
            api.moveApplicationStage(owner, { ...id, stage_id: panel.id }),
          complete: () => api.completeApplicationStage(owner, id),
          route: () =>
            api.routeApplication(
              owner,
              at(assessed.application_number, assessed.version),
            ),
          notProgressing: () => api.markApplicationNotProgressing(owner, id),
          joined: () =>
            api.recordApplicationJoined(owner, {
              ...id,
              joined_on: utcDate(0),
            }),
          didNotJoin: () => api.recordApplicationDidNotJoin(owner, id),
          separated: () =>
            api.recordApplicationSeparated(owner, {
              ...id,
              separated_on: utcDate(0),
            }),
          correctJoined: () =>
            api.correctApplicationJoinedOn(owner, {
              ...id,
              joined_on: utcDate(0),
            }),
          correctSeparated: () =>
            api.correctApplicationSeparatedOn(owner, {
              ...id,
              separated_on: utcDate(0),
            }),
          extendOffer: () =>
            api.extendApplicationOffer(owner, {
              ...id,
              letter_id: letter,
              respond_within_days: 14,
            }),
          withdrawOffer: () =>
            api.withdrawApplicationOffer(
              owner,
              at(offered.number, offered.version),
            ),
          scheduleInterview: () =>
            api.scheduleInterview(owner, { ...id, ...interview }),
          changeInterview: () =>
            api.changeInterview(owner, { ...interviewAt, ...interview }),
          cancelInterview: () => api.cancelInterview(owner, interviewAt),
          interviewOutcome: () =>
            api.recordInterviewOutcome(owner, {
              ...interviewAt,
              outcome: "no_show",
            }),
          interviewFeedback: () =>
            api.submitInterviewFeedback(owner, {
              ...interviewAt,
              recommendation: "yes",
              notes: "Good",
            }),
          assessment: () =>
            api.recordAssessmentResult(owner, { ...id, outcome: "pass" }),
          requestConsent: () =>
            api.requestBackgroundCheckConsent(owner, {
              ...id,
              check_types: ["identity"],
            }),
          checkResult: () =>
            api.recordBackgroundCheckResult(owner, {
              ...id,
              check_type: "identity",
              outcome: "clear",
            }),
          workInterview: () =>
            provider.api.scheduleWorkInterview(provider.owner, {
              ...job,
              ...providerInterview,
            }),
          workInterviewChange: () =>
            provider.api.changeWorkInterview(provider.owner, {
              ...job,
              ...providerInterview,
              interview_number: 1,
            }),
          workInterviewCancel: () =>
            provider.api.cancelWorkInterview(provider.owner, {
              ...job,
              interview_number: 1,
            }),
          workInterviewOutcome: () =>
            provider.api.recordWorkInterviewOutcome(provider.owner, {
              ...job,
              interview_number: 1,
              outcome: "no_show",
            }),
          workInterviewFeedback: () =>
            provider.api.submitWorkInterviewFeedback(provider.owner, {
              ...job,
              interview_number: 1,
              recommendation: "yes",
              notes: "Good",
            }),
          workAssessment: () =>
            provider.api.recordWorkAssessment(provider.owner, {
              ...job,
              outcome: "pass",
            }),
          workCheckResult: () =>
            provider.api.recordWorkBackgroundCheckResult(provider.owner, {
              ...job,
              check_type: "identity",
              outcome: "clear",
            }),
        };
        const before = await detailOf(api, owner, number, submitted.number);
        for (const [name, write] of Object.entries(writes)) {
          await test.step(name, async () => {
            await expectProblem(await write(), 409, OpeningHiddenError.type);
          });
        }
        expect(await opening(world)).toEqual(hidden);
        expect(await detailOf(api, owner, number, submitted.number)).toEqual(
          before,
        );

        // The applicant can leave, and answer nothing else.
        const offer = { ...reference(offered.number), offer_number: 1 };
        const meeting = {
          ...reference(interviewed.number),
          interview_number: 1,
        };
        const consent = { ...reference(checked.number), check_number: 1 };
        const answers: Record<string, () => Promise<APIResponse>> = {
          acceptOffer: () =>
            offered.applicant.hub.acceptApplicationOffer(
              offer,
              options(offered.applicant),
            ),
          declineOffer: () =>
            offered.applicant.hub.declineApplicationOffer(
              offer,
              options(offered.applicant),
            ),
          acceptInterview: () =>
            interviewed.applicant.hub.acceptApplicationInterview(
              meeting,
              options(interviewed.applicant),
            ),
          rescheduleInterview: () =>
            interviewed.applicant.hub.requestApplicationInterviewReschedule(
              { ...meeting, note: "Another day" },
              options(interviewed.applicant),
            ),
          giveConsent: () =>
            checked.applicant.hub.giveApplicationBackgroundCheckConsent(
              consent,
              options(checked.applicant),
            ),
          declineConsent: () =>
            checked.applicant.hub.declineApplicationBackgroundCheckConsent(
              consent,
              options(checked.applicant),
            ),
        };
        for (const [name, answer] of Object.entries(answers)) {
          await test.step(name, async () => {
            await expectProblem(
              await answer(),
              409,
              HubOpeningHiddenError.type,
            );
          });
        }
        const mine = await myApplication(
          offered.applicant,
          reference(offered.number),
        );
        expect(mine.opening_hidden).toBe(true);
        const left = await leaver.applicant.hub.withdrawApplication(
          reference(leaver.number),
          options(leaver.applicant),
        );
        expect(left.status(), await left.text()).toBe(200);

        // A copy is a new draft, which the decision does not reach.
        const copy = await api.duplicateOpening(owner, {
          opening_number: number,
        });
        expect(copy.status(), await copy.text()).toBe(201);
        await setJobOwner(0);

        await admin.restoreCase(found.case_id, moderator);
        expect((await opening(world)).moderation).toBeUndefined();
        expect((await listed(world))?.hidden).toBeFalsy();
        for (const viewer of [near, far]) {
          expect(await hubReads(world, viewer)).toEqual(shown);
        }
        expect(await embed()).toBe("opening");
        // The applicant loses none of the time to answer.
        await expect.poll(deadline).toBeGreaterThan(respondBy);
        const history = await api.listApplicationHistory(owner, {
          opening_number: number,
          application_number: offered.number,
        });
        expect(history.status(), await history.text()).toBe(200);
        expect(
          ((await history.json()) as ListApplicationHistoryResponse).entries,
        ).toContainEqual(
          expect.objectContaining({
            action: "offer_deadline_moved",
            actor: "admin",
          }),
        );
        const shortlisted = await api.shortlistApplication(owner, {
          ...id,
          stage_id: panel.id,
        });
        expect(shortlisted.status(), await shortlisted.text()).toBe(200);
        const { version: shortlistedVersion } =
          (await shortlisted.json()) as ApplicationDetail;

        await admin.hideCase(found.case_id, moderator);
        await admin.deleteCase(found.case_id, remover);
        const deleted = await opening(world);
        expect(deleted).toMatchObject({ state: "closed", deleted: true });
        expect(deleted.moderation).toBeUndefined();
        expect(deleted.live_content?.title).toBe("Removed Opening");
        expect(deleted.live_content?.description ?? "").toBe("");
        expect(await listed(world)).toMatchObject({ deleted: true });
        for (const viewer of [near, far]) {
          expect(await hubReads(world, viewer)).toEqual(leftOut);
        }
        expect(await embed()).toBe("unavailable");
        await expectProblem(
          await api.duplicateOpening(owner, { opening_number: number }),
          409,
          OpeningHiddenError.type,
        );
        await setJobOwner(1);
        const openingHistory = await api.listOpeningHistory(owner, {
          opening_number: number,
        });
        expect(openingHistory.status(), await openingHistory.text()).toBe(200);
        const { entries } =
          (await openingHistory.json()) as ListOpeningHistoryResponse;
        expect(entries[0]).toMatchObject({ action: "deleted", actor: "admin" });
        expect(entries[0]?.actor_email).toBeUndefined();
        expect(entries.at(-1)).toMatchObject({
          action: "created",
          actor: "org_user",
        });
        for (const [application, applicant] of [
          [submitted.number, submitted.applicant],
          [offered.number, offered.applicant],
          [interviewed.number, interviewed.applicant],
          [checked.number, checked.applicant],
        ] as const) {
          expect((await detailOf(api, owner, number, application)).state).toBe(
            "not_progressing",
          );
          await expect
            .poll(
              async () =>
                (await myApplication(applicant, reference(application))).status,
              { timeout: 30_000 },
            )
            .toBe("not_selected");
          expect(
            (await myApplication(applicant, reference(application)))
              .opening_deleted,
          ).toBe(true);
        }
        expect((await detailOf(api, owner, number, leaver.number)).state).toBe(
          "withdrawn",
        );
        await expectProblem(
          await api.markApplicationNotProgressing(owner, {
            ...id,
            version: shortlistedVersion + 1,
          }),
          409,
          OpeningHiddenError.type,
        );
      } finally {
        cleanupModerationCases("sgp", [hiring.did]);
      }
    });
  } finally {
    admin.cleanup();
    cleanupCastCases(cast);
    cast.cleanup();
  }
});
