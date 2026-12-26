package workers

import (
	"context"
	"errors"
	"slices"
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/directoryclient"
)

// testShard is the country_shard that the fake queries report as due.
const testShard int32 = 2

// directWrite runs work on a fake, without a transaction.
func directWrite[Q any](queries Q) shardWrite[Q] {
	return func(_ context.Context, _ int32, work func(Q) error) error {
		return work(queries)
	}
}

func TestEachCountryShardTakesTurnsAndSkipsAFailingNumber(t *testing.T) {
	t.Parallel()
	broken := errors.New("broken")
	calls := map[int32]int{}
	err := eachCountryShard(context.Background(), []int32{1, 2, 3}, 100,
		func(number int32) (bool, error) {
			calls[number]++
			if number == 2 {
				return true, broken
			}
			return calls[number] < 3, nil
		})
	if !errors.Is(err, broken) {
		t.Fatalf("error = %v, want %v", err, broken)
	}
	if calls[1] != 3 || calls[2] != 1 || calls[3] != 3 {
		t.Fatalf("calls = %v", calls)
	}
}

func TestEachCountryShardBoundsARunButReachesEveryNumber(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name  string
		limit int
		want  int
	}{
		{"bounded", 5, 5},
		{"fewer batches than numbers", 1, 3},
	} {
		var seen []int32
		if err := eachCountryShard(context.Background(), []int32{1, 2, 3},
			test.limit, func(number int32) (bool, error) {
				seen = append(seen, number)
				return true, nil
			}); err != nil {
			t.Fatal(err)
		}
		first := slices.Clone(seen[:3])
		slices.Sort(first)
		if len(seen) != test.want || !slices.Equal(first, []int32{1, 2, 3}) {
			t.Fatalf("%s: batches = %v", test.name, seen)
		}
	}
}

// aliasReleaseDirectoryStubAny answers every alias command with one status.
type aliasReleaseDirectoryStubAny struct{ status int }

func (s *aliasReleaseDirectoryStubAny) SetHubAlias(
	context.Context, directoryspec.SetHubAliasRequest,
) (directoryclient.Outcome, error) {
	return directoryclient.Outcome{Status: s.status}, nil
}
