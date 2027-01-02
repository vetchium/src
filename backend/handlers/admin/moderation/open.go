package moderation

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"
	adminproblem "github.com/vetchium/src/typespec/problem/admin"

	adminruntime "backend/internal/admin"
	adminauthn "backend/internal/admin/auth"
	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/handlerauth"
	"backend/internal/middleware"
	"backend/internal/moderation"
)

// OpenCase serves open-moderation-case: the case of the item or account that a
// reference names, created without reports when none exists (MOD-CAS-006).
func OpenCase(s *adminruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		identity, ok := middleware.AdminIdentityFromContext(r.Context())
		if !ok {
			s.AuthenticationProblem(r.Context(), w,
				adminproblem.AdminAuthenticationRequiredError,
				adminauthn.BearerChallenge)
			return
		}
		var request moderationspec.OpenModerationCaseRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		named, ok := parseReference(string(request.Reference), s.HubHost)
		if !ok {
			s.Problem(r.Context(), w, adminproblem.ModerationTargetNotFoundError)
			return
		}
		target, err := findTarget(r.Context(), s.Queries, named)
		if errors.Is(err, moderation.ErrTargetNotFound) {
			s.Problem(r.Context(), w, adminproblem.ModerationTargetNotFoundError)
			return
		}
		if err != nil {
			s.InternalError(r.Context(), w, "find moderation target", err)
			return
		}
		caseID, err := dbvalue.NewUUIDv7(s.CurrentTime())
		if err != nil {
			s.InternalError(r.Context(), w, "create moderation case ID", err)
			return
		}
		if _, err := handlerauth.Statement(r.Context(), s, target.CountryShardID,
			func(q sqlc.Querier) (sqlc.OpenModerationCaseRow, error) {
				return q.OpenModerationCase(r.Context(), sqlc.OpenModerationCaseParams{
					CaseID: caseID, TargetType: string(target.Type),
					TargetKey: target.Key, OwnerDid: target.OwnerDID,
					TenantID: s.TenantID, ActorAdminUserID: identity.UserID,
				})
			}); err != nil {
			s.InternalError(r.Context(), w, "open moderation case", err)
			return
		}
		// A statement of its own, so that it sees a case that a concurrent
		// report or open committed first.
		existing, err := s.Queries.GetModerationCaseIDByTarget(r.Context(),
			sqlc.GetModerationCaseIDByTargetParams{
				TargetType: string(target.Type), TargetKey: target.Key,
			})
		if err != nil {
			s.InternalError(r.Context(), w, "find moderation case", err)
			return
		}
		row, err := readCaseRow(r.Context(), s.Queries, existing)
		if err != nil {
			s.InternalError(r.Context(), w, "read moderation case", err)
			return
		}
		cases, err := moderationCases(r.Context(), s.Queries, []caseRow{row})
		if err != nil {
			s.InternalError(r.Context(), w, "read moderation case", err)
			return
		}
		s.JSON(r.Context(), w, http.StatusOK, cases[0])
	}
}

// findTarget finds what named names among what this tenant holds, in any state
// that someone could once read. It gives moderation.ErrTargetNotFound.
func findTarget(
	ctx context.Context, q sqlc.Querier, named reference,
) (moderation.Target, error) {
	var target moderation.Target
	var err error
	switch named.kind {
	case referenceProfile:
		var user sqlc.FindCaseHubUserRow
		user, err = q.FindCaseHubUser(ctx, named.address)
		target = moderation.Target{
			Type: common.ModerationTargetHubUser,
			Key:  dbvalue.FormatUUID(user.HubUserDid), OwnerDID: user.HubUserDid,
			CountryShardID: user.CountryShardID,
		}
	case referencePost:
		target, err = findPost(ctx, q, named)
	case referenceReply:
		var reply sqlc.FindCaseReplyRow
		reply, err = q.FindCaseReply(ctx, sqlc.FindCaseReplyParams{
			ReplyID: named.replyID,
			PostID: pgtype.Text{
				String: named.postID, Valid: named.postID != "",
			},
		})
		target = moderation.Target{
			Type: common.ModerationTargetReply, Key: named.replyID,
			OwnerDID:       reply.AuthorHubUserDid,
			CountryShardID: reply.CountryShardID,
		}
	case referenceArticle:
		target, err = findArticle(ctx, q, named)
	case referenceOrg, referenceOpening:
		target, err = findOrgTarget(ctx, q, named)
	default:
		return moderation.Target{}, fmt.Errorf("unknown reference kind %d", named.kind)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return moderation.Target{}, moderation.ErrTargetNotFound
	}
	if err != nil {
		return moderation.Target{}, err
	}
	return target, nil
}

func findPost(
	ctx context.Context, q sqlc.Querier, named reference,
) (moderation.Target, error) {
	user, err := q.FindCaseHubUser(ctx, named.address)
	if err != nil {
		return moderation.Target{}, err
	}
	post, err := q.FindCasePost(ctx, sqlc.FindCasePostParams{
		PostID: named.postID, OwnerDid: user.HubUserDid,
	})
	if err != nil {
		return moderation.Target{}, err
	}
	targetType := common.ModerationTargetPost
	if post.Kind == sqlc.VetchiumHubPostKindArticle {
		targetType = common.ModerationTargetArticle
	}
	return moderation.Target{
		Type: targetType, Key: named.postID, OwnerDID: user.HubUserDid,
		CountryShardID: post.CountryShardID,
	}, nil
}

func findArticle(
	ctx context.Context, q sqlc.Querier, named reference,
) (moderation.Target, error) {
	user, err := q.FindCaseHubUser(ctx, named.address)
	if err != nil {
		return moderation.Target{}, err
	}
	article, err := q.FindCaseArticle(ctx, sqlc.FindCaseArticleParams{
		OwnerDid: user.HubUserDid, Slug: named.slug,
	})
	if err != nil {
		return moderation.Target{}, err
	}
	return moderation.Target{
		Type: common.ModerationTargetArticle, Key: article.ArticleID,
		OwnerDID: user.HubUserDid, CountryShardID: article.CountryShardID,
	}, nil
}

func findOrgTarget(
	ctx context.Context, q sqlc.Querier, named reference,
) (moderation.Target, error) {
	org, err := q.FindCaseOrg(ctx, string(named.domain))
	if err != nil {
		return moderation.Target{}, err
	}
	target := moderation.Target{
		Type: common.ModerationTargetOrg, Key: dbvalue.FormatUUID(org.OrgDid),
		OwnerDID: org.OrgDid, CountryShardID: org.CountryShardID,
	}
	if named.kind == referenceOrg {
		return target, nil
	}
	number, err := q.FindCaseOpening(ctx, sqlc.FindCaseOpeningParams{
		OwnerDid: org.OrgDid, OpeningNumber: named.openingNumber,
	})
	if err != nil {
		return moderation.Target{}, err
	}
	target.Type = common.ModerationTargetOpening
	target.Key = moderation.OpeningKey(org.OrgDid, number)
	return target, nil
}
