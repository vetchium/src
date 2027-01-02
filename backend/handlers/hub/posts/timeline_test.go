package posts

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/countryshards"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
	"backend/internal/postsclient"
)

const (
	timelineViewerDID = "0194f3a0-0000-7000-8000-0000000000a1"
	timelineSgpDID    = "0194f3a0-0000-7000-8000-0000000000b1"
	timelineDeuDID    = "0194f3a0-0000-7000-8000-0000000000b2"
	timelineDownDID   = "0194f3a0-0000-7000-8000-0000000000b3"
)

func timelineID(prefix string) string {
	return prefix + strings.Repeat("0", 40-len(prefix))
}

// timelineQueries answers only what a Timeline page reads.
type timelineQueries struct {
	sqlc.Querier
}

func (timelineQueries) GetHubProfileViewer(context.Context, pgtype.UUID) (string, error) {
	return "viewer-handle", nil
}

func (timelineQueries) HubBlockedByHandles(
	context.Context, sqlc.HubBlockedByHandlesParams,
) ([]string, error) {
	return []string{"deu-author"}, nil
}

func (timelineQueries) ListHubLiveRepeatTargets(
	context.Context, sqlc.ListHubLiveRepeatTargetsParams,
) ([]string, error) {
	return nil, nil
}

// testNumbers is the number that stands for the accounts of each tenant.
var testNumbers = map[string]int32{"sgp": 101, "deu": 102, "ind1": 104}

// shardDirectory is a directory whose list of numbers a test can change.
type shardDirectory struct {
	shards []directoryspec.CountryShard
}

func (d *shardDirectory) ListCountryShards(
	context.Context, directoryspec.ListCountryShardsRequest,
) (directoryspec.ListCountryShardsResponse, *problem.Details, error) {
	return directoryspec.ListCountryShardsResponse{CountryShards: d.shards},
		nil, nil
}

func (d *shardDirectory) put(number int32, tenant string, version int64) {
	d.shards = append(d.shards, directoryspec.CountryShard{
		CountryShardID: directoryspec.CountryShardID(number), DataCountry: "IN",
		TenantID: directoryspec.TenantID(tenant), Version: version,
	})
}

// loadedShards is a table of the tenant sgp that holds testNumbers.
func loadedShards(t *testing.T) (*countryshards.Table, *shardDirectory) {
	t.Helper()
	directory := &shardDirectory{}
	for tenant, number := range testNumbers {
		directory.put(number, tenant, 1)
	}
	table := countryshards.NewTable(directory, nil, "sgp")
	if err := table.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	return table, directory
}

func testShards(t *testing.T) *countryshards.Table {
	t.Helper()
	table, _ := loadedShards(t)
	return table
}

func timelineRow(did, handle, tenant, id string, at time.Time) sqlc.ListHubTimelineEntriesRow {
	parsed, err := dbvalue.ParseUUID(did)
	if err != nil {
		panic(err)
	}
	return sqlc.ListHubTimelineEntriesRow{
		AuthorHubUserDid: parsed, AuthorHandle: handle,
		AuthorCountryShardID: testNumbers[tenant],
		PostID:               id, EntryAt: dbvalue.Timestamp(at),
	}
}

// mesh stands in for the local mesh-api: it finds the posts in `live`,
// reports every other post as not found, and fails for the down author.
func mesh(t *testing.T, live map[string]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.MeshGetManyPostsRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode: %v", err)
		}
		results := make([]postsspec.MeshPostResult, len(request.Posts))
		for index, ref := range request.Posts {
			if string(ref.OwnerHubUserDID) == timelineDownDID {
				http.Error(w, "down", http.StatusServiceUnavailable)
				return
			}
			results[index] = postsspec.MeshPostResult{
				Status: postsspec.MeshPostNotFound, OwnerHubUserDID: ref.OwnerHubUserDID,
				PostID: ref.PostID,
			}
			if handle, ok := live[string(ref.PostID)]; ok {
				results[index].Status = postsspec.MeshPostFound
				results[index].Post = &postsspec.MeshPost{
					Post: postsspec.Post{
						PostID: ref.PostID, Kind: postsspec.KindPost, Body: "text",
						Owner: postsspec.PostOwner{Handle: hubspec.HubHandle(handle)},
					},
					OwnerHubUserDID: ref.OwnerHubUserDID,
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(postsspec.MeshGetManyPostsResponse{Results: results})
	}))
	t.Cleanup(server.Close)
	return server
}

func TestReadTimelinePostsKeepsOrderAndDropsRemovedAndUnavailable(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Microsecond)
	ids := []string{timelineID("a"), timelineID("b"), timelineID("c"), timelineID("d"), timelineID("e")}
	rows := []sqlc.ListHubTimelineEntriesRow{
		timelineRow(timelineSgpDID, "sgp-author", "sgp", ids[0], now),
		timelineRow(timelineDeuDID, "deu-author", "deu", ids[1], now.Add(-time.Second)),
		timelineRow(timelineDeuDID, "deu-author", "deu", ids[2], now.Add(-2*time.Second)), // removed
		timelineRow(timelineDownDID, "down-author", "ind1", ids[3], now.Add(-3*time.Second)),
		timelineRow(timelineSgpDID, "sgp-author", "sgp", ids[4], now.Add(-4*time.Second)),
	}
	server := mesh(t, map[string]string{
		ids[0]: "sgp-author", ids[1]: "deu-author", ids[4]: "sgp-author",
	})
	s := &hubruntime.Server{
		Queries: timelineQueries{},
		Posts:   postsclient.NewRelay(server.URL, "credential", 2*time.Second),
		Shards:  testShards(t),
	}
	viewer, err := dbvalue.ParseUUID(timelineViewerDID)
	if err != nil {
		t.Fatal(err)
	}

	posts, err := readTimelinePosts(context.Background(), s, viewer, rows)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, post := range posts {
		got = append(got, string(post.PostID))
		if blocked := post.Owner.Handle == "deu-author"; post.BlockedByOwner != blocked {
			t.Errorf("post %s blocked_by_owner = %v, want %v", post.PostID, post.BlockedByOwner, blocked)
		}
	}
	want := []string{ids[0], ids[1], ids[4]}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("posts = %v, want %v (entry order, without the removed and unavailable)", got, want)
	}

	empty, err := readTimelinePosts(context.Background(), s, viewer, nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty page = %v, %v", empty, err)
	}
}

func TestTimelineKeyBindsTheReaderAndTheLastEntryRead(t *testing.T) {
	t.Parallel()
	s := &hubruntime.Server{CredentialKey: [32]byte{7}}
	viewer := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	other := pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	at := time.Date(2026, 1, 2, 3, 4, 5, 678000000, time.UTC)
	last := timelineRow(timelineSgpDID, "author", "sgp", timelineID("v"), at)

	key, err := encodeTimelineKey(s, viewer, last)
	if err != nil {
		t.Fatal(err)
	}
	position, ok := decodeTimelineKey(s, viewer, key)
	if !ok || !position.At.Equal(at) || position.PostID != last.PostID {
		t.Fatalf("position = %+v, %v", position, ok)
	}
	if _, ok := decodeTimelineKey(s, other, key); ok {
		t.Fatal("another reader accepted the key")
	}
	if _, ok := decodeTimelineKey(s, viewer, key+"x"); ok {
		t.Fatal("a tampered key was accepted")
	}
	// A key of another list does not page the Timeline.
	foreign, err := signListKey(s, viewer, nil, "inner")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decodeTimelineKey(s, viewer, foreign); ok {
		t.Fatal("a key of another list was accepted")
	}
}

func TestTimelineRefsGroupByAuthorTenant(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := []sqlc.ListHubTimelineEntriesRow{
		timelineRow(timelineSgpDID, "a", "sgp", timelineID("a"), now),
		timelineRow(timelineDeuDID, "b", "deu", timelineID("b"), now),
		timelineRow(timelineSgpDID, "a", "sgp", timelineID("c"), now),
	}
	groups, unknown := groupQuoteRefs(timelineRefs(rows), testShards(t).Tenant)
	if len(groups) != 2 || len(groups["sgp"]) != 2 || len(groups["deu"]) != 1 ||
		len(unknown) != 0 {
		t.Fatalf("groups = %v, unknown = %v", groups, unknown)
	}
}

// A stored row keeps the number: it routes to the tenant that holds the number
// when it is read, and a number the table does not know goes to no tenant.
func TestTimelineRefsFollowANumberThatMoved(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rows := []sqlc.ListHubTimelineEntriesRow{
		timelineRow(timelineDeuDID, "b", "deu", timelineID("b"), now),
		timelineRow(timelineSgpDID, "a", "unlisted", timelineID("a"), now),
	}
	rows[1].AuthorCountryShardID = 150
	table, directory := loadedShards(t)
	groups, unknown := groupQuoteRefs(timelineRefs(rows), table.Tenant)
	if len(groups["deu"]) != 1 || len(unknown) != 1 {
		t.Fatalf("before the move: groups = %v, unknown = %v", groups, unknown)
	}

	directory.shards = nil
	directory.put(testNumbers["deu"], "usa1", 2)
	if err := table.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	groups, _ = groupQuoteRefs(timelineRefs(rows), table.Tenant)
	if len(groups["usa1"]) != 1 || len(groups["deu"]) != 0 {
		t.Fatalf("after the move: groups = %v", groups)
	}
}

// An owner the relay marks `unavailable` leaves out only its own posts, even
// when the same region group holds readable posts; the quote list reports it
// as partial (PST-RD-002, PST-QTE-012).
func TestReadQuotePostsKeepsReadablePostsBesideAnUnavailableOwner(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request postsspec.MeshGetManyPostsRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode: %v", err)
		}
		results := make([]postsspec.MeshPostResult, len(request.Posts))
		for index, ref := range request.Posts {
			results[index] = postsspec.MeshPostResult{
				Status: postsspec.MeshPostUnavailable, OwnerHubUserDID: ref.OwnerHubUserDID,
				PostID: ref.PostID,
			}
			if string(ref.OwnerHubUserDID) != timelineDownDID {
				results[index].Status = postsspec.MeshPostFound
				results[index].Post = &postsspec.MeshPost{
					Post: postsspec.Post{
						PostID: ref.PostID, Kind: postsspec.KindPost, Body: "text",
					},
					OwnerHubUserDID: ref.OwnerHubUserDID,
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(postsspec.MeshGetManyPostsResponse{Results: results})
	}))
	t.Cleanup(server.Close)
	s := &hubruntime.Server{
		Queries: timelineQueries{},
		Posts:   postsclient.NewRelay(server.URL, "credential", 2*time.Second),
		Shards:  testShards(t),
	}
	viewer, err := dbvalue.ParseUUID(timelineViewerDID)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	rows := []sqlc.ListHubTimelineEntriesRow{
		timelineRow(timelineSgpDID, "sgp-author", "sgp", timelineID("a"), now),
		timelineRow(timelineDownDID, "down-author", "sgp", timelineID("b"), now),
	}

	found, partial, err := readQuotePosts(context.Background(), s, viewer, timelineRefs(rows))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := found[postsspec.PostID(timelineID("a"))]; !ok || len(found) != 1 || !partial {
		t.Fatalf("found = %v, partial = %v", found, partial)
	}

	posts, err := readTimelinePosts(context.Background(), s, viewer, rows)
	if err != nil || len(posts) != 1 || string(posts[0].PostID) != timelineID("a") {
		t.Fatalf("timeline = %v, %v", posts, err)
	}
}

// hidingQueries reports the listed owners as muted or blocked by the viewer.
type hidingQueries struct {
	timelineQueries
	hidden []string
}

func (q hidingQueries) ListHubMutedOrBlockedAmong(
	_ context.Context, arg sqlc.ListHubMutedOrBlockedAmongParams,
) ([]pgtype.UUID, error) {
	found := []pgtype.UUID{}
	for _, did := range arg.Dids {
		for _, hidden := range q.hidden {
			if dbvalue.FormatUUID(did) == hidden {
				found = append(found, did)
			}
		}
	}
	return found, nil
}

func repeatRow(
	did, handle, tenant, id, repeater string, at time.Time,
) sqlc.ListHubTimelineEntriesRow {
	row := timelineRow(did, handle, tenant, id, at)
	row.RepeaterHubUserDid = pgtype.UUID{Bytes: [16]byte{9}, Valid: true}
	row.RepeaterHandle = dbvalue.Text(repeater)
	row.RepeaterCountryShardID = pgtype.Int4{Int32: testNumbers["sgp"], Valid: true}
	return row
}

// A repeat entry shows its original with repeated_by from the entry, in entry
// order; a repeat entry of a muted or blocked owner stays out, but a direct
// entry of that owner does not (PST-RPT-013).
func TestReadTimelinePostsShapesRepeatEntries(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Microsecond)
	ids := []string{timelineID("a"), timelineID("b"), timelineID("c"), timelineID("d")}
	rows := []sqlc.ListHubTimelineEntriesRow{
		timelineRow(timelineSgpDID, "sgp-author", "sgp", ids[0], now),
		repeatRow(timelineSgpDID, "sgp-author", "sgp", ids[1], "friend", now.Add(-time.Second)),
		repeatRow(timelineDeuDID, "deu-author", "deu", ids[2], "friend", now.Add(-2*time.Second)),
		timelineRow(timelineDeuDID, "deu-author", "deu", ids[3], now.Add(-3*time.Second)),
	}
	server := mesh(t, map[string]string{
		ids[0]: "sgp-author", ids[1]: "sgp-author", ids[2]: "deu-author", ids[3]: "deu-author",
	})
	s := &hubruntime.Server{
		Queries: hidingQueries{hidden: []string{timelineDeuDID}},
		Posts:   postsclient.NewRelay(server.URL, "credential", 2*time.Second),
		Shards:  testShards(t),
	}
	viewer, err := dbvalue.ParseUUID(timelineViewerDID)
	if err != nil {
		t.Fatal(err)
	}

	posts, err := readTimelinePosts(context.Background(), s, viewer, rows)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*postsspec.RepeatedBy{}
	order := []string{}
	for _, post := range posts {
		got[string(post.PostID)] = post.RepeatedBy
		order = append(order, string(post.PostID))
	}
	if want := []string{ids[0], ids[1], ids[3]}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	if got[ids[0]] != nil || got[ids[3]] != nil {
		t.Fatalf("a direct entry has repeated_by: %+v %+v", got[ids[0]], got[ids[3]])
	}
	by := got[ids[1]]
	if by == nil || by.Handle != "friend" || !by.RepeatedAt.Equal(now.Add(-time.Second)) {
		t.Fatalf("repeated_by = %+v", by)
	}
}
