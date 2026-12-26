package applications

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	hubspec "github.com/vetchium/src/typespec/hub"
	applicationspec "github.com/vetchium/src/typespec/hub/applications"
	"github.com/vetchium/src/typespec/hub/profile"
	orgapplications "github.com/vetchium/src/typespec/orgs/applications"
	"github.com/vetchium/src/typespec/orgs/marketplace"
	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/handlerauth"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
)

// The relay's deterministic authority-not-found means the directory no
// longer has the Org the domain resolved to.
var applyRejections = map[string]problem.Details{
	hubproblem.OpeningNotFoundError.Type:           hubproblem.OpeningNotFoundError,
	hubproblem.OpeningNotAcceptingError.Type:       hubproblem.OpeningNotAcceptingError,
	hubproblem.ApplicationExistsError.Type:         hubproblem.ApplicationExistsError,
	hubproblem.ReferralAgencyNotEligibleError.Type: hubproblem.ReferralAgencyNotEligibleError,
	federationproblem.AuthorityNotFoundError.Type:  hubproblem.OrgNotFoundError,
}

func Apply(s *hubruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request applicationspec.ApplyToOpeningRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		key, ok := handlerauth.IdempotencyKey(s, w, r)
		if !ok {
			return
		}
		identity, _ := middleware.HubIdentityFromContext(r.Context())
		orgDID, ok := resolveOrgForWrite(s, w, r, request.Domain,
			hubproblem.OrgNotFoundError)
		if !ok {
			return
		}
		snapshot, err := applicantSnapshot(r.Context(), s.Queries,
			identity.UserDID)
		if err != nil {
			s.InternalError(r.Context(), w, "build applicant snapshot", err)
			return
		}
		digest, err := requestDigest(request)
		if err != nil {
			s.InternalError(r.Context(), w, "digest apply request", err)
			return
		}
		var referral *federationspec.ApplicationReferral
		if request.ReferralAgencyDomain != nil {
			hasSuggestion, err := s.Queries.HasHubAgencyPointerSuggestion(r.Context(),
				sqlc.HasHubAgencyPointerSuggestionParams{
					HubUserDid:     identity.UserDID,
					AgencyDomain:   string(*request.ReferralAgencyDomain),
					ConsumerDomain: string(request.Domain),
					OpeningNumber:  fmt.Sprintf("%d", request.OpeningNumber),
				})
			if err != nil {
				s.InternalError(r.Context(), w, "check agency pointer suggestion", err)
				return
			}
			route := marketplace.ReferralRouteDeclared
			if hasSuggestion {
				route = marketplace.ReferralRouteSuggested
			}
			referral = &federationspec.ApplicationReferral{
				AgencyDomain: *request.ReferralAgencyDomain,
				Route:        route,
			}
		}
		response, ok := sendCommand(s, w, r, commandRequest{
			kind: federationspec.HubApplyKind, orgDID: orgDID,
			opening: request.OpeningNumber, applicant: identity.UserDID, countryShardID: identity.CountryShardID,
			key: key, digest: digest,
			payload: federationspec.HubApplyPayload{
				OpeningNumber: request.OpeningNumber,
				ApplicantDID: hubspec.HubUserDID(
					dbvalue.FormatUUID(identity.UserDID),
				),
				CoverNote: request.CoverNote, Answers: request.Answers,
				Snapshot: snapshot, Referral: referral,
			},
		})
		if !ok {
			return
		}
		if response.Status != http.StatusCreated {
			if invalid, ok := answersInvalid(response); ok {
				s.Problem(r.Context(), w, invalid)
				return
			}
			writeRejection(s, w, r, response, applyRejections)
			return
		}
		var result federationspec.HubApplyResult
		if err := json.Unmarshal(response.Body, &result); err != nil ||
			result.OpeningNumber != request.OpeningNumber {
			s.InternalError(r.Context(), w, "decode hub-apply result",
				fmt.Errorf("unexpected result: %v", err))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.JSON(r.Context(), w, http.StatusCreated,
			applicationspec.ApplicationReference{
				Domain: request.Domain, OpeningNumber: result.OpeningNumber,
				ApplicationNumber: result.ApplicationNumber,
			})
	}
}

// answersInvalid passes on the Org tenant's answer refusal with its question
// ids, which a static rejection mapping would drop; a malformed one is left
// to writeRejection as a fault between tenants.
func answersInvalid(
	response commands.Response,
) (hubproblem.ApplicationAnswersInvalidDetails, bool) {
	var body hubproblem.ApplicationAnswersInvalidDetails
	if err := json.Unmarshal(response.Body, &body); err != nil {
		return body, false
	}
	refusal := hubproblem.ApplicationAnswersInvalidError(body.QuestionIDs)
	if body.Type != refusal.Type || response.Status != refusal.Status ||
		len(body.QuestionIDs) == 0 ||
		len(body.QuestionIDs) > 2*orgapplications.MaxApplicationAnswers {
		return body, false
	}
	for _, id := range body.QuestionIDs {
		if !common.IsApplicationQuestionID(id) {
			return body, false
		}
	}
	return refusal, true
}

// applicantSnapshot is the caller's profile view as of now, without the
// picture, and their saved ideal job; professional-email evidence is not part
// of the view, and whether they are looking for a job is never read here.
func applicantSnapshot(
	ctx context.Context, q sqlc.Querier, did pgtype.UUID,
) (profile.ApplicantSnapshot, error) {
	row, err := q.GetHubPublicProfile(ctx, did)
	if err != nil {
		return profile.ApplicantSnapshot{}, err
	}
	snapshot := profile.ApplicantSnapshot{
		DisplayName:     common.DisplayName(row.DisplayName),
		Handle:          hubspec.HubHandle(row.Handle),
		ResidentCountry: common.CountryCode(row.ResidentCountry),
	}
	if row.ProfileAlias.Valid {
		alias := directoryspec.HubAlias(row.ProfileAlias.String)
		snapshot.ProfileAlias = &alias
	}
	if row.Biography.Valid {
		biography := profile.ProfileLongText(row.Biography.String)
		snapshot.Biography = &biography
	}
	idealJob, err := q.GetHubIdealJob(ctx, did)
	if err != nil {
		return profile.ApplicantSnapshot{}, fmt.Errorf("read ideal job: %w", err)
	}
	if idealJob.Valid {
		text := hubspec.IdealJob(idealJob.String)
		snapshot.IdealJob = &text
	}
	for _, item := range []struct {
		name   string
		data   []byte
		target any
	}{
		{"websites", row.Websites, &snapshot.Websites},
		{"work experiences", row.WorkExperiences, &snapshot.WorkExperiences},
		{"certifications", row.Certifications, &snapshot.Certifications},
		{"language abilities", row.LanguageAbilities, &snapshot.LanguageAbilities},
		{"educational qualifications", row.EducationalQualifications,
			&snapshot.EducationalQualifications},
	} {
		if err := json.Unmarshal(item.data, item.target); err != nil {
			return profile.ApplicantSnapshot{}, fmt.Errorf("decode %s: %w",
				item.name, err)
		}
	}
	return snapshot.Normalized(), nil
}
