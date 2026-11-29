package follows

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	federationspec "github.com/vetchium/src/typespec/federation"
	operationspec "github.com/vetchium/src/typespec/hub/operations"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/federation/commands"
	hubruntime "backend/internal/hub"
	"backend/internal/hubfollows"
)

func respond(t *testing.T, outcome commands.Outcome) *httptest.ResponseRecorder {
	t.Helper()
	s := &hubruntime.Server{
		Runtime: apiserver.New(nil, slog.New(slog.NewTextHandler(io.Discard, nil))),
	}
	request := httptest.NewRequest(http.MethodPost, "/api/hub/follows/follow", nil)
	response := httptest.NewRecorder()
	writeOutcome(s, response, request, outcome)
	return response
}

func failed(t *testing.T, details problem.Details) commands.Outcome {
	t.Helper()
	body, err := json.Marshal(details)
	if err != nil {
		t.Fatal(err)
	}
	return commands.Outcome{
		State:    commands.StateFailed,
		Response: commands.Response{Status: details.Status, Body: body},
	}
}

func TestOutcomesMapToTheContract(t *testing.T) {
	t.Parallel()
	validation := problem.ValidationFailedError
	validation.Fields = []string{"user"}
	for name, tc := range map[string]struct {
		outcome commands.Outcome
		status  int
		problem string
	}{
		"succeeded": {commands.Outcome{State: commands.StateSucceeded}, 204, ""},
		"refused": {failed(t, hubproblem.HubFollowRefusedError), 403,
			hubproblem.HubFollowRefusedError.Type},
		"blocked by you": {failed(t, hubproblem.HubFollowBlockedByYouError), 409,
			hubproblem.HubFollowBlockedByYouError.Type},
		"conflict": {failed(t, hubproblem.HubFollowConflictError), 409,
			hubproblem.HubFollowConflictError.Type},
		"limit": {failed(t, hubproblem.HubFollowLimitReachedError), 429,
			hubproblem.HubFollowLimitReachedError.Type},
		"validation": {failed(t, validation), 400, problem.ValidationFailedError.Type},
		"another problem is an unavailable region": {
			failed(t, hubproblem.HubPostNotFoundError), 503,
			hubproblem.HubFollowUnavailableError.Type},
		"not sent": {commands.Outcome{State: commands.StateUnavailable}, 503,
			hubproblem.HubFollowUnavailableError.Type},
	} {
		response := respond(t, tc.outcome)
		if response.Code != tc.status {
			t.Errorf("%s: status %d, want %d (%s)", name, response.Code,
				tc.status, response.Body.String())
			continue
		}
		if tc.problem == "" {
			continue
		}
		var body problem.Details
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil ||
			body.Type != tc.problem {
			t.Errorf("%s: problem %q (%v), want %q", name, body.Type, err, tc.problem)
		}
	}
}

func succeeded(t *testing.T, result federationspec.HubFollowSetResult) commands.Outcome {
	t.Helper()
	body, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	return commands.Outcome{
		State:    commands.StateSucceeded,
		Response: commands.Response{Status: 200, Body: body},
	}
}

func TestAStaleFollowRetriesWithAFreshKeyThenAnswersAConflict(t *testing.T) {
	t.Parallel()
	posts := []federationspec.HubFollowBackfillPost{}
	stale := succeeded(t, federationspec.HubFollowSetResult{
		Following: false, Posts: posts, FollowerSeq: 4,
	})
	accepted := succeeded(t, federationspec.HubFollowSetResult{
		Following: true, Posts: posts, FollowerSeq: 5,
	})
	if !isStale(stale) || isStale(accepted) ||
		isStale(commands.Outcome{State: commands.StateSucceeded}) {
		t.Fatal("isStale must hold only for a succeeded result that is not following")
	}

	key := common.IdempotencyKey("0123456789abcdef0123456789abcdef")
	seen := map[common.IdempotencyKey]bool{}
	attempt := 0
	outcome, err := sendWithRetry(func() (commands.Outcome, error) {
		attempt++
		seen[attemptKey(key, attempt)] = true
		if attempt < 2 {
			return stale, nil
		}
		return accepted, nil
	})
	if err != nil || attempt != 2 || isStale(outcome) || len(seen) != 2 {
		t.Fatalf("attempts = %d, keys = %d, outcome = %+v, err = %v",
			attempt, len(seen), outcome, err)
	}
	for number := 1; number <= hubfollows.MaxFollowConflictRetries; number++ {
		if !common.IsIdempotencyKey(attemptKey(key, number)) {
			t.Errorf("attempt %d key %q is not a valid key", number, attemptKey(key, number))
		}
	}
	if attemptKey(key, 1) != key || attemptKey(key, 2) == attemptKey(key, 3) {
		t.Error("the first attempt keeps the key; later attempts differ")
	}

	// A copy that never catches up ends in the conflict problem.
	attempt = 0
	outcome, err = sendWithRetry(func() (commands.Outcome, error) {
		attempt++
		return stale, nil
	})
	if err != nil || attempt != hubfollows.MaxFollowConflictRetries {
		t.Fatalf("attempts = %d, err = %v", attempt, err)
	}
	response := respond(t, outcome)
	var body problem.Details
	if response.Code != http.StatusConflict ||
		json.Unmarshal(response.Body.Bytes(), &body) != nil ||
		body.Type != hubproblem.HubFollowConflictError.Type {
		t.Fatalf("answer = %d %s", response.Code, response.Body.String())
	}
}

func TestAPendingFollowAnswers202WithTheOperation(t *testing.T) {
	t.Parallel()
	operation := pgtype.UUID{Bytes: [16]byte{15: 7}, Valid: true}
	response := respond(t, commands.Outcome{
		State: commands.StatePending, OperationID: operation,
	})
	var body operationspec.PendingOperation
	if response.Code != http.StatusAccepted ||
		json.Unmarshal(response.Body.Bytes(), &body) != nil || body.OperationID == "" {
		t.Fatalf("pending = %d %s", response.Code, response.Body.String())
	}
}

func TestSendRepeatsAConflictOnlyUpToTheLimit(t *testing.T) {
	t.Parallel()
	conflict := failed(t, hubproblem.HubFollowConflictError)
	attempts := 0
	outcome, err := sendWithRetry(func() (commands.Outcome, error) {
		attempts++
		return conflict, nil
	})
	if err != nil || outcome.State != commands.StateFailed ||
		attempts != hubfollows.MaxFollowConflictRetries {
		t.Fatalf("attempts = %d, outcome = %+v, err = %v", attempts, outcome, err)
	}

	attempts = 0
	outcome, err = sendWithRetry(func() (commands.Outcome, error) {
		attempts++
		if attempts < 2 {
			return conflict, nil
		}
		return commands.Outcome{State: commands.StateSucceeded}, nil
	})
	if err != nil || outcome.State != commands.StateSucceeded || attempts != 2 {
		t.Fatalf("attempts = %d, outcome = %+v, err = %v", attempts, outcome, err)
	}

	for name, first := range map[string]commands.Outcome{
		"refused": failed(t, hubproblem.HubFollowRefusedError),
		"limit":   failed(t, hubproblem.HubFollowLimitReachedError),
		"pending": {State: commands.StatePending},
	} {
		attempts = 0
		if _, err := sendWithRetry(func() (commands.Outcome, error) {
			attempts++
			return first, nil
		}); err != nil || attempts != 1 {
			t.Errorf("%s was sent %d times (%v)", name, attempts, err)
		}
	}
}

type countingQueries struct {
	sqlc.Querier
	following int32
}

func (q countingQueries) CountHubFollowing(context.Context, pgtype.UUID) (int32, error) {
	return q.following, nil
}

func TestTheLimitProblemNamesTheLimitReached(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		following int32
		want      hubproblem.HubFollowLimit
	}{
		"5,000 followed":       {hubfollows.MaxFollowing, hubproblem.HubFollowLimitFollowing},
		"above the cap":        {hubfollows.MaxFollowing + 1, hubproblem.HubFollowLimitFollowing},
		"200 follows in a day": {hubfollows.MaxFollowing - 1, hubproblem.HubFollowLimitDaily},
		"none followed":        {0, hubproblem.HubFollowLimitDaily},
	} {
		s := &hubruntime.Server{Queries: countingQueries{following: tc.following}}
		got := limitProblem(context.Background(), s, pgtype.UUID{})
		details, ok := got.(hubproblem.HubFollowLimitReachedDetails)
		if !ok || details.Limit != tc.want ||
			details.Type != hubproblem.HubFollowLimitReachedError.Type ||
			details.Status != http.StatusTooManyRequests {
			t.Errorf("%s: %+v, want limit %s", name, got, tc.want)
		}
	}
}
