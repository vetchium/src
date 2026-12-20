package workers

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"backend/internal/db/sqlc"
)

type partitionQuerier struct {
	sqlc.Querier
	asked   []sqlc.EnsureMonthlyPartitionsParams
	created int32
	err     error
	strays  sqlc.CountDefaultPartitionRowsRow
}

func (q *partitionQuerier) CountDefaultPartitionRows(
	context.Context,
) (sqlc.CountDefaultPartitionRowsRow, error) {
	return q.strays, nil
}

func (q *partitionQuerier) EnsureMonthlyPartitions(
	_ context.Context, arg sqlc.EnsureMonthlyPartitionsParams,
) (int32, error) {
	q.asked = append(q.asked, arg)
	return q.created, q.err
}

func TestEnsurePartitionsAsksForTheCurrentAndNextThreeMonths(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	worker := newTestWorker(slog.New(slog.NewTextHandler(&logs, nil)))
	querier := &partitionQuerier{created: 2}
	worker.queries = querier
	if err := worker.ensurePartitions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(querier.asked) != 2 ||
		querier.asked[0].Parent != "vetchium.federation_outbox_history" ||
		querier.asked[1].Parent != "vetchium.audit_events" ||
		querier.asked[0].MonthsAhead != 3 || querier.asked[1].MonthsAhead != 3 ||
		!bytes.Contains(logs.Bytes(), []byte("count=2")) {
		t.Fatalf("asked = %+v, logs = %s", querier.asked, logs.String())
	}
}

func TestEnsurePartitionsReportsDatabaseFailure(t *testing.T) {
	t.Parallel()
	worker := newTestWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	worker.queries = &partitionQuerier{err: errors.New("database down")}
	if err := worker.ensurePartitions(context.Background()); err == nil {
		t.Fatal("failure was not reported")
	}
}

func TestEnsurePartitionsLogsRowsInADefaultPartitionAtError(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	worker := newTestWorker(slog.New(slog.NewTextHandler(&logs, nil)))
	worker.queries = &partitionQuerier{
		strays: sqlc.CountDefaultPartitionRowsRow{AuditEvents: 4},
	}
	if err := worker.ensurePartitions(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(logs.Bytes(), []byte("level=ERROR")) ||
		!bytes.Contains(logs.Bytes(), []byte("table=vetchium.audit_events")) ||
		bytes.Contains(logs.Bytes(), []byte("table=vetchium.federation_outbox_history")) {
		t.Fatalf("logs = %s", logs.String())
	}
}
