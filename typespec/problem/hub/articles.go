package hub

import "github.com/vetchium/src/typespec/problem"

var HubArticleNotFoundError = problem.Details{
	Type:   "vetchium-problem-details/hub-article-not-found",
	Title:  "Hub article not found",
	Status: 404,
	Detail: "You have no Article with that ID",
}

var HubArticleConflictError = problem.Details{
	Type:   "vetchium-problem-details/hub-article-conflict",
	Title:  "Hub article conflict",
	Status: 409,
	Detail: "The Article changed since you opened it",
}

var HubArticleSlugTakenError = problem.Details{
	Type:   "vetchium-problem-details/hub-article-slug-taken",
	Title:  "Hub article slug taken",
	Status: 409,
	Detail: "Another of your Articles has that slug",
}

var HubArticleLimitReachedError = problem.Details{
	Type:   "vetchium-problem-details/hub-article-limit-reached",
	Title:  "Hub article limit reached",
	Status: 429,
	Detail: "You reached your limit of Articles",
}

// HubArticleRequiredField is a field an Article needs before readers see it
// (ART-PUB-001).
type HubArticleRequiredField string

const (
	HubArticleSlugField  HubArticleRequiredField = "slug"
	HubArticleTitleField HubArticleRequiredField = "title"
	HubArticleBodyField  HubArticleRequiredField = "body"
)

type HubArticleIncompleteDetails struct {
	problem.Details
	Missing []HubArticleRequiredField `json:"missing"`
}

// HubArticleIncompleteError lists every missing field (ART-PUB-001).
func HubArticleIncompleteError(
	missing []HubArticleRequiredField,
) HubArticleIncompleteDetails {
	return HubArticleIncompleteDetails{
		Details: problem.Details{
			Type:   "vetchium-problem-details/hub-article-incomplete",
			Title:  "Hub article incomplete",
			Status: 422,
			Detail: "The Article is missing a slug, a title, or a text",
		},
		Missing: missing,
	}
}

var HubArticleImageInvalidError = problem.Details{
	Type:   "vetchium-problem-details/hub-article-image-invalid",
	Title:  "Invalid Article image",
	Status: 422,
	Detail: "The image format or dimensions are not supported",
}

var HubArticleImageTooLargeError = problem.Details{
	Type:   "vetchium-problem-details/hub-article-image-too-large",
	Title:  "Article image too large",
	Status: 413,
	Detail: "The image exceeds the eight-megabyte limit",
}

var HubArticleImageLimitReachedError = problem.Details{
	Type:   "vetchium-problem-details/hub-article-image-limit-reached",
	Title:  "Hub article image limit reached",
	Status: 429,
	Detail: "Too many of your uploaded images are in no Article. Try again later",
}
