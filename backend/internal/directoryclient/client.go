// Package directoryclient calls the global Hub and Org identity directory
// through either a tenant-local bearer-authenticated relay or coordinator mTLS.
package directoryclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"
	"time"

	"backend/internal/countryshards"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/problem"
)

const (
	MeshPrefix        = "/mesh/directory"
	CoordinatorPrefix = "/api/global-coordinator/directory"
	maxResponseBytes  = 1 << 20
)

var ErrInvalidResponse = errors.New("invalid directory response")

type Outcome struct {
	Status    int
	Principal *HubPrincipal
	Problem   *problem.Details
}

type OrgOutcome struct {
	Status  int
	Org     *OrgPrincipal
	Problem *problem.Details
}

type EmailChangeOutcome struct {
	Status      int
	Reservation *directoryspec.HubAccountEmailChangeReservationResponse
	Problem     *problem.Details
}

type Client struct {
	baseURL    string
	prefix     string
	credential string
	httpClient *http.Client
	shards     *countryshards.Table

	// Set by UseTenantCopy; a client without them keeps no accounts.
	tenantID directoryspec.TenantID
	accounts AccountCache
	log      *slog.Logger
}

func New(baseURL, prefix, credential string, timeout time.Duration) *Client {
	return newClient(baseURL, prefix, credential, timeout, nil)
}

func NewMutualTLS(
	baseURL, prefix string, timeout time.Duration, tlsConfig *tls.Config,
) *Client {
	return newClient(baseURL, prefix, "", timeout, tlsConfig)
}

func newClient(
	baseURL, prefix, credential string, timeout time.Duration,
	tlsConfig *tls.Config,
) *Client {
	transport := http.DefaultTransport
	if tlsConfig != nil {
		transport = &http.Transport{TLSClientConfig: tlsConfig}
	}
	client := &Client{
		baseURL: strings.TrimRight(baseURL, "/"), prefix: prefix,
		credential: credential,
		httpClient: &http.Client{
			Timeout: timeout, Transport: transport,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
	client.shards = countryshards.NewTable(client, nil, "")
	return client
}

func (c *Client) ResolveProfileSlug(
	ctx context.Context, request directoryspec.ResolveProfileSlugRequest,
) (ProfileSlugRoute, *problem.Details, error) {
	var result ProfileSlugRoute
	status, body, mediaType, err := c.do(ctx, "resolve-profile-slug", request)
	if err != nil {
		return result, nil, err
	}
	if status == http.StatusOK && mediaType == "application/json" {
		if err := decode(body, &result.ResolveProfileSlugResponse); err != nil {
			return result, nil, err
		}
		if !hubspec.IsHubUserDID(result.HubUserDID) ||
			!directoryspec.IsProfileSlug(result.Slug) ||
			(result.Kind != directoryspec.ProfileSlugKindHandle &&
				result.Kind != directoryspec.ProfileSlugKindAlias) {
			return result, nil, fmt.Errorf("%w: invalid lookup result", ErrInvalidResponse)
		}
		tenantID, err := c.tenantOf(
			ctx, result.CountryShardID, result.CountryShardVersion,
		)
		if err != nil {
			return ProfileSlugRoute{}, nil, err
		}
		result.HomeTenantID = tenantID
		c.remember(ctx, directoryspec.PrincipalHubUser,
			string(result.HubUserDID), result.CountryShardID, tenantID)
		return result, nil, nil
	}
	details, err := decodeProblem(status, mediaType, body)
	return result, details, err
}

func (c *Client) ReserveHubPrincipal(
	ctx context.Context, request directoryspec.ReserveHubPrincipalRequest,
) (Outcome, error) {
	return c.command(ctx, "reserve-hub-principal", request)
}

func (c *Client) ActivateHubPrincipal(
	ctx context.Context, request directoryspec.ActivateHubPrincipalRequest,
) (Outcome, error) {
	return c.command(ctx, "activate-hub-principal", request)
}

func (c *Client) SetHubAlias(
	ctx context.Context, request directoryspec.SetHubAliasRequest,
) (Outcome, error) {
	return c.command(ctx, "set-hub-alias", request)
}

func (c *Client) command(ctx context.Context, operation string, request any) (Outcome, error) {
	status, body, details, err := commandResult(
		ctx, c, operation, request, validPrincipal,
	)
	outcome := Outcome{Status: status, Problem: details}
	if err != nil || body == nil {
		return outcome, err
	}
	tenantID, err := c.tenantOf(
		ctx, body.CountryShardID, body.CountryShardVersion,
	)
	if err != nil {
		return Outcome{}, err
	}
	outcome.Principal = &HubPrincipal{
		PrincipalCommandResponse: *body, HomeTenantID: tenantID,
	}
	return outcome, nil
}

func (c *Client) ResolveOrgDomain(
	ctx context.Context, request directoryspec.ResolveOrgDomainRequest,
) (OrgDomainRoute, *problem.Details, error) {
	return c.resolveOrgDomain(ctx, "resolve-org-domain", request)
}

// ResolveOrgSignInDomain also finds the last Org of a released domain
// (CS-LOG-004). Only a sign-in lookup may use it.
func (c *Client) ResolveOrgSignInDomain(
	ctx context.Context, request directoryspec.ResolveOrgDomainRequest,
) (OrgDomainRoute, *problem.Details, error) {
	return c.resolveOrgDomain(ctx, "resolve-org-sign-in-domain", request)
}

func (c *Client) resolveOrgDomain(
	ctx context.Context, operation string,
	request directoryspec.ResolveOrgDomainRequest,
) (OrgDomainRoute, *problem.Details, error) {
	var result OrgDomainRoute
	status, body, mediaType, err := c.do(ctx, operation, request)
	if err != nil {
		return result, nil, err
	}
	if status == http.StatusOK && mediaType == "application/json" {
		if err := decode(body, &result.ResolveOrgDomainResponse); err != nil {
			return result, nil, err
		}
		if !orgs.IsOrgDID(result.OrgDID) || !orgs.IsOrgDomain(result.Domain) {
			return result, nil, fmt.Errorf("%w: invalid Org lookup result", ErrInvalidResponse)
		}
		tenantID, err := c.tenantOf(
			ctx, result.CountryShardID, result.CountryShardVersion,
		)
		if err != nil {
			return OrgDomainRoute{}, nil, err
		}
		result.HomeTenantID = tenantID
		c.remember(ctx, directoryspec.PrincipalOrg,
			string(result.OrgDID), result.CountryShardID, tenantID)
		return result, nil, nil
	}
	details, err := decodeProblem(status, mediaType, body)
	return result, details, err
}

func (c *Client) ListCountryShards(
	ctx context.Context, request directoryspec.ListCountryShardsRequest,
) (directoryspec.ListCountryShardsResponse, *problem.Details, error) {
	var result directoryspec.ListCountryShardsResponse
	status, body, mediaType, err := c.do(ctx, "list-country-shards", request)
	if err != nil {
		return result, nil, err
	}
	if status == http.StatusOK && mediaType == "application/json" {
		if err := decode(body, &result); err != nil {
			return result, nil, err
		}
		if !validCountryShards(result.CountryShards) {
			return result, nil, fmt.Errorf("%w: invalid country_shards", ErrInvalidResponse)
		}
		return result, nil, nil
	}
	details, err := decodeProblem(status, mediaType, body)
	return result, details, err
}

// validCountryShards refuses a list that could give one number two meanings.
func validCountryShards(shards []directoryspec.CountryShard) bool {
	seen := map[directoryspec.CountryShardID]bool{}
	for _, shard := range shards {
		if !directoryspec.IsCountryShardID(shard.CountryShardID) ||
			seen[shard.CountryShardID] ||
			!common.IsCountryCode(shard.DataCountry) ||
			!directoryspec.IsTenantID(shard.TenantID) || shard.Version < 1 {
			return false
		}
		seen[shard.CountryShardID] = true
	}
	return true
}

func (c *Client) ResolvePrincipal(
	ctx context.Context, request directoryspec.ResolvePrincipalRequest,
) (PrincipalRoute, *problem.Details, error) {
	if cached, found := c.cachedPrincipal(ctx, request); found {
		return cached, nil, nil
	}
	var result PrincipalRoute
	status, body, mediaType, err := c.do(ctx, "resolve-principal", request)
	if err != nil {
		return result, nil, err
	}
	if status == http.StatusOK && mediaType == "application/json" {
		if err := decode(body, &result.ResolvePrincipalResponse); err != nil {
			return result, nil, err
		}
		if result.PrincipalType != request.PrincipalType ||
			result.PrincipalDID != request.PrincipalDID {
			return result, nil, fmt.Errorf("%w: invalid principal lookup result", ErrInvalidResponse)
		}
		tenantID, err := c.tenantOf(
			ctx, result.CountryShardID, result.CountryShardVersion,
		)
		if err != nil {
			return PrincipalRoute{}, nil, err
		}
		result.HomeTenantID = tenantID
		c.remember(ctx, result.PrincipalType,
			string(result.PrincipalDID), result.CountryShardID, tenantID)
		return result, nil, nil
	}
	details, err := decodeProblem(status, mediaType, body)
	return result, details, err
}

func (c *Client) ReserveOrgPrincipal(
	ctx context.Context, request directoryspec.ReserveOrgPrincipalRequest,
) (OrgOutcome, error) {
	return c.orgCommand(ctx, "reserve-org-principal", request)
}

func (c *Client) ActivateOrgPrincipal(
	ctx context.Context, request directoryspec.ActivateOrgPrincipalRequest,
) (OrgOutcome, error) {
	return c.orgCommand(ctx, "activate-org-principal", request)
}

func (c *Client) ReleaseOrgDomain(
	ctx context.Context, request directoryspec.ReleaseOrgDomainRequest,
) (OrgOutcome, error) {
	return c.orgCommand(ctx, "release-org-domain", request)
}

func (c *Client) ClaimOrgDomain(
	ctx context.Context, request directoryspec.ClaimOrgDomainRequest,
) (OrgOutcome, error) {
	return c.orgCommand(ctx, "claim-org-domain", request)
}

func (c *Client) orgCommand(
	ctx context.Context, operation string, request any,
) (OrgOutcome, error) {
	status, body, details, err := commandResult(
		ctx, c, operation, request, validOrgPrincipal,
	)
	outcome := OrgOutcome{Status: status, Problem: details}
	if err != nil || body == nil {
		return outcome, err
	}
	tenantID, err := c.tenantOf(
		ctx, body.CountryShardID, body.CountryShardVersion,
	)
	if err != nil {
		return OrgOutcome{}, err
	}
	outcome.Org = &OrgPrincipal{
		OrgPrincipalCommandResponse: *body, HomeTenantID: tenantID,
	}
	return outcome, nil
}

func (c *Client) ResolveHubAccountEmail(
	ctx context.Context, request directoryspec.ResolveHubAccountEmailRequest,
) (AccountEmailRoute, *problem.Details, error) {
	var result AccountEmailRoute
	status, body, mediaType, err := c.do(ctx, "resolve-hub-account-email", request)
	if err != nil {
		return result, nil, err
	}
	if status == http.StatusOK && mediaType == "application/json" {
		if err := decode(body, &result.ResolveHubAccountEmailResponse); err != nil {
			return result, nil, err
		}
		tenantID, err := c.tenantOf(
			ctx, result.CountryShardID, result.CountryShardVersion,
		)
		if err != nil {
			return AccountEmailRoute{}, nil, err
		}
		result.HomeTenantID = tenantID
		return result, nil, nil
	}
	details, err := decodeProblem(status, mediaType, body)
	return result, details, err
}

func (c *Client) ReserveHubAccountEmailChange(
	ctx context.Context, request directoryspec.ReserveHubAccountEmailChangeRequest,
) (EmailChangeOutcome, error) {
	return c.emailChangeCommand(ctx, "reserve-hub-account-email-change", request)
}

func (c *Client) FinalizeHubAccountEmailChange(
	ctx context.Context, request directoryspec.FinalizeHubAccountEmailChangeRequest,
) (EmailChangeOutcome, error) {
	return c.emailChangeCommand(ctx, "finalize-hub-account-email-change", request)
}

func (c *Client) AbandonHubAccountEmailChange(
	ctx context.Context, request directoryspec.AbandonHubAccountEmailChangeRequest,
) (EmailChangeOutcome, error) {
	return c.emailChangeCommand(ctx, "abandon-hub-account-email-change", request)
}

func (c *Client) emailChangeCommand(
	ctx context.Context, operation string, request any,
) (EmailChangeOutcome, error) {
	status, body, details, err := commandResult(
		ctx, c, operation, request, validEmailChangeReservation,
	)
	return EmailChangeOutcome{Status: status, Reservation: body, Problem: details}, err
}

func validEmailChangeReservation(
	response directoryspec.HubAccountEmailChangeReservationResponse,
) bool {
	return directoryspec.IsEmailChangeReservationState(response.State)
}

func commandResult[R any](
	ctx context.Context, c *Client, operation string, request any,
	valid func(R) bool,
) (int, *R, *problem.Details, error) {
	status, body, mediaType, err := c.do(ctx, operation, request)
	if err != nil {
		return 0, nil, nil, err
	}
	if status == http.StatusOK && mediaType == "application/json" {
		var response R
		if err := decode(body, &response); err != nil {
			return 0, nil, nil, err
		}
		if !valid(response) {
			return 0, nil, nil, fmt.Errorf("%w: invalid principal", ErrInvalidResponse)
		}
		return status, &response, nil, nil
	}
	details, err := decodeProblem(status, mediaType, body)
	if err != nil {
		return 0, nil, nil, err
	}
	return status, nil, details, nil
}

func validOrgPrincipal(principal directoryspec.OrgPrincipalCommandResponse) bool {
	return orgs.IsOrgDID(principal.OrgDID) &&
		(principal.Domain == nil || orgs.IsOrgDomain(*principal.Domain)) &&
		directoryspec.IsCountryShardID(principal.CountryShardID) &&
		principal.CountryShardVersion >= 1 &&
		(principal.State == directoryspec.PrincipalProvisioning ||
			principal.State == directoryspec.PrincipalActive)
}

func validPrincipal(principal directoryspec.PrincipalCommandResponse) bool {
	if !hubspec.IsHubUserDID(principal.HubUserDID) ||
		!hubspec.IsHubHandle(principal.Handle) ||
		!directoryspec.IsCountryShardID(principal.CountryShardID) ||
		principal.CountryShardVersion < 1 ||
		(principal.State != directoryspec.PrincipalProvisioning &&
			principal.State != directoryspec.PrincipalActive) {
		return false
	}
	if principal.ProfileAlias != nil &&
		!directoryspec.IsHubAlias(*principal.ProfileAlias) {
		return false
	}
	return true
}

func (c *Client) do(
	ctx context.Context, operation string, payload any,
) (int, []byte, string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, "", err
	}
	request, err := http.NewRequestWithContext(
		ctx, http.MethodPost,
		c.baseURL+c.prefix+"/"+operation, bytes.NewReader(body),
	)
	if err != nil {
		return 0, nil, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	if c.credential != "" {
		request.Header.Set("Authorization", "Bearer "+c.credential)
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return 0, nil, "", fmt.Errorf("directory %s: %w", operation, err)
	}
	defer func() { _ = response.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return 0, nil, "", err
	}
	if len(data) > maxResponseBytes {
		return 0, nil, "", fmt.Errorf("%w: body too large", ErrInvalidResponse)
	}
	mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	return response.StatusCode, data, mediaType, nil
}

func decode(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidResponse, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("%w: trailing data", ErrInvalidResponse)
	}
	return nil
}

func decodeProblem(status int, mediaType string, body []byte) (*problem.Details, error) {
	if mediaType != problem.MediaType {
		return nil, fmt.Errorf("%w: status %d content type %q", ErrInvalidResponse, status, mediaType)
	}
	var details problem.Details
	if err := decode(body, &details); err != nil {
		return nil, err
	}
	if details.Status != status || details.Type == "" || details.Title == "" {
		return nil, fmt.Errorf("%w: inconsistent problem", ErrInvalidResponse)
	}
	return &details, nil
}
