import { APIError } from "@vetchium/portal-ui/api";
import { APIErrorAlert as SharedAPIErrorAlert } from "@vetchium/portal-ui/errors";
import { Alert } from "antd";
import { useTranslation } from "react-i18next";
import {
  IdempotencyKeyConflictError,
  RateLimitExceededError,
  SignupCountryNotAvailableError,
} from "typespec/problem/common";
import {
  ApplicationExistsError,
  ApplicationNotFoundError,
  ApplicationStateConflictError,
  OpeningNotAcceptingError,
} from "typespec/problem/hub/applications";
import {
  HubArticleConflictError,
  HubArticleImageInvalidError,
  HubArticleImageLimitReachedError,
  HubArticleImageTooLargeError,
  type HubArticleIncompleteDetails,
  HubArticleIncompleteErrorType,
  HubArticleLimitReachedError,
  HubArticleNotFoundError,
  HubArticleSlugTakenError,
} from "typespec/problem/hub/articles";
import {
  type HubUserDisabledDetails,
  HubUserDisabledError,
  IncorrectPasswordError,
  IncorrectTOTPCodeError,
  InvalidCredentialsError,
  InvalidLoginChallengeError,
  InvalidPasswordResetTokenError,
  RecentAuthenticationRequiredError,
} from "typespec/problem/hub/authentication";
import {
  HubAgencyNotAssignedError,
  HubChatRequestBlockedError,
  HubChatRequestExistsError,
  HubChatRequestLimitReachedError,
  HubChatRequestNotFoundError,
  HubConversationClosedError,
  HubConversationNotFoundError,
  HubConversationOpenError,
  HubConversationPartyDeletedError,
} from "typespec/problem/hub/conversations";
import {
  EmailAddressUnavailableError,
  EmailChangeCodeRejectedError,
  EmailChangeInProgressError,
  EmailChangeUnavailableError,
} from "typespec/problem/hub/email";
import {
  HubFollowBlockedByYouError,
  HubFollowConflictError,
  HubFollowRefusedError,
  HubFollowUnavailableError,
  HubUserSearchUnavailableError,
  isHubFollowLimitReachedProblem,
} from "typespec/problem/hub/follows";
import {
  ContentHiddenError,
  ReportLimitReachedError,
  ReportOwnTargetError,
  ReportTargetNotFoundError,
  ReportUnavailableError,
} from "typespec/problem/hub/moderation";
import {
  OpeningHiddenError,
  OpeningNotFoundError,
  OrgNotFoundError,
  OrgUnavailableError,
} from "typespec/problem/hub/openings";
import {
  HubPostConflictError,
  HubPostEditClosedError,
  HubPostLimitReachedError,
  HubPostNotFoundError,
  HubPostQuoteRefusedError,
  HubPostRepeatRefusedError,
  HubPostRepliesClosedError,
  HubPostReplyRefusedError,
  HubPostUnavailableError,
  HubReplyNotFoundError,
} from "typespec/problem/hub/posts";
import {
  ProfessionalEmailCodeRejectedError,
  ProfileConflictError,
  ProfileNotFoundError,
  ProfilePictureInvalidError,
  ProfilePictureTooLargeError,
  ProfileUnavailableError,
} from "typespec/problem/hub/profile";
import {
  InvalidSignupTokenError,
  SignupDomainNotAllowedError,
  SignupUnavailableError,
} from "typespec/problem/hub/signup";
import {
  PlanNotOfferedError,
  PlanRequiredErrorType,
} from "typespec/problem/hub/subscriptions";
import {
  IncorrectRecoveryCodeError,
  InvalidTOTPEnrollmentError,
  TOTPAlreadyEnabledError,
  TOTPNotEnabledError,
} from "typespec/problem/hub/totp";
import { ModerationLabel } from "../../features/moderation/ModerationLabel";

// Keyed by the contract constants rather than by the literal type strings, so
// renaming a problem type in TypeSpec fails the build here instead of silently
// falling back to the generic message.
export const problemKeys: Record<string, string> = {
  [SignupUnavailableError.type]: "errors.signupUnavailable",
  [SignupCountryNotAvailableError.type]: "errors.signupCountryNotAvailable",
  [InvalidCredentialsError.type]: "errors.invalidCredentials",
  [HubUserDisabledError.type]: "errors.userDisabled",
  [SignupDomainNotAllowedError.type]: "errors.signupDomainNotAllowed",
  [InvalidSignupTokenError.type]: "errors.invalidSignupToken",
  [InvalidPasswordResetTokenError.type]: "errors.invalidResetToken",
  [IncorrectPasswordError.type]: "errors.incorrectPassword",
  [IncorrectTOTPCodeError.type]: "errors.incorrectTOTP",
  [IncorrectRecoveryCodeError.type]: "errors.incorrectRecoveryCode",
  [InvalidLoginChallengeError.type]: "errors.expiredLoginChallenge",
  [RecentAuthenticationRequiredError.type]:
    "errors.recentAuthenticationRequired",
  [RateLimitExceededError.type]: "errors.rateLimited",
  [IdempotencyKeyConflictError.type]: "errors.idempotencyConflict",
  [TOTPAlreadyEnabledError.type]: "errors.totpAlreadyEnabled",
  [TOTPNotEnabledError.type]: "errors.totpNotEnabled",
  [InvalidTOTPEnrollmentError.type]: "errors.invalidEnrollment",
  [PlanNotOfferedError.type]: "errors.planNotOffered",
  [ProfileNotFoundError.type]: "errors.profileNotFound",
  [ProfileUnavailableError.type]: "errors.profileUnavailable",
  [ProfileConflictError.type]: "errors.profileConflict",
  [ProfessionalEmailCodeRejectedError.type]:
    "errors.professionalEmailCodeRejected",
  [ProfilePictureTooLargeError.type]: "errors.profilePictureTooLarge",
  [ProfilePictureInvalidError.type]: "errors.profilePictureInvalid",
  [PlanRequiredErrorType]: "errors.planRequired",
  [EmailChangeCodeRejectedError.type]: "errors.emailChangeCodeRejected",
  [EmailAddressUnavailableError.type]: "errors.emailAddressUnavailable",
  [EmailChangeInProgressError.type]: "errors.emailChangeInProgress",
  [EmailChangeUnavailableError.type]: "errors.emailChangeUnavailable",
  [ApplicationExistsError.type]: "errors.applicationExists",
  [OpeningNotAcceptingError.type]: "errors.openingNotAccepting",
  [ApplicationNotFoundError.type]: "errors.applicationNotFound",
  [ApplicationStateConflictError.type]: "errors.applicationStateConflict",
  [OrgUnavailableError.type]: "errors.orgUnavailable",
  [OrgNotFoundError.type]: "errors.orgNotFound",
  [OpeningNotFoundError.type]: "errors.openingNotFound",
  [OpeningHiddenError.type]: "errors.openingHidden",
  [ContentHiddenError.type]: "errors.contentHidden",
  [ReportTargetNotFoundError.type]: "errors.reportTargetNotFound",
  [ReportOwnTargetError.type]: "errors.reportOwnTarget",
  [ReportLimitReachedError.type]: "errors.reportLimitReached",
  [ReportUnavailableError.type]: "errors.reportUnavailable",
  [HubConversationNotFoundError.type]: "errors.conversationNotFound",
  [HubConversationPartyDeletedError.type]: "errors.conversationPartyDeleted",
  [HubChatRequestLimitReachedError.type]: "errors.chatRequestLimitReached",
  [HubChatRequestExistsError.type]: "errors.chatRequestExists",
  [HubChatRequestBlockedError.type]: "errors.chatRequestBlocked",
  [HubChatRequestNotFoundError.type]: "errors.chatRequestNotFound",
  [HubConversationOpenError.type]: "errors.conversationOpen",
  [HubConversationClosedError.type]: "errors.conversationClosed",
  [HubAgencyNotAssignedError.type]: "errors.agencyNotAssigned",
  [HubPostNotFoundError.type]: "errors.postNotFound",
  [HubPostUnavailableError.type]: "errors.postUnavailable",
  [HubPostLimitReachedError.type]: "errors.postLimitReached",
  [HubPostEditClosedError.type]: "errors.postEditClosed",
  [HubPostConflictError.type]: "errors.postConflict",
  [HubPostRepliesClosedError.type]: "errors.postRepliesClosed",
  [HubPostReplyRefusedError.type]: "errors.postReplyRefused",
  [HubPostQuoteRefusedError.type]: "errors.postQuoteRefused",
  [HubPostRepeatRefusedError.type]: "errors.postRepeatRefused",
  [HubReplyNotFoundError.type]: "errors.replyNotFound",
  [HubFollowRefusedError.type]: "errors.followRefused",
  [HubFollowBlockedByYouError.type]: "errors.followBlockedByYou",
  [HubFollowConflictError.type]: "errors.followConflict",
  [HubFollowUnavailableError.type]: "errors.followUnavailable",
  [HubUserSearchUnavailableError.type]: "errors.userSearchUnavailable",
  [HubArticleNotFoundError.type]: "errors.articleNotFound",
  [HubArticleConflictError.type]: "errors.articleConflict",
  [HubArticleSlugTakenError.type]: "errors.articleSlugTaken",
  [HubArticleLimitReachedError.type]: "errors.articleLimitReached",
  [HubArticleImageInvalidError.type]: "errors.articleImageInvalid",
  [HubArticleImageTooLargeError.type]: "errors.articleImageTooLarge",
  [HubArticleImageLimitReachedError.type]: "errors.articleImageLimitReached",
};

export function APIErrorAlert({ error }: { error: unknown }) {
  const { t } = useTranslation();
  const problem = error instanceof APIError ? error.problem : undefined;
  // A suspension says why, in place of the generic refusal (MOD-UI-007).
  if (problem?.type === HubUserDisabledError.type) {
    const { reason_code, author_text } =
      problem as unknown as HubUserDisabledDetails;
    if (reason_code !== undefined) {
      return (
        <ModerationLabel
          title={t("moderation.suspended")}
          reasonCode={reason_code}
          authorText={author_text}
        />
      );
    }
  }
  // The follow limit names which limit the user reached, so the message gives
  // the figure (PST-FOL-004).
  if (isHubFollowLimitReachedProblem(problem)) {
    return (
      <Alert
        type="error"
        showIcon
        title={t(
          problem.limit === "following"
            ? "errors.followLimitFollowing"
            : "errors.followLimitDaily",
        )}
      />
    );
  }
  // The Article lacks fields that publishing needs, each named (ART-PUB-001).
  if (problem?.type === HubArticleIncompleteErrorType) {
    const { missing } = problem as unknown as HubArticleIncompleteDetails;
    return (
      <Alert
        type="error"
        showIcon
        title={t("errors.articleIncomplete", {
          fields: missing
            .map((field) => t(`articles.field.${field}`))
            .join(", "),
        })}
      />
    );
  }
  // The ingress rate limit answers without a problem body. Other 429s, such as
  // a daily limit, name their problem.
  if (error instanceof APIError && error.status === 429 && !error.problem) {
    return <Alert type="error" showIcon title={t("errors.rateLimited")} />;
  }
  return (
    <SharedAPIErrorAlert
      error={error}
      problemKeys={problemKeys}
      fallbackKey="errors.generic"
    />
  );
}
