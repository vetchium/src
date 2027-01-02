package moderation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	authorizationspec "github.com/vetchium/src/typespec/admin/authorization"
	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"
	hubspec "github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/orgs"

	adminruntime "backend/internal/admin"
	"backend/internal/articles"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

// caseRow is what the list and the read of one case select alike.
type caseRow struct {
	id             pgtype.UUID
	targetType     string
	targetKey      string
	ownerDID       pgtype.UUID
	status         string
	state          string
	version        int32
	openReports    int32
	totalReports   int32
	reasonCodes    []string
	createdAt      pgtype.Timestamptz
	lastActivityAt pgtype.Timestamptz
}

// moderationCases maps rows to list entries, naming all their targets in one
// read.
func moderationCases(
	ctx context.Context, q sqlc.Querier, rows []caseRow,
) ([]moderationspec.ModerationCase, error) {
	ids := make([]pgtype.UUID, len(rows))
	for i, row := range rows {
		ids[i] = row.id
	}
	targetRows, err := q.GetModerationCaseTargets(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("name moderation case targets: %w", err)
	}
	targets := make(map[pgtype.UUID]sqlc.GetModerationCaseTargetsRow, len(targetRows))
	for _, row := range targetRows {
		targets[row.CaseID] = row
	}
	cases := make([]moderationspec.ModerationCase, len(rows))
	for i, row := range rows {
		codes := make([]common.ModerationReasonCode, len(row.reasonCodes))
		for j, code := range row.reasonCodes {
			codes[j] = common.ModerationReasonCode(code)
		}
		cases[i] = moderationspec.ModerationCase{
			CaseID:         moderationspec.ModerationCaseID(dbvalue.FormatUUID(row.id)),
			Version:        row.version,
			State:          moderationspec.CaseState(row.state),
			Status:         moderationspec.Status(row.status),
			TargetType:     common.ModerationTargetType(row.targetType),
			Target:         caseTarget(targets[row.id]),
			OpenReports:    row.openReports,
			TotalReports:   row.totalReports,
			ReasonCodes:    codes,
			CreatedAt:      row.createdAt.Time.UTC(),
			LastActivityAt: row.lastActivityAt.Time.UTC(),
		}
	}
	return cases, nil
}

func caseTarget(row sqlc.GetModerationCaseTargetsRow) moderationspec.CaseTarget {
	target := moderationspec.CaseTarget{}
	if row.Handle != "" {
		handle := hubspec.HubHandle(row.Handle)
		target.Handle = &handle
	}
	if row.Domain != "" {
		domain := orgs.OrgDomain(row.Domain)
		target.Domain = &domain
	}
	if row.Title != "" {
		target.Title = &row.Title
	}
	if row.Excerpt != "" {
		target.Excerpt = &row.Excerpt
	}
	return target
}

// contentState is what is stored of a case's content, which bounds what a
// decision can still do to it (MOD-PST-007).
type contentState int

const (
	// contentGone is content that nobody else can read and that no restore
	// brings back: removed, deleted, or held for a removed post.
	contentGone contentState = iota
	contentShown
	contentHidden
)

// contentView is a case's content with what is stored of it.
type contentView struct {
	content moderationspec.CaseContent
	stored  contentState
}

// removedContent is the view of content that has no words left. The author
// removed them unless an administrator's delete did.
func removedContent(status string) contentView {
	return contentView{content: moderationspec.CaseContent{
		WordsRemoved: status != string(moderationspec.StatusDeleted),
		Images:       []hubposts.ArticleImage{},
	}}
}

func readContent(
	ctx context.Context, s *adminruntime.Server, row caseRow,
) (contentView, error) {
	var view contentView
	var err error
	switch common.ModerationTargetType(row.targetType) {
	case common.ModerationTargetPost:
		view, err = readPost(ctx, s, row)
	case common.ModerationTargetReply:
		view, err = readReply(ctx, s, row)
	case common.ModerationTargetArticle:
		view, err = readArticle(ctx, s, row)
	case common.ModerationTargetOpening:
		view, err = readOpening(ctx, s, row)
	default:
		return contentView{}, fmt.Errorf("%q is not content", row.targetType)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return removedContent(row.status), nil
	}
	return view, err
}

func readPost(
	ctx context.Context, s *adminruntime.Server, row caseRow,
) (contentView, error) {
	post, err := s.Queries.GetModerationPostTarget(ctx,
		sqlc.GetModerationPostTargetParams{
			PostID: row.targetKey, OwnerDid: row.ownerDID,
		})
	if err != nil {
		return contentView{}, fmt.Errorf("read post target: %w", err)
	}
	if post.State == sqlc.VetchiumHubPostStateRemoved {
		return removedContent(row.status), nil
	}
	view := contentView{content: moderationspec.CaseContent{
		Tags:      tags(post.TagOids),
		Images:    []hubposts.ArticleImage{},
		CreatedAt: utcTime(post.CreatedAt),
	}}
	if post.Body.Valid {
		view.content.Body = &post.Body.String
	}
	switch post.State {
	case sqlc.VetchiumHubPostStateLive:
		view.stored = contentShown
	case sqlc.VetchiumHubPostStateHidden:
		view.stored = contentHidden
	}
	return view, nil
}

func readReply(
	ctx context.Context, s *adminruntime.Server, row caseRow,
) (contentView, error) {
	reply, err := s.Queries.GetModerationReplyTarget(ctx,
		sqlc.GetModerationReplyTargetParams{
			ReplyID: row.targetKey, OwnerDid: row.ownerDID,
		})
	if err != nil {
		return contentView{}, fmt.Errorf("read reply target: %w", err)
	}
	if reply.State == sqlc.VetchiumHubReplyTextStateRemoved {
		return removedContent(row.status), nil
	}
	view := contentView{content: moderationspec.CaseContent{
		Images:    []hubposts.ArticleImage{},
		CreatedAt: utcTime(reply.CreatedAt),
	}}
	if reply.Body.Valid {
		view.content.Body = &reply.Body.String
	}
	switch reply.State {
	case sqlc.VetchiumHubReplyTextStateLive:
		view.stored = contentShown
	case sqlc.VetchiumHubReplyTextStateHidden:
		view.stored = contentHidden
	}
	return view, nil
}

// reviewImages signs an Article's images as the Admin portal shows them.
type reviewImages struct{ media adminruntime.MediaSigner }

func (r reviewImages) SignArticleImageGet(
	ctx context.Context, id pgtype.UUID,
) (string, error) {
	return r.media.SignArticleImageReviewGet(ctx, id)
}

var _ articles.ImageSigner = reviewImages{}

func readArticle(
	ctx context.Context, s *adminruntime.Server, row caseRow,
) (contentView, error) {
	article, err := s.Queries.GetModerationArticleTarget(ctx,
		sqlc.GetModerationArticleTargetParams{
			ArticleID: row.targetKey, OwnerDid: row.ownerDID,
		})
	if err != nil {
		return contentView{}, fmt.Errorf("read Article target: %w", err)
	}
	if article.PostState == sqlc.VetchiumHubPostStateRemoved {
		return removedContent(row.status), nil
	}
	images, err := articles.Images(ctx, s.Queries,
		reviewImages{media: s.Media}, row.ownerDID, article.Body)
	if err != nil {
		return contentView{}, err
	}
	view := contentView{content: moderationspec.CaseContent{
		Title: &article.Title, Body: &article.Body,
		Tags: tags(article.TagOids), Images: images,
		CreatedAt: utcTime(article.FirstPublishedAt),
	}}
	switch article.PostState {
	// An unpublished Article can be hidden: its author can publish it again.
	case sqlc.VetchiumHubPostStateLive, sqlc.VetchiumHubPostStateUnpublished:
		view.stored = contentShown
	case sqlc.VetchiumHubPostStateHidden:
		view.stored = contentHidden
	}
	return view, nil
}

func readOpening(
	ctx context.Context, s *adminruntime.Server, row caseRow,
) (contentView, error) {
	_, text, ok := strings.Cut(row.targetKey, ":")
	number, err := strconv.ParseInt(text, 10, 32)
	if !ok || err != nil {
		return contentView{}, fmt.Errorf("malformed Opening key %q", row.targetKey)
	}
	opening, err := s.Queries.GetModerationOpeningTarget(ctx,
		sqlc.GetModerationOpeningTargetParams{
			OwnerDid: row.ownerDID, OpeningNumber: int32(number),
		})
	if err != nil {
		return contentView{}, fmt.Errorf("read Opening target: %w", err)
	}
	var content common.OpeningContent
	if err := json.Unmarshal([]byte(opening.ContentJson), &content); err != nil {
		return contentView{}, fmt.Errorf("decode Opening target: %w", err)
	}
	view := contentView{content: moderationspec.CaseContent{
		Images: []hubposts.ArticleImage{}, Opening: &content,
		CreatedAt: utcTime(opening.FirstPublishedAt),
	}}
	switch {
	case opening.ModerationDeletedAt.Valid:
	case row.status == string(moderationspec.StatusHidden):
		view.stored = contentHidden
	default:
		view.stored = contentShown
	}
	return view, nil
}

func utcTime(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	t := value.Time.UTC()
	return &t
}

func tags(oids []string) []common.OpeningTagOID {
	if len(oids) == 0 {
		return nil
	}
	result := make([]common.OpeningTagOID, len(oids))
	for i, oid := range oids {
		result[i] = common.OpeningTagOID(oid)
	}
	return result
}

// readAccount gives nil for an account that no longer exists.
func readAccount(
	ctx context.Context, s *adminruntime.Server, row caseRow,
) (*moderationspec.CaseAccount, error) {
	var account moderationspec.CaseAccount
	var picture pgtype.UUID
	var sign func(context.Context, pgtype.UUID) (string, error)
	switch common.ModerationTargetType(row.targetType) {
	case common.ModerationTargetHubUser:
		user, err := s.Queries.GetModerationHubUserAccount(ctx, row.ownerDID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read Hub user account: %w", err)
		}
		handle := hubspec.HubHandle(user.Handle)
		account = moderationspec.CaseAccount{
			Handle:      &handle,
			DisplayName: user.DisplayName,
			State:       moderationspec.CaseAccountState(user.HubUserState),
			Plan:        user.HubPlanOid,
		}
		picture, sign = user.PictureObjectID, s.Media.SignGet
	case common.ModerationTargetOrg:
		org, err := s.Queries.GetModerationOrgAccount(ctx, row.ownerDID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read Org account: %w", err)
		}
		domain := orgs.OrgDomain(org.Domain)
		account = moderationspec.CaseAccount{
			Domain:      &domain,
			DisplayName: org.DisplayName,
			State:       moderationspec.CaseAccountState(org.OrgState),
			Plan:        org.OrgPlanOid,
		}
		picture, sign = org.LogoObjectID, s.Media.SignLogoReviewGet
	default:
		return nil, fmt.Errorf("%q is not an account", row.targetType)
	}
	if picture.Valid {
		url, err := sign(ctx, picture)
		if err != nil {
			return nil, fmt.Errorf("sign account picture: %w", err)
		}
		account.PictureURL = &url
	}
	return &account, nil
}

// allowedActions is what the case's state allows and permissions grant
// (MOD-CAS-005). stored matters for content only.
func allowedActions(
	row caseRow, stored contentState, permissions []string,
) []moderationspec.Action {
	actions := []moderationspec.Action{}
	add := func(permission authorizationspec.AdminPermission, action moderationspec.Action) {
		if slices.Contains(permissions, string(permission)) {
			actions = append(actions, action)
		}
	}
	if row.openReports > 0 {
		add(authorizationspec.ModerateContent, moderationspec.ActionDismissReports)
	}
	status := moderationspec.Status(row.status)
	switch common.ModerationTargetType(row.targetType) {
	case common.ModerationTargetHubUser, common.ModerationTargetOrg:
		switch status {
		case moderationspec.StatusVisible:
			add(authorizationspec.SuspendAccounts, moderationspec.ActionSuspend)
		case moderationspec.StatusSuspended:
			add(authorizationspec.SuspendAccounts, moderationspec.ActionReinstate)
		}
	default:
		switch {
		case status == moderationspec.StatusVisible && stored == contentShown:
			add(authorizationspec.ModerateContent, moderationspec.ActionHide)
		case status == moderationspec.StatusHidden && stored == contentHidden:
			add(authorizationspec.ModerateContent, moderationspec.ActionRestore)
			add(authorizationspec.DeleteContent, moderationspec.ActionDelete)
		}
	}
	return actions
}

func isAccount(targetType string) bool {
	return targetType == string(common.ModerationTargetHubUser) ||
		targetType == string(common.ModerationTargetOrg)
}
