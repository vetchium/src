// Package openingsearch searches Openings: a Reader answers one tenant's
// search from its database, and a Searcher asks every tenant and merges the
// answers (OPN-SRCH-002).
package openingsearch

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/orgs"

	"backend/internal/db/sqlc"
	"backend/internal/publicopenings"
)

type Queries interface {
	SearchOpenings(
		context.Context, sqlc.SearchOpeningsParams,
	) ([]sqlc.SearchOpeningsRow, error)
	SuggestOpeningOrgs(
		context.Context, sqlc.SuggestOpeningOrgsParams,
	) ([]sqlc.SuggestOpeningOrgsRow, error)
}

type Reader struct {
	Queries Queries
	Logos   publicopenings.LogoSigner
}

// filters is the normalized query a pagination key binds (OPN-SRCH-005).
type filters struct {
	Keyword          string   `json:"keyword,omitempty"`
	OrgDomain        string   `json:"org_domain,omitempty"`
	TagOIDs          []string `json:"tag_oids,omitempty"`
	WorkCountries    []string `json:"work_countries,omitempty"`
	WorkArrangements []string `json:"work_arrangements,omitempty"`
	EmploymentTypes  []string `json:"employment_types,omitempty"`
	PostedWithinDays *int32   `json:"posted_within_days,omitempty"`
	ExperienceYears  *int32   `json:"experience_years,omitempty"`
	EducationLevel   string   `json:"education_level,omitempty"`
	SalaryDisclosed  bool     `json:"salary_disclosed,omitempty"`
}

func sortedStrings[T ~string](items []T) []string {
	if items == nil {
		return nil
	}
	values := make([]string, len(items))
	for i, item := range items {
		values[i] = string(item)
	}
	slices.Sort(values)
	return values
}

func filtersFor(query openingsspec.OpeningSearchQuery) filters {
	f := filters{
		TagOIDs:          sortedStrings(query.TagOIDs),
		WorkCountries:    sortedStrings(query.WorkCountries),
		WorkArrangements: sortedStrings(query.WorkArrangements),
		EmploymentTypes:  sortedStrings(query.EmploymentTypes),
		SalaryDisclosed:  query.SalaryDisclosed != nil && *query.SalaryDisclosed,
	}
	if query.Keyword != nil {
		f.Keyword = strings.ToLower(string(*query.Keyword))
	}
	if query.OrgDomain != nil {
		f.OrgDomain = string(*query.OrgDomain)
	}
	if query.PostedWithinDays != nil {
		days := int32(*query.PostedWithinDays)
		f.PostedWithinDays = &days
	}
	if query.ExperienceYears != nil {
		years := int32(*query.ExperienceYears)
		f.ExperienceYears = &years
	}
	if query.EducationLevel != nil {
		f.EducationLevel = string(*query.EducationLevel)
	}
	return f
}

// idealJobText is the text to match under the match sort, and nil otherwise.
func idealJobText(query openingsspec.OpeningSearchQuery) *string {
	if query.EffectiveSort() != openingsspec.SortIdealJobMatch || query.IdealJobText == nil {
		return nil
	}
	text := string(*query.IdealJobText)
	return &text
}

func textParam(value string) pgtype.Text {
	return pgtype.Text{String: value, Valid: value != ""}
}

// keywordParam sends the keyword as given; PostgreSQL lower() does the
// case folding, which can differ from the Go folding the key binds.
func keywordParam(keyword *openingsspec.OpeningSearchKeyword) pgtype.Text {
	if keyword == nil {
		return pgtype.Text{}
	}
	return pgtype.Text{String: string(*keyword), Valid: true}
}

func int4Param(value *int32) pgtype.Int4 {
	if value == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: *value, Valid: true}
}

// logoURLs signs each distinct logo once per call (OPN-SRCH-006).
type logoURLs struct {
	signer publicopenings.LogoSigner
	signed map[[16]byte]string
}

func (l *logoURLs) publicOrg(
	ctx context.Context, domain, displayName, country string, logoID pgtype.UUID,
) (openingsspec.PublicOrg, error) {
	org := openingsspec.PublicOrg{
		Domain: orgs.OrgDomain(domain), DisplayName: common.DisplayName(displayName),
		Country: common.CountryCode(country),
	}
	if !logoID.Valid {
		return org, nil
	}
	url, ok := l.signed[logoID.Bytes]
	if !ok {
		if l.signer == nil {
			return org, fmt.Errorf("org logo signer unavailable")
		}
		var err error
		url, err = l.signer.SignLogoGet(ctx, logoID)
		if err != nil {
			return org, fmt.Errorf("sign Org logo: %w", err)
		}
		l.signed[logoID.Bytes] = url
	}
	org.LogoURL = &url
	return org, nil
}

// Page answers the results of query that follow query.After, from the local
// database, at most one page of them. It never logs the query or the ideal-job
// text (OPN-SRCH-008).
func (r Reader) Page(
	ctx context.Context, query openingsspec.OpeningSearchQuery,
) (openingsspec.TenantSearchOpeningsResponse, error) {
	var response openingsspec.TenantSearchOpeningsResponse
	f := filtersFor(query)
	params := sqlc.SearchOpeningsParams{
		TagOids:          f.TagOIDs,
		Keyword:          keywordParam(query.Keyword),
		OrgDomain:        textParam(f.OrgDomain),
		WorkCountries:    f.WorkCountries,
		WorkArrangements: f.WorkArrangements,
		EmploymentTypes:  f.EmploymentTypes,
		PostedWithinDays: int4Param(f.PostedWithinDays),
		ExperienceYears:  int4Param(f.ExperienceYears),
		EducationLevel:   textParam(f.EducationLevel),
		SalaryDisclosed:  f.SalaryDisclosed,
		PageSize:         query.EffectiveLimit() + 1,
	}
	if text := idealJobText(query); text != nil {
		params.IdealJobText = pgtype.Text{String: *text, Valid: true}
	}
	if after := query.After; after != nil {
		params.CursorAt = pgtype.Timestamptz{Time: after.FirstPublishedAt, Valid: true}
		params.CursorRank = pgtype.Float4{Float32: after.Rank, Valid: true}
		params.CursorMatchedTags = pgtype.Int4{Int32: after.MatchedTags, Valid: true}
		params.CursorDomain = pgtype.Text{String: string(after.Domain), Valid: true}
		params.CursorNumber = pgtype.Int4{Int32: int32(after.OpeningNumber), Valid: true}
	}
	rows, err := r.Queries.SearchOpenings(ctx, params)
	if err != nil {
		return response, err
	}
	response.HasMore = len(rows) > int(query.EffectiveLimit())
	if response.HasMore {
		rows = rows[:query.EffectiveLimit()]
	}
	logos := logoURLs{signer: r.Logos, signed: map[[16]byte]string{}}
	response.Results = make([]openingsspec.TenantOpeningSearchResult, 0, len(rows))
	for _, row := range rows {
		org, err := logos.publicOrg(ctx, row.Domain, row.DisplayName, row.Country, row.LogoObjectID)
		if err != nil {
			return openingsspec.TenantSearchOpeningsResponse{}, err
		}
		result := openingsspec.TenantOpeningSearchResult{
			OpeningSearchResult: openingsspec.OpeningSearchResult{Org: org},
			Rank:                row.Rank, MatchedTags: row.MatchedTags,
		}
		if err := json.Unmarshal(row.Summary, &result.Opening); err != nil {
			return openingsspec.TenantSearchOpeningsResponse{},
				fmt.Errorf("decode Opening search summary: %w", err)
		}
		response.Results = append(response.Results, result)
	}
	return response, nil
}

// Suggestions lists the local Orgs an Opening search could return whose name
// or domain matches the query (OPN-SRCH-007). It never logs the query.
func (r Reader) Suggestions(
	ctx context.Context, query openingsspec.SuggestOpeningOrgsQuery,
) (openingsspec.TenantSuggestOpeningOrgsResponse, error) {
	var response openingsspec.TenantSuggestOpeningOrgsResponse
	rows, err := r.Queries.SuggestOpeningOrgs(ctx, sqlc.SuggestOpeningOrgsParams{
		Query: string(query.Query), MaxOrgs: openingsspec.MaxOpeningOrgSuggestions,
	})
	if err != nil {
		return response, err
	}
	logos := logoURLs{signer: r.Logos, signed: map[[16]byte]string{}}
	response.Orgs = make([]openingsspec.TenantSuggestedOrg, 0, len(rows))
	for _, row := range rows {
		org, err := logos.publicOrg(ctx, row.Domain, row.DisplayName, row.Country, row.LogoObjectID)
		if err != nil {
			return openingsspec.TenantSuggestOpeningOrgsResponse{}, err
		}
		response.Orgs = append(response.Orgs, openingsspec.TenantSuggestedOrg{
			Org: org, SortName: row.SortName,
		})
	}
	return response, nil
}
