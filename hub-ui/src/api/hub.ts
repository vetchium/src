import type { IdempotencyKey } from "typespec/common/idempotency";
import type { ListOpeningTagsResponse } from "typespec/common/opening_tags";
import type {
  AcceptInterviewRequest,
  ApplicationReference,
  ApplyToOpeningRequest,
  BackgroundCheckConsentRequest,
  FindMyOpeningApplicationRequest,
  GetMyApplicationRequest,
  ListMyApplicationsRequest,
  ListMyApplicationsResponse,
  MyApplicationCounts,
  MyApplicationDetail,
  MyApplicationSummary,
  RequestInterviewRescheduleRequest,
  RespondToOfferRequest,
  WithdrawApplicationRequest,
} from "typespec/hub/applications/applications";
import type {
  Article,
  ArticleCounts,
  ArticleImage,
  ArticleStatus,
  ArticleVersion,
  AutosaveArticleRequest,
  CreateArticleRequest,
  DeleteArticleRequest,
  GetArticleRequest,
  GetArticleVersionRequest,
  GetMyArticleRequest,
  ImageContentType,
  ListArticleVersionsRequest,
  ListArticleVersionsResponse,
  ListMyArticlesRequest,
  ListMyArticlesResponse,
  MyArticle,
  PublishArticleRequest,
  SaveArticleVersionRequest,
  SetArticleSlugRequest,
  UnpublishArticleRequest,
} from "typespec/hub/articles/articles";
import type {
  FindHubAccountRequest,
  FindHubAccountResponse,
} from "typespec/hub/auth/account_lookup";
import type {
  ConfirmEmailChangeRequest,
  EmailChangeChallenge,
  RequestEmailChangeRequest,
} from "typespec/hub/auth/email_change";
import type {
  LoginRequest,
  LoginResponse,
  ReauthenticateRequest,
  ReauthenticateResponse,
  VerifyTFARequest,
} from "typespec/hub/auth/login";
import type {
  ChangePasswordRequest,
  CompletePasswordResetRequest,
  RequestPasswordResetRequest,
} from "typespec/hub/auth/password";
import type {
  CompleteSignupRequest,
  CompleteSignupResponse,
  GetSignupDetailsRequest,
  RequestSignupRequest,
  SignupCompletionPendingResponse,
  SignupDetailsResponse,
} from "typespec/hub/auth/signup";
import type {
  ConfirmTOTPEnrollmentRequest,
  ConfirmTOTPEnrollmentResponse,
  RegenerateTOTPRecoveryCodesResponse,
  StartTOTPEnrollmentResponse,
  VerifyRecoveryCodeRequest,
  VerifyRecoveryCodeResponse,
} from "typespec/hub/auth/totp";
import type { AuthenticatedSessionResponse } from "typespec/hub/auth/types";
import type {
  BlockUserRequest,
  ListBlockedUsersRequest,
  ListBlockedUsersResponse,
  ListMutedUsersRequest,
  ListMutedUsersResponse,
  RelationshipState,
} from "typespec/hub/blocks/blocks";
import type {
  FollowUserRequest,
  ListFollowingRequest,
  ListFollowingResponse,
} from "typespec/hub/follows/follows";
import type {
  SearchUsersRequest,
  SearchUsersResponse,
} from "typespec/hub/follows/search";
import type {
  AwaitingConversationCounts,
  DeleteMessageRequest,
  GetConversationRequest,
  HubAcceptChatRequestRequest,
  HubChatRequest,
  HubConversationDetail,
  HubDeclineChatRequestRequest,
  HubSendChatRequestRequest,
  ListConversationsRequest,
  ListConversationsResponse,
  ListHubChatRequestsRequest,
  ListHubChatRequestsResponse,
  ListOpeningAgenciesRequest,
  ListOpeningAgenciesResponse,
  MarkConversationReadRequest,
  ReplyToConversationRequest,
} from "typespec/hub/messages/messages";
import type {
  GetOrgOpeningRequest,
  GetOrgOpeningResponse,
  ListOrgOpeningsRequest,
  ListOrgOpeningsResponse,
} from "typespec/hub/openings/public";
import type {
  SearchOpeningsRequest,
  SearchOpeningsResponse,
  SuggestOpeningOrgsRequest,
  SuggestOpeningOrgsResponse,
} from "typespec/hub/openings/search";
import type {
  GetOperationRequest,
  OperationStatus,
  PendingOperation,
} from "typespec/hub/operations/operations";
import type {
  CreatePostRequest,
  EditPostRequest,
  GetPostRequest,
  ListPostsRequest,
  ListPostsResponse,
  Post,
  RemovePostRequest,
  SetPostRepliesRequest,
} from "typespec/hub/posts/posts";
import type {
  CreateQuoteRequest,
  ListQuotesRequest,
  ListQuotesResponse,
} from "typespec/hub/posts/quotes";
import type {
  RepeatPostRequest,
  RepeatPostResponse,
  UndoRepeatRequest,
} from "typespec/hub/posts/repeats";
import type {
  EditReplyRequest,
  HideReplyRequest,
  ListAuthorRepliesRequest,
  ListAuthorRepliesResponse,
  ListRepliesRequest,
  ListRepliesResponse,
  LocateReplyRequest,
  LocateReplyResponse,
  RemoveReplyRequest,
  Reply,
  ReplyRequest,
} from "typespec/hub/posts/replies";
import type {
  ListTimelineRequest,
  ListTimelineResponse,
} from "typespec/hub/posts/timeline";
import type { AliasState, SetAliasRequest } from "typespec/hub/profile/alias";
import type {
  ReadCardsRequest,
  ReadCardsResponse,
} from "typespec/hub/profile/cards";
import type { PictureContentType } from "typespec/hub/profile/picture";
import type {
  AddProfessionalEmailRequest,
  ListProfessionalEmailsRequest,
  ListProfessionalEmailsResponse,
  ProfessionalEmail,
  ProfessionalEmailChallenge,
  ProfessionalEmailIDRequest,
  VerifyProfessionalEmailRequest,
} from "typespec/hub/profile/professional_email";
import type {
  ChangeLanguageAbilityRequest,
  DeleteProfileEntryRequest,
  PublicProfile,
  ReadProfileRequest,
  SaveCertificationRequest,
  SaveEducationalQualificationRequest,
  SaveWebsiteRequest,
  SaveWorkExperienceRequest,
  SetPublicFieldsRequest,
} from "typespec/hub/profile/public";
import type {
  HubSubscription,
  SetSubscriptionPlanRequest,
} from "typespec/hub/subscriptions/subscriptions";
import type {
  DismissJobSearchPromptRequest,
  MyInfoResponse,
  SetAgenciesMayMessageRequest,
  SetIdealJobRequest,
  SetLookingForJobRequest,
  SetPreferredJobCountriesRequest,
  SetPreferredLanguageRequest,
  SetResidentCountryRequest,
} from "typespec/hub/users/profile";
import type { ConversationMessage } from "typespec/orgs/marketplace/contacts/contacts";
import { apiRequest } from "./client";

const base = "/api/hub";

/** A write to an application answers with its reference, or with a pending
 * operation when the Org's tenant has not yet confirmed it. */
function applicationWrite(
  endpoint: string,
  body: unknown,
  idempotencyKey: IdempotencyKey,
) {
  return apiRequest<ApplicationReference | PendingOperation>(
    `${base}/${endpoint}`,
    { body, idempotencyKey },
  );
}

export const hubAPI = {
  requestSignup: (
    body: RequestSignupRequest,
    idempotencyKey: IdempotencyKey,
    tenantId: string,
  ) =>
    apiRequest<void>(`${base}/request-signup`, {
      body,
      idempotencyKey,
      tenantId,
    }),
  getSignupDetails: (body: GetSignupDetailsRequest, tenantId: string) =>
    apiRequest<SignupDetailsResponse>(`${base}/get-signup-details`, {
      body,
      tenantId,
    }),
  completeSignup: (
    body: CompleteSignupRequest,
    idempotencyKey: IdempotencyKey,
    tenantId: string,
  ) =>
    apiRequest<CompleteSignupResponse | SignupCompletionPendingResponse>(
      `${base}/complete-signup`,
      {
        body,
        idempotencyKey,
        tenantId,
      },
    ),
  findHubAccount: (
    body: FindHubAccountRequest,
    tenantId: string,
    signal: AbortSignal,
  ) =>
    apiRequest<FindHubAccountResponse>(`${base}/find-hub-account`, {
      body,
      tenantId,
      signal,
    }),
  login: (body: LoginRequest, tenantId: string) =>
    apiRequest<LoginResponse>(`${base}/login`, { body, tenantId }),
  verifyTFA: (
    body: VerifyTFARequest,
    idempotencyKey: IdempotencyKey,
    tenantId: string,
  ) =>
    apiRequest<AuthenticatedSessionResponse>(`${base}/login/tfa`, {
      body,
      idempotencyKey,
      tenantId,
    }),
  verifyRecoveryCode: (
    body: VerifyRecoveryCodeRequest,
    idempotencyKey: IdempotencyKey,
    tenantId: string,
  ) =>
    apiRequest<VerifyRecoveryCodeResponse>(`${base}/login/recovery-code`, {
      body,
      idempotencyKey,
      tenantId,
    }),
  logout: (token: string, tenantId: string) =>
    apiRequest<void>(`${base}/logout`, { method: "POST", token, tenantId }),
  reauthenticate: (body: ReauthenticateRequest) =>
    apiRequest<ReauthenticateResponse>(`${base}/reauthenticate`, { body }),
  requestPasswordReset: (
    body: RequestPasswordResetRequest,
    idempotencyKey: IdempotencyKey,
    tenantId: string,
  ) =>
    apiRequest<void>(`${base}/request-password-reset`, {
      body,
      idempotencyKey,
      tenantId,
    }),
  completePasswordReset: (
    body: CompletePasswordResetRequest,
    idempotencyKey: IdempotencyKey,
    tenantId: string,
  ) =>
    apiRequest<void>(`${base}/complete-password-reset`, {
      body,
      idempotencyKey,
      tenantId,
    }),
  changePassword: (body: ChangePasswordRequest) =>
    apiRequest<void>(`${base}/change-password`, { body }),
  requestEmailChange: (
    body: RequestEmailChangeRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<EmailChangeChallenge>(`${base}/request-email-change`, {
      body,
      idempotencyKey,
    }),
  // A 204 resolves the change immediately (the common case); a 202 means the
  // global directory hiccupped and the caller must poll operationStatus,
  // then replay this same call with the same idempotency key for the
  // resolved typed result (GU-ECH-005).
  confirmEmailChange: (
    body: ConfirmEmailChangeRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<PendingOperation | undefined>(`${base}/confirm-email-change`, {
      body,
      idempotencyKey,
    }),
  setPreferredJobCountries: (body: SetPreferredJobCountriesRequest) =>
    apiRequest<void>(`${base}/set-preferred-job-countries`, { body }),
  myInfo: () => apiRequest<MyInfoResponse>(`${base}/my-info`),
  setIdealJob: (body: SetIdealJobRequest) =>
    apiRequest<void>(`${base}/set-ideal-job`, { body }),
  setLookingForJob: (body: SetLookingForJobRequest) =>
    apiRequest<void>(`${base}/set-looking-for-job`, { body }),
  dismissJobSearchPrompt: (body: DismissJobSearchPromptRequest) =>
    apiRequest<void>(`${base}/dismiss-job-search-prompt`, { body }),
  readProfile: (body: ReadProfileRequest) =>
    apiRequest<PublicProfile>(`${base}/profile/read`, { body }),
  listOrgOpenings: (body: ListOrgOpeningsRequest) =>
    apiRequest<ListOrgOpeningsResponse>(`${base}/list-org-openings`, { body }),
  getOrgOpening: (body: GetOrgOpeningRequest) =>
    apiRequest<GetOrgOpeningResponse>(`${base}/get-org-opening`, { body }),
  searchOpenings: (body: SearchOpeningsRequest) =>
    apiRequest<SearchOpeningsResponse>(`${base}/search-openings`, { body }),
  suggestOpeningOrgs: (body: SuggestOpeningOrgsRequest) =>
    apiRequest<SuggestOpeningOrgsResponse>(`${base}/suggest-opening-orgs`, {
      body,
    }),
  listOpeningTags: () =>
    apiRequest<ListOpeningTagsResponse>(`${base}/list-opening-tags`, {
      body: {},
    }),
  setPublicFields: (
    body: SetPublicFieldsRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/set-public-fields`, {
      body,
      idempotencyKey,
    }),
  saveWorkExperience: (
    body: SaveWorkExperienceRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/save-work-experience`, {
      body,
      idempotencyKey,
    }),
  deleteWorkExperience: (
    body: DeleteProfileEntryRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/delete-work-experience`, {
      body,
      idempotencyKey,
    }),
  saveCertification: (
    body: SaveCertificationRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/save-certification`, {
      body,
      idempotencyKey,
    }),
  deleteCertification: (
    body: DeleteProfileEntryRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/delete-certification`, {
      body,
      idempotencyKey,
    }),
  saveWebsite: (body: SaveWebsiteRequest, idempotencyKey: IdempotencyKey) =>
    apiRequest<void>(`${base}/profile/save-website`, {
      body,
      idempotencyKey,
    }),
  deleteWebsite: (
    body: DeleteProfileEntryRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/delete-website`, {
      body,
      idempotencyKey,
    }),
  saveEducation: (
    body: SaveEducationalQualificationRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/save-education`, {
      body,
      idempotencyKey,
    }),
  deleteEducation: (
    body: DeleteProfileEntryRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/delete-education`, {
      body,
      idempotencyKey,
    }),
  addLanguageAbility: (
    body: ChangeLanguageAbilityRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/add-language`, {
      body,
      idempotencyKey,
    }),
  deleteLanguageAbility: (
    body: ChangeLanguageAbilityRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/delete-language`, {
      body,
      idempotencyKey,
    }),
  aliasState: () => apiRequest<AliasState>(`${base}/profile/alias/state`),
  setAlias: (body: SetAliasRequest, idempotencyKey: IdempotencyKey) =>
    apiRequest<PendingOperation>(`${base}/profile/alias/set`, {
      body,
      idempotencyKey,
    }),
  listMyApplications: (body: ListMyApplicationsRequest) =>
    apiRequest<ListMyApplicationsResponse>(`${base}/list-my-applications`, {
      body,
    }),
  myApplicationCounts: () =>
    apiRequest<MyApplicationCounts>(`${base}/my-application-counts`),
  findMyOpeningApplication: (body: FindMyOpeningApplicationRequest) =>
    apiRequest<MyApplicationSummary>(`${base}/find-my-opening-application`, {
      body,
    }),
  getMyApplication: (body: GetMyApplicationRequest) =>
    apiRequest<MyApplicationDetail>(`${base}/get-my-application`, { body }),
  applyToOpening: (
    body: ApplyToOpeningRequest,
    idempotencyKey: IdempotencyKey,
  ) => applicationWrite("apply-to-opening", body, idempotencyKey),
  withdrawApplication: (
    body: WithdrawApplicationRequest,
    idempotencyKey: IdempotencyKey,
  ) => applicationWrite("withdraw-application", body, idempotencyKey),
  acceptApplicationOffer: (
    body: RespondToOfferRequest,
    idempotencyKey: IdempotencyKey,
  ) => applicationWrite("accept-application-offer", body, idempotencyKey),
  declineApplicationOffer: (
    body: RespondToOfferRequest,
    idempotencyKey: IdempotencyKey,
  ) => applicationWrite("decline-application-offer", body, idempotencyKey),
  acceptApplicationInterview: (
    body: AcceptInterviewRequest,
    idempotencyKey: IdempotencyKey,
  ) => applicationWrite("accept-application-interview", body, idempotencyKey),
  requestApplicationInterviewReschedule: (
    body: RequestInterviewRescheduleRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    applicationWrite(
      "request-application-interview-reschedule",
      body,
      idempotencyKey,
    ),
  giveApplicationBackgroundCheckConsent: (
    body: BackgroundCheckConsentRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    applicationWrite(
      "give-application-background-check-consent",
      body,
      idempotencyKey,
    ),
  declineApplicationBackgroundCheckConsent: (
    body: BackgroundCheckConsentRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    applicationWrite(
      "decline-application-background-check-consent",
      body,
      idempotencyKey,
    ),
  operationStatus: (body: GetOperationRequest) =>
    apiRequest<OperationStatus>(`${base}/operations/status`, { body }),
  uploadPicture: (
    body: ArrayBuffer,
    contentType: PictureContentType,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/picture/upload`, {
      body,
      idempotencyKey,
      headers: { "Content-Type": contentType },
    }),
  removePicture: (idempotencyKey: IdempotencyKey) =>
    apiRequest<void>(`${base}/profile/picture/remove`, {
      body: {},
      idempotencyKey,
    }),
  blockUser: (body: BlockUserRequest) =>
    apiRequest<void>(`${base}/blocks/block`, { body }),
  unblockUser: (body: BlockUserRequest) =>
    apiRequest<void>(`${base}/blocks/unblock`, { body }),
  listBlockedUsers: (body: ListBlockedUsersRequest) =>
    apiRequest<ListBlockedUsersResponse>(`${base}/blocks/list`, { body }),
  relationshipState: (body: BlockUserRequest) =>
    apiRequest<RelationshipState>(`${base}/relationships/state`, { body }),
  // A 202 means the followed user's tenant has not answered yet; the follow
  // reads as pending until it does.
  followUser: (body: FollowUserRequest, idempotencyKey: IdempotencyKey) =>
    apiRequest<PendingOperation | undefined>(`${base}/follows/follow`, {
      body,
      idempotencyKey,
    }),
  unfollowUser: (body: FollowUserRequest) =>
    apiRequest<void>(`${base}/follows/unfollow`, { body }),
  listFollowing: (body: ListFollowingRequest) =>
    apiRequest<ListFollowingResponse>(`${base}/follows/list`, { body }),
  searchUsers: (body: SearchUsersRequest) =>
    apiRequest<SearchUsersResponse>(`${base}/users/search`, { body }),
  muteUser: (body: BlockUserRequest) =>
    apiRequest<void>(`${base}/mutes/mute`, { body }),
  unmuteUser: (body: BlockUserRequest) =>
    apiRequest<void>(`${base}/mutes/unmute`, { body }),
  listMutedUsers: (body: ListMutedUsersRequest) =>
    apiRequest<ListMutedUsersResponse>(`${base}/mutes/list`, { body }),
  createArticle: (body: CreateArticleRequest, idempotencyKey: IdempotencyKey) =>
    apiRequest<MyArticle>(`${base}/articles/create`, { body, idempotencyKey }),
  autosaveArticle: (body: AutosaveArticleRequest) =>
    apiRequest<ArticleStatus>(`${base}/articles/autosave`, { body }),
  saveArticleVersion: (
    body: SaveArticleVersionRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<ArticleStatus>(`${base}/articles/save-version`, {
      body,
      idempotencyKey,
    }),
  setArticleSlug: (body: SetArticleSlugRequest) =>
    apiRequest<ArticleStatus>(`${base}/articles/set-slug`, { body }),
  publishArticle: (body: PublishArticleRequest) =>
    apiRequest<ArticleStatus>(`${base}/articles/publish`, { body }),
  unpublishArticle: (body: UnpublishArticleRequest) =>
    apiRequest<void>(`${base}/articles/unpublish`, { body }),
  deleteArticle: (body: DeleteArticleRequest) =>
    apiRequest<void>(`${base}/articles/delete`, { body }),
  listMyArticles: (body: ListMyArticlesRequest) =>
    apiRequest<ListMyArticlesResponse>(`${base}/articles/list-mine`, { body }),
  countMyArticles: () =>
    apiRequest<ArticleCounts>(`${base}/articles/count-mine`, { body: {} }),
  getMyArticle: (body: GetMyArticleRequest) =>
    apiRequest<MyArticle>(`${base}/articles/get-mine`, { body }),
  listArticleVersions: (body: ListArticleVersionsRequest) =>
    apiRequest<ListArticleVersionsResponse>(`${base}/articles/list-versions`, {
      body,
    }),
  getArticleVersion: (body: GetArticleVersionRequest) =>
    apiRequest<ArticleVersion>(`${base}/articles/get-version`, { body }),
  uploadArticleImage: (
    body: Blob,
    contentType: ImageContentType,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<ArticleImage>(`${base}/articles/upload-image`, {
      body,
      idempotencyKey,
      headers: { "Content-Type": contentType },
    }),
  getArticle: (body: GetArticleRequest) =>
    apiRequest<Article>(`${base}/articles/get`, { body }),
  createPost: (body: CreatePostRequest, idempotencyKey: IdempotencyKey) =>
    apiRequest<Post>(`${base}/posts/create`, { body, idempotencyKey }),
  editPost: (body: EditPostRequest) =>
    apiRequest<Post>(`${base}/posts/edit`, { body }),
  removePost: (body: RemovePostRequest) =>
    apiRequest<void>(`${base}/posts/remove`, { body }),
  setPostReplies: (body: SetPostRepliesRequest) =>
    apiRequest<Post>(`${base}/posts/set-replies`, { body }),
  listPosts: (body: ListPostsRequest) =>
    apiRequest<ListPostsResponse>(`${base}/posts/list`, { body }),
  listTimeline: (body: ListTimelineRequest) =>
    apiRequest<ListTimelineResponse>(`${base}/timeline/list`, { body }),
  getPost: (body: GetPostRequest) =>
    apiRequest<Post>(`${base}/posts/get`, { body }),
  // A 202 means the post owner's tenant has not answered yet; replay the
  // same call with the same key once the operation settles.
  reply: (body: ReplyRequest, idempotencyKey: IdempotencyKey) =>
    apiRequest<Reply | PendingOperation>(`${base}/posts/reply`, {
      body,
      idempotencyKey,
    }),
  editReply: (body: EditReplyRequest) =>
    apiRequest<Reply>(`${base}/posts/edit-reply`, { body }),
  removeReply: (body: RemoveReplyRequest) =>
    apiRequest<void>(`${base}/posts/remove-reply`, { body }),
  hideReply: (body: HideReplyRequest) =>
    apiRequest<void>(`${base}/posts/hide-reply`, { body }),
  unhideReply: (body: HideReplyRequest) =>
    apiRequest<void>(`${base}/posts/unhide-reply`, { body }),
  listReplies: (body: ListRepliesRequest) =>
    apiRequest<ListRepliesResponse>(`${base}/posts/list-replies`, { body }),
  locateReply: (body: LocateReplyRequest) =>
    apiRequest<LocateReplyResponse>(`${base}/posts/locate-reply`, { body }),
  listAuthorReplies: (body: ListAuthorRepliesRequest) =>
    apiRequest<ListAuthorRepliesResponse>(`${base}/posts/list-author-replies`, {
      body,
    }),
  createQuote: (body: CreateQuoteRequest, idempotencyKey: IdempotencyKey) =>
    apiRequest<Post>(`${base}/posts/create-quote`, { body, idempotencyKey }),
  listQuotes: (body: ListQuotesRequest) =>
    apiRequest<ListQuotesResponse>(`${base}/posts/list-quotes`, { body }),
  repeatPost: (body: RepeatPostRequest, idempotencyKey: IdempotencyKey) =>
    apiRequest<RepeatPostResponse>(`${base}/posts/repeat`, {
      body,
      idempotencyKey,
    }),
  undoRepeat: (body: UndoRepeatRequest) =>
    apiRequest<void>(`${base}/posts/undo-repeat`, { body }),
  readCards: (body: ReadCardsRequest) =>
    apiRequest<ReadCardsResponse>(`${base}/profile/read-cards`, { body }),
  listProfessionalEmails: (body: ListProfessionalEmailsRequest) =>
    apiRequest<ListProfessionalEmailsResponse>(
      `${base}/profile/professional-email/list`,
      { body },
    ),
  addProfessionalEmail: (
    body: AddProfessionalEmailRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<ProfessionalEmail>(`${base}/profile/professional-email/add`, {
      body,
      idempotencyKey,
    }),
  requestProfessionalEmailCode: (
    body: ProfessionalEmailIDRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<ProfessionalEmailChallenge>(
      `${base}/profile/professional-email/request-code`,
      { body, idempotencyKey },
    ),
  verifyProfessionalEmail: (
    body: VerifyProfessionalEmailRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/professional-email/verify`, {
      body,
      idempotencyKey,
    }),
  deleteProfessionalEmail: (
    body: ProfessionalEmailIDRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<void>(`${base}/profile/professional-email/delete`, {
      body,
      idempotencyKey,
    }),
  setPreferredLanguage: (body: SetPreferredLanguageRequest) =>
    apiRequest<void>(`${base}/set-preferred-language`, { body }),
  setResidentCountry: (body: SetResidentCountryRequest) =>
    apiRequest<void>(`${base}/set-resident-country`, { body }),
  mySubscription: () => apiRequest<HubSubscription>(`${base}/my-subscription`),
  setSubscriptionPlan: (
    body: SetSubscriptionPlanRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<HubSubscription>(`${base}/set-subscription-plan`, {
      body,
      idempotencyKey,
    }),
  startTOTPEnrollment: (idempotencyKey: IdempotencyKey) =>
    apiRequest<StartTOTPEnrollmentResponse>(`${base}/start-totp-enrollment`, {
      method: "POST",
      idempotencyKey,
    }),
  confirmTOTPEnrollment: (
    body: ConfirmTOTPEnrollmentRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<ConfirmTOTPEnrollmentResponse>(
      `${base}/confirm-totp-enrollment`,
      {
        body,
        idempotencyKey,
      },
    ),
  disableTOTP: () =>
    apiRequest<void>(`${base}/disable-totp`, { method: "POST" }),
  regenerateRecoveryCodes: (idempotencyKey: IdempotencyKey) =>
    apiRequest<RegenerateTOTPRecoveryCodesResponse>(
      `${base}/regenerate-totp-recovery-codes`,
      { method: "POST", idempotencyKey },
    ),
  listConversations: (body: ListConversationsRequest = {}) =>
    apiRequest<ListConversationsResponse>(`${base}/list-conversations`, {
      body,
    }),
  getConversation: (body: GetConversationRequest) =>
    apiRequest<HubConversationDetail>(`${base}/get-conversation`, { body }),
  replyToConversation: (
    body: ReplyToConversationRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<ConversationMessage | PendingOperation>(
      `${base}/reply-to-conversation`,
      { body, idempotencyKey },
    ),
  // Like the reply, a 202 means the agency's tenant has not answered yet.
  deleteMessage: (body: DeleteMessageRequest, idempotencyKey: IdempotencyKey) =>
    apiRequest<ConversationMessage | PendingOperation>(
      `${base}/delete-message`,
      { body, idempotencyKey },
    ),
  countAwaitingConversations: () =>
    apiRequest<AwaitingConversationCounts>(
      `${base}/count-awaiting-conversations`,
    ),
  listOpeningAgencies: (body: ListOpeningAgenciesRequest) =>
    apiRequest<ListOpeningAgenciesResponse>(`${base}/list-opening-agencies`, {
      body,
    }),
  sendChatRequest: (
    body: HubSendChatRequestRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<HubChatRequest | PendingOperation>(`${base}/send-chat-request`, {
      body,
      idempotencyKey,
    }),
  listChatRequests: (body: ListHubChatRequestsRequest) =>
    apiRequest<ListHubChatRequestsResponse>(`${base}/list-chat-requests`, {
      body,
    }),
  // Like the reply, a 202 means the agency's tenant has not answered yet:
  // poll operationStatus, then replay with the same key.
  acceptChatRequest: (
    body: HubAcceptChatRequestRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<HubConversationDetail | PendingOperation>(
      `${base}/accept-chat-request`,
      { body, idempotencyKey },
    ),
  declineChatRequest: (
    body: HubDeclineChatRequestRequest,
    idempotencyKey: IdempotencyKey,
  ) =>
    apiRequest<HubChatRequest | PendingOperation>(
      `${base}/decline-chat-request`,
      { body, idempotencyKey },
    ),
  markConversationRead: (body: MarkConversationReadRequest) =>
    apiRequest<void>(`${base}/mark-conversation-read`, { body }),
  setAgenciesMayMessage: (body: SetAgenciesMayMessageRequest) =>
    apiRequest<void>(`${base}/set-agencies-may-message`, { body }),
};
