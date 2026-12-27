package hubapply

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/shardtest"
)

// Applications to one Opening run one at a time, on the Opening's row lock
// (docs/query-locking.md Q5). Run with a fixed -benchtime count, against a
// migrated disposable tenant database.
func BenchmarkApplyToOneOpening(b *testing.B) {
	for _, parallel := range []int{1, 8, 32} {
		b.Run(fmt.Sprintf("applicants=%d", parallel), func(b *testing.B) {
			f := newFixture(b)
			var next atomic.Int64
			var wg sync.WaitGroup
			b.ResetTimer()
			for range parallel {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for next.Add(1) <= int64(b.N) {
						if err := f.applyOnce(newDID(b)); err != nil {
							b.Error(err)
							return
						}
					}
				}()
			}
			wg.Wait()
			b.StopTimer()
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "applications/s")
		})
	}
}

func (f *fixture) applyOnce(id pgtype.UUID) error {
	body, err := json.Marshal(federationspec.HubApplyPayload{
		OpeningNumber: 1, ApplicantDID: ptrDID(id), Snapshot: snapshot(),
	})
	if err != nil {
		return err
	}
	response, err := f.executor.Execute(context.Background(), commands.Command{
		CommandID: id, CorrelationID: id, SourceTenantID: "sgp",
		InitiatorCountryShardID: shardtest.Sender,
		AuthorityCountryShardID: shardtest.Number,
		Kind:                    federationspec.HubApplyKind,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalOrg, DID: f.orgDID,
		},
		AggregateID: dbvalue.FormatUUID(f.orgDID) + ":1", Payload: body,
	})
	if err == nil && response.Status != 201 {
		err = fmt.Errorf("apply = %d %s", response.Status, response.Body)
	}
	return err
}
