import "../details.tsp";

namespace Vetchium.Problem;

const HubArticleNotFoundError = #{
  type: "vetchium-problem-details/hub-article-not-found",
  title: "Hub article not found",
  status: 404,
  detail: "You have no Article with that ID",
};
alias HubArticleNotFoundErrorResponse = Response<
  404,
  typeof HubArticleNotFoundError
>;

const HubArticleConflictError = #{
  type: "vetchium-problem-details/hub-article-conflict",
  title: "Hub article conflict",
  status: 409,
  detail: "The Article changed since you opened it",
};
alias HubArticleConflictErrorResponse = Response<
  409,
  typeof HubArticleConflictError
>;

const HubArticleSlugTakenError = #{
  type: "vetchium-problem-details/hub-article-slug-taken",
  title: "Hub article slug taken",
  status: 409,
  detail: "Another of your Articles has that slug",
};
alias HubArticleSlugTakenErrorResponse = Response<
  409,
  typeof HubArticleSlugTakenError
>;

const HubArticleLimitReachedError = #{
  type: "vetchium-problem-details/hub-article-limit-reached",
  title: "Hub article limit reached",
  status: 429,
  detail: "You reached your limit of Articles",
};
alias HubArticleLimitReachedErrorResponse = Response<
  429,
  typeof HubArticleLimitReachedError
>;

/** A field an Article needs before readers see it (ART-PUB-001). */
union HubArticleRequiredField {
  Slug: "slug",
  Title: "title",
  Body: "body",
}

model HubArticleIncompleteDetails {
  type: "vetchium-problem-details/hub-article-incomplete";
  title: "Hub article incomplete";
  status: 422;
  detail: "The Article is missing a slug, a title, or a text";

  /** Every missing field. */
  @minItems(1)
  missing: HubArticleRequiredField[];

  instance?: string;
}
alias HubArticleIncompleteErrorResponse = Response<
  422,
  HubArticleIncompleteDetails
>;

const HubArticleImageInvalidError = #{
  type: "vetchium-problem-details/hub-article-image-invalid",
  title: "Invalid Article image",
  status: 422,
  detail: "The image format or dimensions are not supported",
};
alias HubArticleImageInvalidErrorResponse = Response<
  422,
  typeof HubArticleImageInvalidError
>;

const HubArticleImageTooLargeError = #{
  type: "vetchium-problem-details/hub-article-image-too-large",
  title: "Article image too large",
  status: 413,
  detail: "The image exceeds the eight-megabyte limit",
};
alias HubArticleImageTooLargeErrorResponse = Response<
  413,
  typeof HubArticleImageTooLargeError
>;

const HubArticleImageLimitReachedError = #{
  type: "vetchium-problem-details/hub-article-image-limit-reached",
  title: "Hub article image limit reached",
  status: 429,
  detail: "Too many of your uploaded images are in no Article. Try again later",
};
alias HubArticleImageLimitReachedErrorResponse = Response<
  429,
  typeof HubArticleImageLimitReachedError
>;
