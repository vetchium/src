import "@typespec/openapi";

namespace Vetchium;

/**
 * The permanent code of why a report or a decision was made. The first digit is
 * the group: 1 spam and deception, 2 harm to people, 3 platform rules, 4 legal,
 * 9 other. Every tenant uses the same codes, and no code is renamed, reused, or
 * removed (MOD-RSN-001). A client older than its API shows a code it does not
 * recognize as the raw value.
 */
@pattern("^V[0-9]{3}$")
@TypeSpec.OpenAPI.extension(
  "x-vetchium-known-values",
  #[
    "V101",
    "V102",
    "V103",
    "V104",
    "V201",
    "V202",
    "V203",
    "V204",
    "V205",
    "V301",
    "V302",
    "V303",
    "V401",
    "V402",
    "V403",
    "V901"
  ]
)
scalar ModerationReasonCode extends string;

/** The codes an administrator can decide with. `V901` needs a text. */
enum ModerationDecisionReasonCode {
  Spam: "V101",
  ScamOrFraud: "V102",
  FalseInformation: "V103",
  Impersonation: "V104",
  HarassmentOrHate: "V201",
  ViolenceOrThreats: "V202",
  SexualContent: "V203",
  Discrimination: "V204",
  PrivateData: "V205",
  PoliticalContent: "V301",
  OffTopic: "V302",
  RepeatedViolations: "V303",
  IllegalContent: "V401",
  AuthorityOrder: "V402",
  CopyrightOrTrademark: "V403",
  Other: "V901",
}

/** The codes a reporter can use: all but `V303` and `V402`. */
enum ModerationReportReasonCode {
  Spam: "V101",
  ScamOrFraud: "V102",
  FalseInformation: "V103",
  Impersonation: "V104",
  HarassmentOrHate: "V201",
  ViolenceOrThreats: "V202",
  SexualContent: "V203",
  Discrimination: "V204",
  PrivateData: "V205",
  PoliticalContent: "V301",
  OffTopic: "V302",
  IllegalContent: "V401",
  CopyrightOrTrademark: "V403",
  Other: "V901",
}

/** How a portal groups the codes (MOD-RSN-002). */
enum ModerationReasonGroup {
  SpamAndDeception: "spam_and_deception",
  HarmToPeople: "harm_to_people",
  PlatformRules: "platform_rules",
  Legal: "legal",
  Other: "other",
}

/** What a case or a report is about. */
enum ModerationTargetType {
  Post: "post",
  Reply: "reply",
  Article: "article",
  Opening: "opening",
  HubUser: "hub_user",
  Org: "org",
}

/** A reporter's note, 1 to 1,000 code points after trimming, without U+0000. */
@minLength(1)
@maxLength(1000)
scalar ModerationReportNote extends string;

/** The text for the author, 1 to 1,000 code points after trimming, without
 * U+0000. */
@minLength(1)
@maxLength(1000)
scalar ModerationAuthorText extends string;

/** A note only administrators read, 1 to 2,000 code points after trimming,
 * without U+0000. */
@minLength(1)
@maxLength(2000)
scalar ModerationInternalNote extends string;

/** What the author of hidden content, or a suspended account, is told
 * (MOD-PST-006). It never names a reporter or holds the internal note. */
model ModerationLabel {
  reason_code: ModerationReasonCode;
  author_text?: ModerationAuthorText;
  decided_at: utcDateTime;
}
