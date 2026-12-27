package federation

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"
)

func validEvent() DeliverEventRequest {
	return DeliverEventRequest{
		EventID:                  "f4847331-5a4f-4eae-a5f4-cc131b0cd270",
		Kind:                     "hub-application-projected",
		DestinationPrincipalType: directory.PrincipalHubUser,
		DestinationPrincipalDID:  "018f7e32-7b5a-7d31-8fd0-f7e2a852f144",
		AggregateType:            "org_application",
		AggregateID:              "018f7e32-7b5a-7d31-8fd0-f7e2a852f144",
		AggregateVersion:         3,
		Payload:                  json.RawMessage(`{"status":"applied"}`),
	}
}

func TestDeliverEventRequestValidation(t *testing.T) {
	t.Parallel()
	if fields := validEvent().Validate(); len(fields) != 0 {
		t.Fatalf("valid event rejected: %v", fields)
	}
	for _, test := range []struct {
		name   string
		change func(*DeliverEventRequest)
		fields []string
	}{
		{"event id", func(r *DeliverEventRequest) { r.EventID = "x" },
			[]string{"event_id"}},
		{"kind syntax", func(r *DeliverEventRequest) { r.Kind = "Hub_Event" },
			[]string{"kind"}},
		{"kind length", func(r *DeliverEventRequest) {
			r.Kind = EventKind("a" + strings.Repeat("b", 100))
		}, []string{"kind"}},
		{"principal type", func(r *DeliverEventRequest) {
			r.DestinationPrincipalType = "admin"
		}, []string{"destination_principal_type"}},
		{"principal did", func(r *DeliverEventRequest) {
			r.DestinationPrincipalDID = "f4847331-5a4f-4eae-a5f4-cc131b0cd270"
		}, []string{"destination_principal_did"}},
		{"missing destination", func(r *DeliverEventRequest) {
			r.DestinationPrincipalType = ""
			r.DestinationPrincipalDID = ""
		}, []string{"destination_principal_type"}},
		{"number destination below the first", func(r *DeliverEventRequest) {
			r.DestinationPrincipalType = ""
			r.DestinationPrincipalDID = ""
			r.DestinationCountryShardID = shardID(100)
		}, []string{"destination_country_shard_id"}},
		{"zero number destination beside a principal", func(r *DeliverEventRequest) {
			r.DestinationCountryShardID = shardID(0)
		}, []string{
			"destination_country_shard_id", "destination_principal_type",
			"destination_principal_did",
		}},
		{"zero number destination alone", func(r *DeliverEventRequest) {
			r.DestinationPrincipalType = ""
			r.DestinationPrincipalDID = ""
			r.DestinationCountryShardID = shardID(0)
		}, []string{"destination_country_shard_id"}},
		{"number destination with a principal", func(r *DeliverEventRequest) {
			r.DestinationCountryShardID = shardID(101)
		}, []string{"destination_principal_type", "destination_principal_did"}},
		{"aggregate type syntax", func(r *DeliverEventRequest) {
			r.AggregateType = "Org-Application"
		}, []string{"aggregate_type"}},
		{"aggregate type length", func(r *DeliverEventRequest) {
			r.AggregateType = AggregateType("a" + strings.Repeat("b", 100))
		}, []string{"aggregate_type"}},
		{"blank aggregate", func(r *DeliverEventRequest) { r.AggregateID = " " },
			[]string{"aggregate_id"}},
		{"long aggregate", func(r *DeliverEventRequest) {
			r.AggregateID = strings.Repeat("é", 201)
		}, []string{"aggregate_id"}},
		{"zero version", func(r *DeliverEventRequest) { r.AggregateVersion = 0 },
			[]string{"aggregate_version"}},
		{"negative version", func(r *DeliverEventRequest) {
			r.AggregateVersion = -1
		}, []string{"aggregate_version"}},
		{"array payload", func(r *DeliverEventRequest) {
			r.Payload = json.RawMessage(`[1]`)
		}, []string{"payload"}},
		{"missing payload", func(r *DeliverEventRequest) { r.Payload = nil },
			[]string{"payload"}},
		{"several", func(r *DeliverEventRequest) {
			r.EventID = ""
			r.AggregateVersion = 0
			r.Payload = nil
		}, []string{"event_id", "aggregate_version", "payload"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			request := validEvent()
			test.change(&request)
			if fields := request.Validate(); !slices.Equal(fields, test.fields) {
				t.Fatalf("fields = %v, want %v", fields, test.fields)
			}
		})
	}
}

func TestDeliverEventRequestAcceptsANumberDestination(t *testing.T) {
	t.Parallel()
	request := validEvent()
	request.DestinationPrincipalType = ""
	request.DestinationPrincipalDID = ""
	request.DestinationCountryShardID = shardID(101)
	if fields := request.Validate(); len(fields) != 0 {
		t.Fatalf("number destination rejected: %v", fields)
	}
	encoded, err := json.Marshal(request)
	if err != nil || strings.Contains(string(encoded), "destination_principal") {
		t.Fatalf("encoded = %s, %v", encoded, err)
	}
}

func TestDeliverEventRequestNormalizeKeepsValues(t *testing.T) {
	t.Parallel()
	request := validEvent()
	request.Normalize()
	if fields := request.Validate(); len(fields) != 0 ||
		string(request.Payload) != `{"status":"applied"}` {
		t.Fatalf("normalized event = %+v", request)
	}
}

func TestEventDeliveryOutcomes(t *testing.T) {
	t.Parallel()
	for _, outcome := range []EventDeliveryOutcome{
		EventApplied, EventSuperseded, EventDuplicate,
	} {
		if !IsEventDeliveryOutcome(outcome) {
			t.Fatalf("%q rejected", outcome)
		}
	}
	if IsEventDeliveryOutcome("delivered") {
		t.Fatal("unknown outcome accepted")
	}
}

func TestDeliverEventsRequestValidation(t *testing.T) {
	t.Parallel()
	batch := func(count int) DeliverEventsRequest {
		request := DeliverEventsRequest{}
		for range count {
			request.Events = append(request.Events, validEvent())
		}
		return request
	}
	if fields := batch(MaxDeliverEvents).Validate(); len(fields) != 0 {
		t.Fatalf("full batch rejected: %v", fields)
	}
	for _, count := range []int{0, MaxDeliverEvents + 1} {
		if fields := batch(count).Validate(); !slices.Equal(fields, []string{"events"}) {
			t.Fatalf("%d events: fields = %v", count, fields)
		}
	}
	request := batch(3)
	request.Events[2].AggregateVersion = 0
	request.Events[2].Kind = "Bad"
	if fields := request.Validate(); !slices.Equal(fields,
		[]string{"events[2].kind", "events[2].aggregate_version"}) {
		t.Fatalf("fields = %v", fields)
	}
	request.Normalize()
}

func TestEventDeliveryResultEncodesOneAnswer(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		result EventDeliveryResult
		want   string
	}{
		{
			EventDeliveryResult{EventID: "e", Outcome: EventApplied},
			`{"event_id":"e","outcome":"applied"}`,
		},
		{
			EventDeliveryResult{EventID: "e", Problem: &problem.Details{
				Type: "t", Title: "T", Status: 409,
			}},
			`{"event_id":"e","problem":{"type":"t","title":"T","status":409}}`,
		},
	} {
		encoded, err := json.Marshal(test.result)
		if err != nil || string(encoded) != test.want {
			t.Fatalf("encoded = %s, %v, want %s", encoded, err, test.want)
		}
	}
}

func shardID(value int32) *directory.CountryShardID {
	id := directory.CountryShardID(value)
	return &id
}

// A zero destination_country_shard_id on the wire is present and invalid, not
// an absent field, so a request that also names a principal is not accepted as
// the principal form.
func TestDeliverEventRequestDecodesAZeroNumberAsInvalid(t *testing.T) {
	t.Parallel()
	request := validEvent()
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var decoded DeliverEventRequest
	body := strings.Replace(
		string(encoded), `{`, `{"destination_country_shard_id":0,`, 1,
	)
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatal(err)
	}
	if fields := decoded.Validate(); len(fields) == 0 ||
		fields[0] != "destination_country_shard_id" {
		t.Fatalf("fields = %v, want the number flagged", fields)
	}
}
