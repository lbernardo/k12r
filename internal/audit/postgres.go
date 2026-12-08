package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var columns = []string{
	"time", "type", "username", "groups", "cluster", "verb", "resource", "subresource",
	"namespace", "name", "status_code", "latency_ms", "source_ip", "user_agent", "request_id", "details",
}

// PGSink writes events to the audit_events table with COPY.
type PGSink struct {
	Pool *pgxpool.Pool
}

func (s PGSink) Insert(ctx context.Context, events []Event) error {
	rows := make([][]any, 0, len(events))
	for _, e := range events {
		groups := e.Groups
		if groups == nil {
			groups = []string{}
		}
		details := e.Details
		if details == nil {
			details = map[string]any{}
		}
		rows = append(rows, []any{
			e.Time, e.Type, e.Username, groups, e.Cluster, e.Verb, e.Resource, e.Subresource,
			e.Namespace, e.Name, int32(e.StatusCode), int32(e.Latency.Milliseconds()), //nolint:gosec // bounded values
			e.SourceIP, e.UserAgent, e.RequestID, details,
		})
	}
	if _, err := s.Pool.CopyFrom(ctx, pgx.Identifier{"audit_events"}, columns, pgx.CopyFromRows(rows)); err != nil {
		return fmt.Errorf("copy audit events: %w", err)
	}
	return nil
}

// PruneJob deletes events older than retention; meant for store.Janitor.
func PruneJob(pool *pgxpool.Pool, retention time.Duration, now func() time.Time) func(context.Context) (int64, error) {
	return func(ctx context.Context) (int64, error) {
		tag, err := pool.Exec(ctx, `DELETE FROM audit_events WHERE time < $1`, now().Add(-retention))
		if err != nil {
			return 0, fmt.Errorf("prune audit events: %w", err)
		}
		return tag.RowsAffected(), nil
	}
}
