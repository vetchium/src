package mesh

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"
	federationproblem "github.com/vetchium/src/typespec/problem/federation"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/apiserver"
	"backend/internal/federation/events"
	"backend/internal/meshapi"
	"backend/internal/meshidentity"
)

// maxRoutingCalls bounds the concurrent coordinator and peer calls of one
// relayed batch.
const maxRoutingCalls = 8

// RelayDeliverEvents routes a batch of outbox events from this tenant's
// workers to the tenants that hold their destination numbers. It resolves each
// distinct destination principal once, takes each number's tenant from the copy
// of the country_shard table, receives the events this tenant homes in process,
// and sends each other tenant's events in one peer call; the answer holds one
// result for each event.
//
//vetchium:multiple-commits each event is received in a transaction of its own, so one refused event never fails the batch
func RelayDeliverEvents(s *meshapi.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !authenticateRelay(s.Runtime, w, r, s.Credential) {
			return
		}
		var request federationspec.RelayEventsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		results := routeEvents(r.Context(), s, request.Events)
		repeatMisdirected(r.Context(), s, request.Events, results)
		writeEventResults(s, w, r, results)
	}
}

// repeatMisdirected loads the table once and routes again the events that a
// destination refused as misdirected, because the copy was behind.
//
//vetchium:multiple-commits a misdirected event records nothing, and its repeat has its own receipt
func repeatMisdirected(
	ctx context.Context, s *meshapi.Server,
	requests []federationspec.RelayEventRequest,
	results []federationspec.EventDeliveryResult,
) {
	var at []int
	var again []federationspec.RelayEventRequest
	for i, result := range results {
		if result.Problem != nil && result.Problem.Type ==
			federationproblem.DestinationMisdirectedError.Type {
			at = append(at, i)
			again = append(again, requests[i])
		}
	}
	if len(again) == 0 {
		return
	}
	if err := s.Shards.Refresh(ctx); err != nil {
		s.WarnContext(ctx, "country_shards not refreshed",
			"event", "federation_event_unrouted", "error", err)
		return
	}
	for i, result := range routeEvents(ctx, s, again) {
		results[at[i]] = result
	}
}

// PeerDeliverEvents records and applies the events another tenant sent,
// attributing them to the tenant its client certificate names.
//
//vetchium:multiple-commits each event is received in a transaction of its own, so one refused event never fails the batch
func PeerDeliverEvents(s *meshapi.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := meshidentity.TenantFromContext(r.Context())
		if !ok {
			s.AuthenticationProblem(r.Context(), w,
				coordinatorproblem.MeshPeerAuthenticationRequiredError,
				`MutualTLS realm="mesh-api"`)
			return
		}
		var request federationspec.DeliverEventsRequest
		if !apiserver.Decode(s, w, r, &request) {
			return
		}
		writeEventResults(s, w, r,
			receiveEvents(r.Context(), s, request.Events, string(caller)))
	}
}

type principalKey struct {
	principalType directoryspec.PrincipalType
	did           directoryspec.PrincipalDID
}

// destination is where an event goes: its number and the tenant that holds it.
type destination struct {
	number directoryspec.CountryShardID
	tenant directoryspec.TenantID
	found  bool
	err    error
}

// routeEvents answers each request; the events this tenant homes commit one
// transaction each.
//
//vetchium:multiple-commits each event is received in a transaction of its own
func routeEvents(
	ctx context.Context, s *meshapi.Server,
	requests []federationspec.RelayEventRequest,
) []federationspec.EventDeliveryResult {
	results := make([]federationspec.EventDeliveryResult, len(requests))
	var distinct []principalKey
	homes := map[principalKey]*destination{}
	for i, request := range requests {
		results[i].EventID = request.EventID
		if request.DestinationCountryShardID != nil {
			continue
		}
		key := principalKey{
			request.DestinationPrincipalType, request.DestinationPrincipalDID,
		}
		if homes[key] == nil {
			homes[key] = &destination{}
			distinct = append(distinct, key)
		}
	}
	events.ForEach(maxRoutingCalls, len(distinct), func(i int) {
		resolved, details, err := s.Directory.ResolvePrincipal(ctx,
			directoryspec.ResolvePrincipalRequest{
				PrincipalType: distinct[i].principalType,
				PrincipalDID:  distinct[i].did,
			})
		home := homes[distinct[i]]
		switch {
		case err != nil:
			home.err = err
		case details != nil &&
			details.Type == coordinatorproblem.DirectoryEntryNotFoundError.Type:
		case details != nil:
			home.err = errors.New(details.Type)
		default:
			home.number = resolved.CountryShardID
			home.tenant, home.found = resolved.HomeTenantID, true
		}
	})

	addressed := make([]federationspec.DeliverEventRequest, len(requests))
	var tenants []directoryspec.TenantID
	groups := map[directoryspec.TenantID][]int{}
	for i, request := range requests {
		var to *destination
		if number := request.DestinationCountryShardID; number != nil {
			to = &destination{number: *number}
			to.tenant, to.found = s.Shards.Tenant(*number)
			if !to.found {
				// The copy of the table is behind; the event is retried.
				to.err = fmt.Errorf("country_shard %d is not known", *number)
			}
		} else {
			to = homes[principalKey{
				request.DestinationPrincipalType, request.DestinationPrincipalDID,
			}]
		}
		switch {
		case to.err != nil:
			s.WarnContext(ctx, "federation event destination unresolved",
				"event", "federation_event_unrouted",
				"kind", request.Kind, "error", to.err)
			results[i].Problem = &federationproblem.EventUndeliveredError
		case !to.found:
			results[i].Problem = &federationproblem.DestinationNotFoundError
		default:
			addressed[i] = federationspec.DeliverEventRequest{
				EventEnvelope:             request.EventEnvelope,
				DestinationCountryShardID: to.number,
			}
			if _, seen := groups[to.tenant]; !seen {
				tenants = append(tenants, to.tenant)
			}
			groups[to.tenant] = append(groups[to.tenant], i)
		}
	}
	events.ForEach(maxRoutingCalls, len(tenants), func(g int) {
		indexes := groups[tenants[g]]
		batch := make([]federationspec.DeliverEventRequest, len(indexes))
		for i, index := range indexes {
			batch[i] = addressed[index]
		}
		if string(tenants[g]) == s.TenantID {
			for i, result := range receiveEvents(ctx, s, batch, s.TenantID) {
				results[indexes[i]] = result
			}
			return
		}
		deliveries, err := s.EventPeers.DeliverBatch(ctx, tenants[g], batch)
		if err == nil && len(deliveries) != len(batch) {
			err = errors.New("peer answered a different number of events")
		}
		for i, index := range indexes {
			if err != nil {
				s.WarnContext(ctx, "federation event peer delivery unconfirmed",
					"event", "federation_event_undelivered",
					"kind", requests[index].Kind, "tenant", tenants[g],
					"error", err)
				results[index].Problem = &federationproblem.EventUndeliveredError
				continue
			}
			if deliveries[i].Problem != nil {
				passed := peerEventProblem(*deliveries[i].Problem)
				results[index].Problem = &passed
				continue
			}
			results[index].Outcome = deliveries[i].Outcome
		}
	})
	return results
}

// receiveEvents applies the events in this tenant's database as sent by
// sourceTenantID, and answers each.
//
//vetchium:multiple-commits each event is received in a transaction of its own
func receiveEvents(
	ctx context.Context, s *meshapi.Server,
	requests []federationspec.DeliverEventRequest, sourceTenantID string,
) []federationspec.EventDeliveryResult {
	results := make([]federationspec.EventDeliveryResult, len(requests))
	received := make([]events.Event, 0, len(requests))
	// at maps each parsed event to its request.
	at := make([]int, 0, len(requests))
	for i, request := range requests {
		results[i].EventID = request.EventID
		event, err := events.FromWire(request, sourceTenantID)
		if err != nil {
			s.ErrorContext(ctx, "parse validated federation event",
				"event", "federation_event_receive_failed", "error", err)
			results[i].Problem = &problem.InternalServerError
			continue
		}
		received = append(received, event)
		at = append(at, i)
	}
	for i, answer := range s.Events.ReceiveBatch(ctx, received) {
		result := &results[at[i]]
		request := requests[at[i]]
		switch err := answer.Err; {
		case err == nil:
			result.Outcome = answer.Outcome
		case errors.Is(err, events.ErrEventConflict):
			result.Problem = &federationproblem.EventConflictError
		case errors.Is(err, events.ErrMisdirected):
			result.Problem = &federationproblem.DestinationMisdirectedError
		case errors.Is(err, events.ErrOriginMismatch):
			s.WarnContext(ctx, "federation event origin refused",
				"event", "federation_event_origin_mismatch",
				"kind", request.Kind, "sourceTenant", sourceTenantID)
			result.Problem = &federationproblem.EventOriginMismatchError
		case errors.Is(err, events.ErrUnsupportedKind),
			errors.Is(err, events.ErrWrongDestinationForm):
			invalid := problem.ValidationFailedError
			invalid.Fields = []string{"kind"}
			result.Problem = &invalid
		default:
			s.ErrorContext(ctx, "receive federation event",
				"event", "federation_event_receive_failed",
				"kind", request.Kind, "error", err)
			result.Problem = &problem.InternalServerError
		}
	}
	return results
}

func writeEventResults(
	s *meshapi.Server, w http.ResponseWriter, r *http.Request,
	results []federationspec.EventDeliveryResult,
) {
	w.Header().Set("Cache-Control", "no-store")
	s.JSON(r.Context(), w, http.StatusOK,
		federationspec.DeliverEventsResponse{Results: results})
}

// peerEventProblem passes on only the problems the relay contract declares;
// anything else from a peer leaves delivery unconfirmed.
func peerEventProblem(details problem.Details) problem.Details {
	for _, known := range []problem.Details{
		federationproblem.EventConflictError,
		federationproblem.EventOriginMismatchError,
		federationproblem.DestinationMisdirectedError,
	} {
		if details.Type == known.Type {
			return known
		}
	}
	if details.Type == problem.ValidationFailedError.Type {
		passed := problem.ValidationFailedError
		passed.Fields = details.Fields
		return passed
	}
	return federationproblem.EventUndeliveredError
}
