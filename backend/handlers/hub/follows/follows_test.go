package follows

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	operationspec "github.com/vetchium/src/typespec/hub/operations"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/apiserver"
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
