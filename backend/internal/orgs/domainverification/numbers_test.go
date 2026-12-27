package domainverification

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/dnsverify"
)

// numberedQueries holds two due domains for each number, and records which
// numbers each job wrote.
type numberedQueries struct {
	Queries
	checked, released []int32
	// failing is the number whose writes fail.
	failing int32
}

func (q *numberedQueries) ListDueOrgDomainShards(
	context.Context,
) ([]int32, error) {
	return []int32{1, 2}, nil
}

func (q *numberedQueries) ListDueOrgDomains(
	_ context.Context, number int32,
) ([]sqlc.ListDueOrgDomainsRow, error) {
	row := sqlc.ListDueOrgDomainsRow{
		OrgDid: pgtype.UUID{Valid: true}, Domain: "example.com",
		DomainState:      sqlc.VetchiumOrgDomainStateVerified,
		LastConclusiveAt: dbvalue.Timestamp(testNow.Add(-time.Hour)),
		CountryShardID:   number,
	}
	return []sqlc.ListDueOrgDomainsRow{row, row}, nil
}

func (q *numberedQueries) ListOrgDomainsPastGraceShards(
	context.Context, pgtype.Timestamptz,
) ([]int32, error) {
	return []int32{1, 2}, nil
}

func (q *numberedQueries) ListOrgDomainsPastGrace(
	_ context.Context, arg sqlc.ListOrgDomainsPastGraceParams,
) ([]sqlc.ListOrgDomainsPastGraceRow, error) {
	row := sqlc.ListOrgDomainsPastGraceRow{
		OrgDid: pgtype.UUID{Valid: true}, Domain: "example.com",
		CountryShardID: arg.CountryShardID,
	}
	return []sqlc.ListOrgDomainsPastGraceRow{row, row}, nil
}

func (q *numberedQueries) ListPendingOrgDomainCommandShards(
	context.Context,
) ([]int32, error) {
	return nil, nil
}

func (q *numberedQueries) RecordOrgDomainPresent(
	context.Context, sqlc.RecordOrgDomainPresentParams,
) (bool, error) {
	return true, nil
}

func (q *numberedQueries) BeginOrgDomainRelease(
	context.Context, sqlc.BeginOrgDomainReleaseParams,
) (bool, error) {
	return true, nil
}

func TestANumberWhoseDomainsFailDoesNotStopTheOthers(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		job  func(*Service, context.Context) error
		done func(*numberedQueries) *[]int32
	}{
		{"check due", (*Service).CheckDue,
			func(q *numberedQueries) *[]int32 { return &q.checked }},
		{"release expired", (*Service).ReleaseExpired,
			func(q *numberedQueries) *[]int32 { return &q.released }},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			queries := &numberedQueries{failing: 1}
			service := testService(
				&fakeQueries{}, fakeChecker{result: dnsverify.Present},
				fakeDirectory{},
			)
			service.queries = queries
			var attempts []int32
			refused := errors.New("refused")
			service.write = func(
				_ context.Context, number int32, work func(Queries) error,
			) error {
				attempts = append(attempts, number)
				if number == queries.failing {
					return refused
				}
				done := test.done(queries)
				*done = append(*done, number)
				return work(queries)
			}
			if err := test.job(service, context.Background()); !errors.Is(
				err, refused,
			) {
				t.Fatalf("err = %v, want the refusal", err)
			}
			if done := *test.done(queries); !slices.Equal(done, []int32{2, 2}) {
				t.Fatalf("handled numbers = %v, want both of number 2", done)
			}
			slices.Sort(attempts)
			if !slices.Equal(attempts, []int32{1, 1, 2, 2}) {
				t.Fatalf("attempts = %v, want each domain once", attempts)
			}
		})
	}
}
