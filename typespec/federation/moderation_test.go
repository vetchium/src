package federation

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/vetchium/src/typespec/common"
	hubmoderation "github.com/vetchium/src/typespec/hub/moderation"
)

func TestHubReportSubmitPayloadValidate(t *testing.T) {
	payload := HubReportSubmitPayload{
		Target:     hubmoderation.ReportTarget{Type: "org"},
		ReasonCode: common.ReasonAuthorityOrder,
	}
	want := []string{
		"target.domain", "reason_code", "reporter_hub_user_did",
		"reporter_handle",
	}
	if fields := payload.Validate(); !slices.Equal(fields, want) {
		t.Errorf("Validate() = %v, want %v", fields, want)
	}
}

func TestModeratedEventsRefuseAnAbsentFlag(t *testing.T) {
	var reply HubReplyModeratedPayload
	if err := json.Unmarshal([]byte(`{}`), &reply); err == nil {
		t.Error("accepted a reply event without hidden")
	}
	var account HubAccountModeratedPayload
	if err := json.Unmarshal([]byte(`{}`), &account); err == nil {
		t.Error("accepted an account event without suspended")
	}
	if err := json.Unmarshal([]byte(`{"hidden":false}`), &reply); err != nil ||
		reply.Hidden {
		t.Errorf("hidden false: %v, %v", reply.Hidden, err)
	}
	if err := json.Unmarshal([]byte(`{"suspended":true}`), &account); err != nil ||
		!account.Suspended {
		t.Errorf("suspended true: %v, %v", account.Suspended, err)
	}
}
