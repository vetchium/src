// Package eventkinds lists every outbox event kind with its receiver
// handler. mesh-api and workers both build their registry here, so an event
// applies the same way at a peer and in process. Register a new kind here.
package eventkinds

import (
	"backend/internal/agencycontacts"
	"backend/internal/engagements"
	"backend/internal/federation/events"
	"backend/internal/hubaccounts"
	"backend/internal/hubapplications"
	"backend/internal/hubfollows"
	"backend/internal/hubquotes"
	"backend/internal/hubrepeats"
	"backend/internal/hubreplies"
)

func Registry() *events.Registry {
	registry := events.NewRegistry()
	hubapplications.Register(registry)
	engagements.RegisterEvents(registry)
	agencycontacts.RegisterEvents(registry)
	hubreplies.RegisterEvents(registry)
	hubquotes.RegisterEvents(registry)
	hubrepeats.RegisterEvents(registry)
	hubfollows.RegisterEvents(registry)
	hubaccounts.RegisterEvents(registry)
	return registry
}
