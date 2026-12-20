package workers

import (
	"context"
	"fmt"
)

func (w *Worker) deliverFederationEvents(ctx context.Context) error {
	if _, err := w.federationEvents.Deliver(ctx); err != nil {
		return fmt.Errorf("deliver federation events: %w", err)
	}
	return nil
}
