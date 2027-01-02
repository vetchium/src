package moderation

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/vetchium/src/typespec/directory"
	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/orgs"
)

type referenceKind int

const (
	referenceProfile referenceKind = iota
	referencePost
	referenceReply
	referenceArticle
	referenceOrg
	referenceOpening
)

// reference is what an administrator's reference names. Only the members of
// its kind are set.
type reference struct {
	kind referenceKind
	// address is the handle or alias of a profile, post, or Article.
	address string
	// postID is empty for a reply named by an Article's URL, which has the
	// Article's slug and no post ID.
	postID        string
	replyID       string
	slug          string
	domain        orgs.OrgDomain
	openingNumber int32
}

// parseReference reads a URL of the Hub portal at hubHost, a handle or alias,
// or an Org domain (MOD-CAS-006). The paths are the routes of
// hub-ui/src/app/App.tsx.
func parseReference(value, hubHost string) (reference, bool) {
	value = strings.TrimSpace(value)
	if !strings.Contains(value, "://") {
		return parseBareReference(value)
	}
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") ||
		u.User != nil || !strings.EqualFold(u.Host, hubHost) {
		return reference{}, false
	}
	segments := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	for i, segment := range segments {
		segments[i], err = url.PathUnescape(segment)
		if err != nil {
			return reference{}, false
		}
	}
	switch {
	case len(segments) >= 2 && segments[0] == "u":
		return parseProfilePath(segments[1], segments[2:])
	case len(segments) >= 2 && segments[0] == "org":
		return parseOrgPath(segments[1], segments[2:])
	}
	return reference{}, false
}

func parseBareReference(value string) (reference, bool) {
	value = strings.ToLower(value)
	if directory.IsProfileSlug(value) {
		return reference{kind: referenceProfile, address: value}, true
	}
	return parseOrgPath(value, nil)
}

// parseProfilePath reads what follows /u/:address.
func parseProfilePath(address string, rest []string) (reference, bool) {
	if !directory.IsProfileSlug(address) {
		return reference{}, false
	}
	found := reference{address: address}
	if len(rest) == 0 {
		found.kind = referenceProfile
		return found, true
	}
	if len(rest) != 2 && len(rest) != 4 {
		return reference{}, false
	}
	switch rest[0] {
	case "posts":
		found.kind, found.postID = referencePost, rest[1]
		if !hubposts.IsPostID(hubposts.PostID(found.postID)) {
			return reference{}, false
		}
	case "articles":
		found.kind, found.slug = referenceArticle, articlesspec.NormalizeSlug(rest[1])
		if !articlesspec.IsSlug(found.slug) {
			return reference{}, false
		}
	default:
		return reference{}, false
	}
	if len(rest) == 2 {
		return found, true
	}
	if rest[2] != "replies" || !hubposts.IsPostID(hubposts.PostID(rest[3])) {
		return reference{}, false
	}
	found.kind, found.replyID, found.slug = referenceReply, rest[3], ""
	return found, true
}

// parseOrgPath reads what follows /org/:domain.
func parseOrgPath(domain string, rest []string) (reference, bool) {
	found := reference{
		kind:   referenceOrg,
		domain: orgs.NormalizeOrgDomain(orgs.OrgDomain(domain)),
	}
	if !orgs.IsOrgDomain(found.domain) {
		return reference{}, false
	}
	if len(rest) == 0 {
		return found, true
	}
	if len(rest) != 2 || rest[0] != "openings" {
		return reference{}, false
	}
	number, err := strconv.ParseInt(rest[1], 10, 32)
	if err != nil || number < 1 {
		return reference{}, false
	}
	found.kind, found.openingNumber = referenceOpening, int32(number)
	return found, true
}
