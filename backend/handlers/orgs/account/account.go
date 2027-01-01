package account

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/orgs"
	orgsaccount "github.com/vetchium/src/typespec/orgs/account"
	"github.com/vetchium/src/typespec/orgs/authorization"
	"github.com/vetchium/src/typespec/orgs/marketplace"
	"github.com/vetchium/src/typespec/orgs/subscriptions"
	orgsproblem "github.com/vetchium/src/typespec/problem/orgs"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/dnsverify"
	"backend/internal/handlerauth"
	"backend/internal/middleware"
	orgsruntime "backend/internal/orgs"
	orgsauthn "backend/internal/orgs/auth"
	"backend/internal/orgs/domainverification"
)

func MyInfo(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		identity, _ := middleware.OrgIdentityFromContext(r.Context())
		info, err := s.Queries.GetOrgMyInfo(r.Context(), identity.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			unauthenticated(s, w, r)
			return
		}
		if err != nil {
			s.InternalError(r.Context(), w, "get Org my info", err)
			return
		}
		permissions := make([]authorization.OrgPermissionID, 0, len(info.Permissions))
		for _, permission := range info.Permissions {
			permissions = append(
				permissions, authorization.OrgPermissionID(permission),
			)
		}
		capabilities := make(
			[]marketplace.Capability, 0, len(info.MarketplaceCapabilities),
		)
		for _, capability := range info.MarketplaceCapabilities {
			capabilities = append(capabilities, marketplace.Capability(capability))
		}
		plan := subscriptions.PlanOID(info.OrgPlanOid)
		logoURL, err := logoReadURL(r.Context(), s, identity.OrgDID)
		if err != nil {
			s.InternalError(r.Context(), w, "sign Org logo URL", err)
			return
		}
		s.JSON(r.Context(), w, http.StatusOK, orgsaccount.MyInfoResponse{
			EmailAddress:      common.EmailAddress(info.EmailAddress),
			PreferredLanguage: orgs.FrontendLocale(info.PreferredLanguage),
			Permissions:       permissions,
			TOTPEnabled:       info.TotpEnabled,
			RecoveryCodesRemaining: common.TOTPRecoveryCodeCount(
				info.RecoveryCodesRemaining,
			),
			SessionAuthenticatedAt: identity.AuthenticatedAt.UTC(),
			Org:                    summary(s, info),
			PlanOID:                plan,
			LogoURL:                logoURL,
			Marketplace:            orgsaccount.MarketplaceRoles{Capabilities: capabilities},
			HomeSetupDismissed:     info.HomeSetupDismissed,
		})
	}
}

func DismissHomeSetup(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request orgsaccount.DismissHomeSetupRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		ctx := r.Context()
		identity, _ := middleware.OrgIdentityFromContext(ctx)
		active, err := handlerauth.Statement(ctx, s, identity.CountryShardID,
			func(q sqlc.Querier) (bool, error) {
				return q.DismissOrgHomeSetup(ctx, sqlc.DismissOrgHomeSetupParams{
					OrgUserID: identity.UserID,
					TenantID:  s.TenantID,
				})
			})
		if err != nil {
			s.InternalError(ctx, w, "dismiss Org home setup", err)
			return
		}
		if !active {
			unauthenticated(s, w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.Empty(ctx, w, http.StatusNoContent)
	}
}

// logoReadURL signs a short-lived read URL for the Org's logo, or returns nil
// when it has none or the object store is not configured.
func logoReadURL(
	ctx context.Context, s *orgsruntime.Server, orgDID pgtype.UUID,
) (*string, error) {
	if s.Logos == nil {
		return nil, nil
	}
	objectID, err := s.Queries.GetActiveOrgLogo(ctx, orgDID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	signed, err := s.Logos.SignLogoGet(ctx, objectID)
	if err != nil {
		return nil, err
	}
	return &signed, nil
}

// CheckDomain looks up the Org's TXT record now. Only a superadmin may, since
// a present record can re-claim a released domain for the whole Org.
func CheckDomain(s *orgsruntime.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		identity, _ := middleware.OrgIdentityFromContext(r.Context())
		held, err := s.Queries.OrgUserHoldsPermission(
			r.Context(), sqlc.OrgUserHoldsPermissionParams{
				OrgUserID:  identity.UserID,
				Permission: string(authorization.Superadmin),
			},
		)
		if err != nil {
			s.InternalError(r.Context(), w, "check Org permission", err)
			return
		}
		if !held {
			s.Problem(r.Context(), w, orgsproblem.PermissionRequiredError)
			return
		}
		result, err := s.Domains.CheckNow(
			r.Context(), identity.OrgDID, domainverification.Actor{
				Type: "org_user", ID: dbvalue.FormatUUID(identity.UserID),
				Source: "orgs-api",
			},
		)
		if errors.Is(err, domainverification.ErrNotFound) {
			unauthenticated(s, w, r)
			return
		}
		if err != nil {
			s.InternalError(r.Context(), w, "check Org domain", err)
			return
		}
		info, err := s.Queries.GetOrgMyInfo(r.Context(), identity.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			unauthenticated(s, w, r)
			return
		}
		if err != nil {
			s.InternalError(r.Context(), w, "get Org my info", err)
			return
		}
		s.JSON(r.Context(), w, http.StatusOK, orgsaccount.CheckDomainResponse{
			CheckResult: orgsaccount.DomainCheckResult(result),
			Org:         summary(s, info),
		})
	}
}

// summary maps the internal domain lifecycle onto what the portal shows: a
// release in flight is still failing, and a re-claim in flight is still
// released until the directory confirms it.
func summary(s *orgsruntime.Server, info sqlc.GetOrgMyInfoRow) orgsaccount.OrgSummary {
	status := orgsaccount.DomainStatus{
		Domain:         orgs.OrgDomain(info.Domain),
		DNSRecordName:  dnsverify.RecordName(info.Domain),
		DNSRecordValue: dnsverify.RecordValue(info.VerificationToken),
		LastVerifiedAt: info.LastVerifiedAt.Time.UTC(),
	}
	switch info.DomainState {
	case sqlc.VetchiumOrgDomainStateVerified:
		status.State = orgsaccount.DomainVerified
	case sqlc.VetchiumOrgDomainStateFailing,
		sqlc.VetchiumOrgDomainStateReleasing:
		status.State = orgsaccount.DomainFailing
		failingSince := info.FailingSince.Time.UTC()
		releaseAfter := s.Domains.ReleaseAfter(failingSince).UTC()
		status.FailingSince = &failingSince
		status.ReleaseAfter = &releaseAfter
	default:
		status.State = orgsaccount.DomainReleased
	}
	state := orgsaccount.OrgActive
	if info.OrgState == sqlc.VetchiumOrgStateSuspended {
		state = orgsaccount.OrgSuspended
	}
	return orgsaccount.OrgSummary{
		DisplayName:     common.DisplayName(info.DisplayName),
		Country:         common.CountryCode(info.Country),
		DefaultLanguage: orgs.FrontendLocale(info.DefaultLanguage),
		OrgState:        state,
		Domain:          status,
	}
}

func unauthenticated(
	s *orgsruntime.Server, w http.ResponseWriter, r *http.Request,
) {
	s.AuthenticationProblem(
		r.Context(), w, orgsproblem.AuthenticationRequiredError,
		orgsauthn.BearerChallenge,
	)
}
