package openingsearch

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/hub"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/orgs"

	"backend/internal/db/sqlc"
)

type queryStub struct {
	searchRows  []sqlc.SearchOpeningsRow
	searchArg   sqlc.SearchOpeningsParams
	suggestRows []sqlc.SuggestOpeningOrgsRow
	suggestArg  sqlc.SuggestOpeningOrgsParams
}

func (s *queryStub) SearchOpenings(
	_ context.Context, arg sqlc.SearchOpeningsParams,
) ([]sqlc.SearchOpeningsRow, error) {
	s.searchArg = arg
	return s.searchRows, nil
}

func (s *queryStub) SuggestOpeningOrgs(
	_ context.Context, arg sqlc.SuggestOpeningOrgsParams,
) ([]sqlc.SuggestOpeningOrgsRow, error) {
	s.suggestArg = arg
	return s.suggestRows, nil
}

type logoStub struct{ calls int }

func (s *logoStub) SignLogoGet(_ context.Context, id pgtype.UUID) (string, error) {
	s.calls++
	return fmt.Sprintf("https://media.example/%x", id.Bytes[0]), nil
}

func searchRow(domain string, logo byte, number int, matched int32) sqlc.SearchOpeningsRow {
	row := sqlc.SearchOpeningsRow{
		MatchedTags: matched, Domain: domain, DisplayName: "Org " + domain,
		Country: "SG",
		Summary: fmt.Appendf(nil, `{"opening_number":%d,"title":"Opening",`+
			`"employing_country":"SG","work_arrangement":"hybrid",`+
			`"employment_type":"full_time",`+
			`"first_published_at":"2026-10-%02dT01:00:00.123456Z","tags":["golang"],`+
			`"salary":{"currency":"SGD","min":1,"max":2,"period":"month"}}`,
			number, number),
	}
	if logo != 0 {
		row.LogoObjectID = pgtype.UUID{Bytes: [16]byte{logo}, Valid: true}
	}
	return row
}

func fullQuery() openingsspec.OpeningSearchQuery {
	keyword := openingsspec.OpeningSearchKeyword("Engineer")
	domain := orgs.OrgDomain("example.com")
	posted := openingsspec.PostedWithinWeek
	years := openingsspec.OpeningSearchExperienceYears(0)
	education := common.OpeningBachelor
	salary := true
	limit := openingsspec.OpeningSearchPageSize(2)
	return openingsspec.OpeningSearchQuery{
		OpeningSearchFilters: openingsspec.OpeningSearchFilters{
			Keyword: &keyword, OrgDomain: &domain,
			TagOIDs:          []common.OpeningTagOID{"rust", "golang"},
			WorkCountries:    []common.CountryCode{"SG", "IN"},
			WorkArrangements: []common.OpeningWorkArrangement{common.OpeningRemote, common.OpeningHybrid},
			EmploymentTypes:  []common.OpeningEmploymentType{common.OpeningPartTime, common.OpeningFullTime},
			PostedWithinDays: &posted, ExperienceYears: &years,
			EducationLevel: &education, SalaryDisclosed: &salary, Limit: &limit,
		},
	}
}

func TestPagePassesNormalizedFiltersAndTrimsThePage(t *testing.T) {
	stub := &queryStub{searchRows: []sqlc.SearchOpeningsRow{
		searchRow("b.example", 0, 3, 2), searchRow("a.example", 0, 2, 1),
		searchRow("a.example", 0, 1, 1),
	}}
	reader := Reader{Queries: stub}
	response, err := reader.Page(context.Background(), fullQuery())
	if err != nil || len(response.Results) != 2 || !response.HasMore {
		t.Fatalf("first page = %+v, %v", response, err)
	}
	arg := stub.searchArg
	if arg.PageSize != 3 || arg.CursorAt.Valid || arg.Keyword.String != "Engineer" ||
		arg.OrgDomain.String != "example.com" ||
		!slices.Equal(arg.TagOids, []string{"golang", "rust"}) ||
		!slices.Equal(arg.WorkCountries, []string{"IN", "SG"}) ||
		!slices.Equal(arg.WorkArrangements, []string{"hybrid", "remote"}) ||
		!slices.Equal(arg.EmploymentTypes, []string{"full_time", "part_time"}) ||
		arg.PostedWithinDays != (pgtype.Int4{Int32: 7, Valid: true}) ||
		arg.ExperienceYears != (pgtype.Int4{Int32: 0, Valid: true}) ||
		arg.EducationLevel.String != "bachelor" || !arg.SalaryDisclosed {
		t.Fatalf("query parameters = %+v", arg)
	}
	second := response.Results[1]
	if second.Org.Domain != "a.example" || second.Opening.OpeningNumber != 2 ||
		second.Opening.Salary == nil || len(second.Opening.Tags) != 1 ||
		second.MatchedTags != 1 {
		t.Fatalf("second result = %+v", second)
	}

	query := fullQuery()
	position := second.Position()
	query.After = &position
	if _, err := reader.Page(context.Background(), query); err != nil {
		t.Fatalf("next page: %v", err)
	}
	arg = stub.searchArg
	if !arg.CursorAt.Valid || !arg.CursorAt.Time.Equal(second.Opening.FirstPublishedAt) ||
		arg.CursorMatchedTags.Int32 != 1 || arg.CursorDomain.String != "a.example" ||
		arg.CursorNumber.Int32 != 2 {
		t.Fatalf("cursor parameters = %+v", arg)
	}
}

func TestPageOfTheLastResultsHasNoMore(t *testing.T) {
	stub := &queryStub{searchRows: []sqlc.SearchOpeningsRow{
		searchRow("a.example", 0, 2, 0), searchRow("a.example", 0, 1, 0),
	}}
	limit := openingsspec.OpeningSearchPageSize(2)
	response, err := Reader{Queries: stub}.Page(context.Background(),
		openingsspec.OpeningSearchQuery{
			OpeningSearchFilters: openingsspec.OpeningSearchFilters{Limit: &limit},
		})
	if err != nil || len(response.Results) != 2 || response.HasMore {
		t.Fatalf("last page = %+v, %v", response, err)
	}
	if stub.searchArg.TagOids != nil || stub.searchArg.Keyword.Valid ||
		stub.searchArg.ExperienceYears.Valid || stub.searchArg.SalaryDisclosed {
		t.Fatalf("unfiltered parameters = %+v", stub.searchArg)
	}
}

func TestPageSignsEachOrgLogoOnce(t *testing.T) {
	stub := &queryStub{searchRows: []sqlc.SearchOpeningsRow{
		searchRow("a.example", 1, 4, 0), searchRow("b.example", 2, 3, 0),
		searchRow("a.example", 1, 2, 0), searchRow("c.example", 0, 1, 0),
	}}
	logos := &logoStub{}
	response, err := Reader{Queries: stub, Logos: logos}.Page(
		context.Background(), openingsspec.OpeningSearchQuery{})
	if err != nil || len(response.Results) != 4 || logos.calls != 2 {
		t.Fatalf("page = %+v, %v, %d signatures", response, err, logos.calls)
	}
	first, third := response.Results[0].Org, response.Results[2].Org
	if first.LogoURL == nil || third.LogoURL == nil || *first.LogoURL != *third.LogoURL ||
		response.Results[3].Org.LogoURL != nil {
		t.Fatalf("logo URLs = %+v", response.Results)
	}
}

func TestSuggestionsSignLogosAndKeepTheSortName(t *testing.T) {
	stub := &queryStub{suggestRows: []sqlc.SuggestOpeningOrgsRow{
		{Domain: "a.example", DisplayName: "Alpha", Country: "SG", SortName: "alpha",
			LogoObjectID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}},
		{Domain: "b.example", DisplayName: "Beta", Country: "IN", SortName: "beta"},
	}}
	logos := &logoStub{}
	response, err := Reader{Queries: stub, Logos: logos}.Suggestions(
		context.Background(), openingsspec.SuggestOpeningOrgsQuery{Query: "al"})
	if err != nil || len(response.Orgs) != 2 || logos.calls != 1 ||
		response.Orgs[0].Org.LogoURL == nil || response.Orgs[1].Org.LogoURL != nil ||
		response.Orgs[1].Org.Country != "IN" || response.Orgs[1].SortName != "beta" {
		t.Fatalf("suggestions = %+v, %v", response, err)
	}
	if stub.suggestArg.Query != "al" ||
		stub.suggestArg.MaxOrgs != openingsspec.MaxOpeningOrgSuggestions {
		t.Fatalf("suggestion parameters = %+v", stub.suggestArg)
	}
}

func TestEmptyResultsEncodeAsEmptyLists(t *testing.T) {
	reader := Reader{Queries: &queryStub{}}
	page, err := reader.Page(context.Background(), openingsspec.OpeningSearchQuery{})
	if err != nil {
		t.Fatal(err)
	}
	suggestions, err := reader.Suggestions(context.Background(),
		openingsspec.SuggestOpeningOrgsQuery{Query: "zz"})
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		value any
		want  string
	}{
		{page, `{"results":[],"has_more":false}`}, {suggestions, `{"orgs":[]}`},
	} {
		data, err := json.Marshal(check.value)
		if err != nil || string(data) != check.want {
			t.Fatalf("encoded = %s, %v; want %s", data, err, check.want)
		}
	}
}

func matchQuery(text string) openingsspec.OpeningSearchQuery {
	limit := openingsspec.OpeningSearchPageSize(2)
	ideal := hub.IdealJob(text)
	return openingsspec.OpeningSearchQuery{
		OpeningSearchFilters: openingsspec.OpeningSearchFilters{Limit: &limit},
		Sort:                 new(openingsspec.SortIdealJobMatch), IdealJobText: &ideal,
	}
}

func TestPagePassesTheTextAndTheRankOnlyUnderTheMatchSort(t *testing.T) {
	rows := []sqlc.SearchOpeningsRow{
		searchRow("a.example", 0, 3, 0), searchRow("a.example", 0, 2, 0),
		searchRow("a.example", 0, 1, 0),
	}
	rows[0].Rank, rows[1].Rank, rows[2].Rank = 0.6079271, 0.2431708, 0.1
	stub := &queryStub{searchRows: rows}
	reader := Reader{Queries: stub}
	const text = "Go backend engineer"
	first, err := reader.Page(context.Background(), matchQuery(text))
	if err != nil || !first.HasMore || first.Results[1].Rank != 0.2431708 {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	if stub.searchArg.IdealJobText != (pgtype.Text{String: text, Valid: true}) ||
		stub.searchArg.CursorRank.Valid {
		t.Fatalf("first page parameters = %+v", stub.searchArg)
	}
	query := matchQuery(text)
	after := first.Results[1].Position()
	query.After = &after
	if _, err := reader.Page(context.Background(), query); err != nil {
		t.Fatalf("next page: %v", err)
	}
	if stub.searchArg.CursorRank != (pgtype.Float4{Float32: 0.2431708, Valid: true}) {
		t.Fatalf("cursor parameters = %+v", stub.searchArg)
	}

	newest := matchQuery(text)
	newest.Sort = new(openingsspec.SortNewest)
	if _, err := reader.Page(context.Background(), newest); err != nil {
		t.Fatal(err)
	}
	if stub.searchArg.IdealJobText.Valid {
		t.Fatalf("newest search sent the text: %+v", stub.searchArg)
	}
}
