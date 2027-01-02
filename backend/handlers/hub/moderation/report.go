// Package moderation serves the Hub user's reports of items and accounts
// (agent-guides/moderation.md, Reports).
package moderation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	hubspec "github.com/vetchium/src/typespec/hub"
	moderationspec "github.com/vetchium/src/typespec/hub/moderation"
	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	hubapplications "backend/handlers/hub/applications"
	hubposts "backend/handlers/hub/posts"
	"backend/internal/apiserver"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	"backend/internal/hubreports"
	"backend/internal/middleware"
)

// Report sends hub-report-submit to the tenant that holds the target
// (MOD-REP-006). It answers 202 also while the command is pending, and never
// tells the outcome of a report that a tenant took.
func Report(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request moderationspec.ReportRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.HubIdentityFromContext(ctx)
		reporterID := dbvalue.FormatUUID(identity.UserDID)
		handle, err := s.Queries.GetHubProfileViewer(ctx, identity.UserDID)
		if err != nil {
			s.InternalError(ctx, w, "read reporter", err)
			return
		}
		// A replay returns its stored outcome: the target may be gone since.
		// The sender reads the authority of the stored operation, not ours.
		known, err := s.Commands.Known(
			ctx, federationspec.HubReportSubmitKind, reporterID, key)
		if err != nil {
			s.InternalError(ctx, w, "find report operation", err)
			return
		}
		authority := commands.Principal{
			Type: directoryspec.PrincipalHubUser, DID: identity.UserDID,
		}
		if !known {
			found, details, err := authorityOf(
				ctx, s, identity.UserDID, hubspec.HubHandle(handle),
				request.Target)
			if err != nil {
				s.InternalError(ctx, w, "find reported item", err)
				return
			}
			if details != nil {
				s.Problem(ctx, w, details)
				return
			}
			if found.Type == directoryspec.PrincipalHubUser &&
				found.DID == identity.UserDID {
				s.Problem(ctx, w, hubproblem.ReportOwnTargetError)
				return
			}
			authority = found
		}
		data, err := json.Marshal(request)
		if err != nil {
			s.InternalError(ctx, w, "digest report request", err)
			return
		}
		digest := sha256.Sum256(data)
		outcome, err := s.Commands.Send(ctx, commands.Request{
			Kind:        federationspec.HubReportSubmitKind,
			Authority:   authority,
			AggregateID: reporterID,
			Owner: commands.Owner{
				Type: commands.OwnerHubUser, ID: reporterID,
				CountryShardID: identity.CountryShardID,
			},
			IdempotencyKey: key, RequestDigest: digest[:],
			Payload: federationspec.HubReportSubmitPayload{
				Target: request.Target, ReasonCode: request.ReasonCode,
				Note:               request.Note,
				ReporterHubUserDID: hubspec.HubUserDID(reporterID),
				ReporterHandle:     hubspec.HubHandle(handle),
			},
			Prepare: hubreports.Prepare(
				identity.UserDID, s.CurrentTime().UTC()),
		})
		if errors.Is(err, commands.ErrIdempotencyConflict) {
			s.Problem(ctx, w, problem.IdempotencyKeyConflictError)
			return
		}
		if err != nil {
			s.InternalError(ctx, w, "send hub-report-submit", err)
			return
		}
		switch outcome.State {
		case commands.StateSucceeded, commands.StatePending:
			w.Header().Set("Cache-Control", "no-store")
			s.Empty(ctx, w, http.StatusAccepted)
		case commands.StateFailed:
			s.Problem(ctx, w, refusal(outcome.Response.Body))
		default:
			s.Problem(ctx, w, hubproblem.ReportUnavailableError)
		}
	}
}

// authorityOf names the account that owns the target. Only the owner's tenant
// decides whether the item is there and visible, except for a reply, whose
// author the reporter's tenant reads first (MOD-REP-006).
func authorityOf(
	ctx context.Context, s *hubruntime.Server, viewer pgtype.UUID,
	viewerHandle hubspec.HubHandle, target moderationspec.ReportTarget,
) (commands.Principal, problem.Body, error) {
	notFound := hubproblem.ReportTargetNotFoundError
	unavailable := hubproblem.ReportUnavailableError
	user := commands.Principal{Type: directoryspec.PrincipalHubUser}
	var details problem.Body
	var err error
	switch target.Type {
	case common.ModerationTargetPost, common.ModerationTargetArticle:
		var location hubposts.Location
		location, details = hubposts.Locate(
			ctx, s, *target.Owner, notFound, unavailable)
		user.DID = location.DID
	case common.ModerationTargetHubUser:
		var location hubposts.Location
		location, details = hubposts.Locate(
			ctx, s, *target.Address, notFound, unavailable)
		user.DID = location.DID
	case common.ModerationTargetReply:
		user.DID, details, err = hubposts.ReplyAuthor(
			ctx, s, viewer, viewerHandle, *target.Owner, *target.PostID,
			*target.ReplyID, notFound, unavailable)
	case common.ModerationTargetOpening, common.ModerationTargetOrg:
		var org pgtype.UUID
		org, details, err = hubapplications.LocateOrg(
			ctx, s, *target.Domain, notFound, unavailable)
		return commands.Principal{
			Type: directoryspec.PrincipalOrg, DID: org,
		}, details, err
	default:
		return user, nil, fmt.Errorf("unknown target type %q", target.Type)
	}
	return user, details, err
}

// refusal maps the stored problem of a failed report command to a problem the
// operation declares. Any other problem means no tenant could decide.
func refusal(body []byte) problem.Body {
	var details problem.Details
	if json.Unmarshal(body, &details) != nil {
		return hubproblem.ReportUnavailableError
	}
	switch details.Type {
	case hubproblem.ReportTargetNotFoundError.Type,
		federationproblem.AuthorityNotFoundError.Type:
		return hubproblem.ReportTargetNotFoundError
	case hubproblem.ReportLimitReachedError.Type:
		return hubproblem.ReportLimitReachedError
	default:
		return hubproblem.ReportUnavailableError
	}
}
