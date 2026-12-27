package federation

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"
)

type EventKind string

func IsEventKind(value EventKind) bool {
	return len(value) <= 100 && commandKindPattern.MatchString(string(value))
}

type EventID string

func IsEventID(value EventID) bool {
	return directory.IsCommandID(directory.CommandID(value))
}

type AggregateType string

var aggregateTypePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

func IsAggregateType(value AggregateType) bool {
	return len(value) <= 100 && aggregateTypePattern.MatchString(string(value))
}

// IsAggregateID accepts 1 to 200 characters that are not all whitespace.
func IsAggregateID(value string) bool {
	length := utf8.RuneCountInString(value)
	return length >= 1 && length <= 200 && strings.TrimSpace(value) != ""
}

type DeliverEventRequest struct {
	EventID                  EventID                 `json:"event_id"`
	Kind                     EventKind               `json:"kind"`
	DestinationPrincipalType directory.PrincipalType `json:"destination_principal_type,omitempty"`
	DestinationPrincipalDID  directory.PrincipalDID  `json:"destination_principal_did,omitempty"`
	// DestinationCountryShardID addresses a country_shard instead of a
	// principal; it excludes the two principal fields. A pointer, so a zero is
	// present and invalid, as in the TypeScript validator.
	DestinationCountryShardID *directory.CountryShardID `json:"destination_country_shard_id,omitempty"`
	AggregateType             AggregateType             `json:"aggregate_type"`
	AggregateID               string                    `json:"aggregate_id"`
	AggregateVersion          int64                     `json:"aggregate_version"`
	Payload                   json.RawMessage           `json:"payload"`
}

func (r *DeliverEventRequest) Normalize() {}

func (r DeliverEventRequest) Validate() []string {
	fields := []string{}
	if !IsEventID(r.EventID) {
		fields = append(fields, "event_id")
	}
	if !IsEventKind(r.Kind) {
		fields = append(fields, "kind")
	}
	switch {
	case r.DestinationCountryShardID != nil:
		if !directory.IsCountryShardID(*r.DestinationCountryShardID) {
			fields = append(fields, "destination_country_shard_id")
		}
		if r.DestinationPrincipalType != "" {
			fields = append(fields, "destination_principal_type")
		}
		if r.DestinationPrincipalDID != "" {
			fields = append(fields, "destination_principal_did")
		}
	case !directory.IsPrincipalType(r.DestinationPrincipalType):
		fields = append(fields, "destination_principal_type")
	case !directory.IsPrincipal(
		r.DestinationPrincipalType, r.DestinationPrincipalDID,
	):
		fields = append(fields, "destination_principal_did")
	}
	if !IsAggregateType(r.AggregateType) {
		fields = append(fields, "aggregate_type")
	}
	if !IsAggregateID(r.AggregateID) {
		fields = append(fields, "aggregate_id")
	}
	if r.AggregateVersion < 1 {
		fields = append(fields, "aggregate_version")
	}
	if !IsJSONObject(r.Payload) {
		fields = append(fields, "payload")
	}
	return fields
}

type EventDeliveryOutcome string

const (
	EventApplied    EventDeliveryOutcome = "applied"
	EventSuperseded EventDeliveryOutcome = "superseded"
	EventDuplicate  EventDeliveryOutcome = "duplicate"
)

func IsEventDeliveryOutcome(value EventDeliveryOutcome) bool {
	switch value {
	case EventApplied, EventSuperseded, EventDuplicate:
		return true
	default:
		return false
	}
}

// MaxDeliverEvents is the most events one delivery carries.
const MaxDeliverEvents = 100

// DeliverEventsRequest carries events of one source tenant.
type DeliverEventsRequest struct {
	Events []DeliverEventRequest `json:"events"`
}

func (r *DeliverEventsRequest) Normalize() {}

// Validate names a field of an event as events[i].field.
func (r DeliverEventsRequest) Validate() []string {
	if len(r.Events) < 1 || len(r.Events) > MaxDeliverEvents {
		return []string{"events"}
	}
	fields := []string{}
	for i, event := range r.Events {
		for _, field := range event.Validate() {
			fields = append(fields, fmt.Sprintf("events[%d].%s", i, field))
		}
	}
	return fields
}

// EventDeliveryResult is a receipt's outcome or the problem that refused the
// event; exactly one is set.
type EventDeliveryResult struct {
	EventID EventID              `json:"event_id"`
	Outcome EventDeliveryOutcome `json:"outcome,omitempty"`
	Problem *problem.Details     `json:"problem,omitempty"`
}

// DeliverEventsResponse holds one result for each request event, in request
// order.
type DeliverEventsResponse struct {
	Results []EventDeliveryResult `json:"results"`
}
