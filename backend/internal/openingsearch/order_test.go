package openingsearch

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/orgs"
)

func position(
	rank float32, matched int32, at time.Time, domain string, number int32,
) openingsspec.OpeningSearchPosition {
	return openingsspec.OpeningSearchPosition{
		Rank: rank, MatchedTags: matched, FirstPublishedAt: at,
		Domain: orgs.OrgDomain(domain), OpeningNumber: openingsspec.OpeningNumber(number),
	}
}

// The domains order differently under a language collation, which skips the
// hyphen at first; the search compares their bytes, as COLLATE "C" does.
func TestPositionsOrderAsTheQuery(t *testing.T) {
	at := time.Date(2026, 10, 1, 1, 0, 0, 123456000, time.UTC)
	later := at.Add(time.Microsecond)
	nextRank := math.Nextafter32(0.5, 1)
	want := []openingsspec.OpeningSearchPosition{
		position(nextRank, 0, at, "z.example.com", 1),
		position(0.5, 2, at, "z.example.com", 1),
		position(0.5, 1, later, "z.example.com", 1),
		position(0.5, 1, at, "a-c.example.com", 1),
		position(0.5, 1, at, "a.example.com", 1),
		position(0.5, 1, at, "ab.example.com", 7),
		position(0.5, 1, at, "ab.example.com", 3),
	}
	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, openingsspec.OpeningSearchPosition.Compare)
	if !slices.Equal(got, want) {
		t.Fatalf("order = %+v", got)
	}
	if want[0].Compare(want[0]) != 0 {
		t.Fatal("a position differs from itself")
	}
}

// A rank and a time cross PostgreSQL, JSON, and Go without rounding, or pages
// would skip or repeat Openings.
func TestPositionSurvivesJSONExactly(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for range 100_000 {
		rank := math.Float32frombits(random.Uint32() >> 1)
		if math.IsNaN(float64(rank)) || math.IsInf(float64(rank), 0) {
			continue
		}
		want := position(rank, random.Int32N(6),
			time.UnixMicro(random.Int64N(4_000_000_000_000_000)).UTC(),
			"a.example.com", 1+random.Int32N(math.MaxInt32-1))
		data, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		var got openingsspec.OpeningSearchPosition
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		if math.Float32bits(got.Rank) != math.Float32bits(rank) ||
			!got.FirstPublishedAt.Equal(want.FirstPublishedAt) || got.Compare(want) != 0 {
			t.Fatalf("%s decoded as %+v, want %+v", data, got, want)
		}
	}
}
