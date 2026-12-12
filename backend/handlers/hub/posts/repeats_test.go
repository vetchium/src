package posts

import (
	"testing"

	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"
)

func problemType(t *testing.T, body problem.Body) string {
	t.Helper()
	details, ok := body.(problem.Details)
	if !ok {
		t.Fatalf("problem body is %T", body)
	}
	return details.Type
}

func TestTargetRefusalNamesTheOperationsOwnProblem(t *testing.T) {
	t.Parallel()
	if got := problemType(t, targetRefusal(false)); got != hubproblem.HubPostQuoteRefusedError.Type {
		t.Fatalf("quote refusal = %s", got)
	}
	if got := problemType(t, targetRefusal(true)); got != hubproblem.HubPostRepeatRefusedError.Type {
		t.Fatalf("repeat refusal = %s", got)
	}
}

func TestRemoteTargetProblemMapsABlockPerOperation(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		details problem.Details
		repeat  bool
		want    problem.Details
	}{
		{"quote block", hubproblem.HubPostQuoteRefusedError, false, hubproblem.HubPostQuoteRefusedError},
		{"repeat block", hubproblem.HubPostQuoteRefusedError, true, hubproblem.HubPostRepeatRefusedError},
		{"quote not found", hubproblem.HubPostNotFoundError, false, hubproblem.HubPostNotFoundError},
		{"repeat not found", hubproblem.HubPostNotFoundError, true, hubproblem.HubPostNotFoundError},
		{"quote other", hubproblem.HubPostLimitReachedError, false, hubproblem.HubPostUnavailableError},
		{"repeat other", hubproblem.HubPostLimitReachedError, true, hubproblem.HubPostUnavailableError},
	} {
		details := test.details
		if got := problemType(t, remoteTargetProblem(&details, test.repeat)); got != test.want.Type {
			t.Errorf("%s: %s, want %s", test.name, got, test.want.Type)
		}
	}
}
