package openingsearch

import (
	"errors"
	"sync"
	"time"

	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"
)

// PauseTime is how long no search asks a tenant that did not answer.
const PauseTime = 30 * time.Second

// Pauses holds, for every search of one process, the tenants that did not
// answer. It is safe for concurrent use; a nil Pauses never pauses.
type Pauses struct {
	now   func() time.Time
	mu    sync.Mutex
	until map[directory.TenantID]time.Time
}

// NewPauses uses now as its clock; nil means time.Now.
func NewPauses(now func() time.Time) *Pauses {
	if now == nil {
		now = time.Now
	}
	return &Pauses{now: now, until: map[directory.TenantID]time.Time{}}
}

func (p *Pauses) paused(tenant directory.TenantID) bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.now().Before(p.until[tenant])
}

func (p *Pauses) failed(tenant directory.TenantID) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.until[tenant] = p.now().Add(PauseTime)
}

func (p *Pauses) answered(tenant directory.TenantID) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.until, tenant)
}

// isNoAnswer says whether an error means that the tenant did not answer. A
// refusal of the query is an answer: one user's query must not hide a tenant
// from everyone.
func isNoAnswer(err error) bool {
	refusal, ok := errors.AsType[ProblemError](err)
	return !ok || refusal.Problem.Type != problem.ValidationFailedError.Type
}
