import type {
  ApplicationDetail,
  ApplicationStageRequest,
  ExtendApplicationOfferRequest,
  GetApplicationRequest,
  OfferLetterUploaded,
  ScheduleInterviewRequest,
} from "typespec/orgs/applications/applications";
import type {
  GetOpeningPipelineRequest,
  OpeningPipeline,
} from "typespec/orgs/openings/pipeline";
import type { Api, CallOptions } from "./client.ts";
import { offerLetterPDF } from "./content.ts";

export interface Stages {
  screen: string;
  interview: string;
}

/** The ids of an Opening's review stage and first interview stage. */
export function openingStages(api: Api, opening: number): Stages {
  const request: GetOpeningPipelineRequest = { opening_number: opening };
  const pipeline = api.post<OpeningPipeline>("get-opening-pipeline", request)
    .body as OpeningPipeline;
  const screen = pipeline.stages.find((stage) => stage.kind === "review");
  const interview = pipeline.stages.find((stage) => stage.kind === "interview");
  if (screen === undefined || interview === undefined) {
    throw new Error(`Opening ${opening} has no review and interview stages`);
  }
  return { screen: screen.id, interview: interview.id };
}

export function getApplication(
  api: Api,
  opening: number,
  application: number,
): ApplicationDetail {
  const request: GetApplicationRequest = {
    opening_number: opening,
    application_number: application,
  };
  return api.post<ApplicationDetail>("get-application", request)
    .body as ApplicationDetail;
}

/**
 * Statuses of a write that races another Org user on the same application: a
 * stale version is a conflict, not a failure. Only load scenarios accept it.
 */
export const raced = { expect: [200, 409] } as const satisfies CallOptions;

// The Org writes below return the updated application, or nothing when `options`
// accepted a conflict.
export function shortlist(
  api: Api,
  opening: number,
  application: number,
  version: number,
  stageId: string,
  options: CallOptions = {},
): ApplicationDetail | undefined {
  const request: ApplicationStageRequest = {
    opening_number: opening,
    application_number: application,
    version,
    stage_id: stageId,
  };
  return api.post<ApplicationDetail>("shortlist-application", request, options)
    .body;
}

/** Moves a candidacy forward to a later stage. */
export function moveStage(
  api: Api,
  opening: number,
  application: number,
  version: number,
  stageId: string,
  options: CallOptions = {},
): ApplicationDetail | undefined {
  const request: ApplicationStageRequest = {
    opening_number: opening,
    application_number: application,
    version,
    stage_id: stageId,
  };
  return api.post<ApplicationDetail>("move-application-stage", request, options)
    .body;
}

export function scheduleInterview(
  api: Api,
  detail: ApplicationDetail,
  interviewerEmail: string,
  options: CallOptions = {},
): ApplicationDetail | undefined {
  const startsAt = new Date(Date.now() + 48 * 3600 * 1000);
  startsAt.setUTCMinutes(0, 0, 0);
  const request: ScheduleInterviewRequest = {
    opening_number: detail.opening_number,
    application_number: detail.application_number,
    version: detail.version,
    start_time: startsAt.toISOString(),
    duration_minutes: 45,
    mode: "video",
    video_url: `https://meet.example.com/interview-${detail.application_number}`,
    interviewer_emails: [interviewerEmail],
  };
  return api.post<ApplicationDetail>("schedule-interview", request, options)
    .body;
}

export function extendOffer(
  api: Api,
  orgDomain: string,
  detail: ApplicationDetail,
  options: CallOptions = {},
): ApplicationDetail | undefined {
  const letter = api.upload<OfferLetterUploaded>(
    "upload-offer-letter",
    offerLetterPDF(orgDomain, detail.application_number),
    "application/pdf",
    { expect: 201 },
  ).body as OfferLetterUploaded;
  const joining = new Date(Date.now() + 30 * 24 * 3600 * 1000);
  const request: ExtendApplicationOfferRequest = {
    opening_number: detail.opening_number,
    application_number: detail.application_number,
    version: detail.version,
    letter_id: letter.letter_id,
    proposed_joining_date: joining.toISOString().slice(0, 10),
    respond_within_days: 14,
  };
  return api.post<ApplicationDetail>(
    "extend-application-offer",
    request,
    options,
  ).body;
}
