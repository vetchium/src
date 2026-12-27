package events

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"time"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/federation/meshwire"
)

// Delivery is the definite answer for one event: a receipt's outcome, or a
// problem that records nothing and that redelivery may or may not change.
type Delivery struct {
	Outcome federationspec.EventDeliveryOutcome
	Problem *problem.Details
}

// Relay sends events to the tenant-local mesh relay. An error means delivery
// of every event is unconfirmed and each must be delivered again.
type Relay interface {
	// DeliverBatch answers each request event, in order.
	DeliverBatch(
		context.Context, []federationspec.RelayEventRequest,
	) ([]Delivery, error)
}

// RelayClient is the workers' Relay: it posts to mesh-api's tenant-local
// listener with the relay bearer credential.
type RelayClient struct {
	endpoint   string
	credential string
	timeout    time.Duration
}

func NewRelay(baseURL, credential string, timeout time.Duration) *RelayClient {
	return &RelayClient{
		endpoint:   meshwire.RelayURL(baseURL, "/mesh/events/deliver-batch"),
		credential: credential, timeout: timeout,
	}
}

// DeliverBatch returns one answer for each request, in order; a whole-request
// refusal or an unreadable answer is an error.
func (c *RelayClient) DeliverBatch(
	ctx context.Context, requests []federationspec.RelayEventRequest,
) ([]Delivery, error) {
	exchange, err := meshwire.Post(
		ctx, c.endpoint, c.credential, nil, c.timeout,
		federationspec.RelayEventsRequest{Events: requests},
	)
	if err != nil {
		return nil, err
	}
	ids := make([]federationspec.EventID, len(requests))
	for i, request := range requests {
		ids[i] = request.EventID
	}
	return deliveries(exchange, ids, "federation event relay")
}

// PeerClient is mesh-api's client for other tenants' peer listeners, which
// it reaches with this tenant's mesh client certificate.
type PeerClient struct {
	baseTLS  *tls.Config
	timeout  time.Duration
	endpoint func(directoryspec.TenantID) string
}

func NewPeer(baseTLS *tls.Config, timeout time.Duration) *PeerClient {
	return &PeerClient{
		baseTLS: baseTLS, timeout: timeout,
		endpoint: func(tenant directoryspec.TenantID) string {
			return meshwire.PeerURL(tenant, "/api/mesh/events/deliver-batch")
		},
	}
}

// DeliverBatch returns the peer's answer for each request, in order; anything
// else is an error that leaves every event unconfirmed.
func (c *PeerClient) DeliverBatch(
	ctx context.Context, tenant directoryspec.TenantID,
	requests []federationspec.DeliverEventRequest,
) ([]Delivery, error) {
	tlsConfig := meshwire.PeerTLS(c.baseTLS, tenant)
	if tlsConfig == nil {
		return nil, fmt.Errorf("%w: invalid peer configuration",
			meshwire.ErrNotSent)
	}
	exchange, err := meshwire.Post(
		ctx, c.endpoint(tenant), "", tlsConfig, c.timeout,
		federationspec.DeliverEventsRequest{Events: requests},
	)
	if err != nil {
		return nil, err
	}
	ids := make([]federationspec.EventID, len(requests))
	for i, request := range requests {
		ids[i] = request.EventID
	}
	answers, err := deliveries(exchange, ids, "peer")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", meshwire.ErrOutcomeUnknown, err)
	}
	return answers, nil
}

// deliveries reads a batch answer: one result for each request, in order,
// each holding exactly one of an outcome and a problem.
func deliveries(
	exchange meshwire.Exchange, ids []federationspec.EventID, from string,
) ([]Delivery, error) {
	var response federationspec.DeliverEventsResponse
	if exchange.Status != http.StatusOK || !exchange.JSON(&response) {
		if details, ok := exchange.Problem(); ok {
			return nil, fmt.Errorf("%s %s", from, details.Type)
		}
		return nil, fmt.Errorf("%s status %d", from, exchange.Status)
	}
	if len(response.Results) != len(ids) {
		return nil, fmt.Errorf("%s answered %d of %d events", from,
			len(response.Results), len(ids))
	}
	answers := make([]Delivery, len(ids))
	for i, result := range response.Results {
		hasOutcome := result.Outcome != ""
		if result.EventID != ids[i] ||
			hasOutcome == (result.Problem != nil) ||
			(hasOutcome && !federationspec.IsEventDeliveryOutcome(result.Outcome)) {
			return nil, fmt.Errorf("%s answered event %d unreadably", from, i)
		}
		answers[i] = Delivery{Outcome: result.Outcome, Problem: result.Problem}
	}
	return answers, nil
}
