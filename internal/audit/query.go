package audit

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DefaultQueryLimit = 50
	MaxQueryLimit     = 200
)

var (
	ErrEventNotFound = errors.New("audit event not found")
	ErrBadCursor     = errors.New("invalid cursor")
)

// StoredEvent is an event read back from the audit log.
type StoredEvent struct {
	ID int64
	Event
}

// Filter selects events; zero fields match everything.
type Filter struct {
	Username, Cluster, Type, Verb, Resource, Namespace string
	StatusMin, StatusMax                               int       // inclusive; 0 = unbounded
	Since, Until                                       time.Time // Since inclusive, Until exclusive
	Cursor                                             string    // Page.Next of the previous page
	Limit                                              int       // default DefaultQueryLimit, at most MaxQueryLimit
}

// Page is a slice of events, newest first.
type Page struct {
	Events []StoredEvent
	Next   string // empty on the last page
}

// Querier reads the audit log.
type Querier interface {
	Query(ctx context.Context, f Filter) (Page, error)
	Get(ctx context.Context, id int64) (StoredEvent, error)
}

// PGQuerier reads audit_events with keyset pagination on (time, id).
type PGQuerier struct {
	Pool *pgxpool.Pool
}

const selectEvents = `SELECT id, time, type, username, groups, cluster, verb, resource, subresource,
	namespace, name, status_code, latency_ms, source_ip, user_agent, request_id, details FROM audit_events`

func (q PGQuerier) Query(ctx context.Context, f Filter) (Page, error) {
	var (
		conds []string
		args  []any
	)
	add := func(cond string, v any) {
		args = append(args, v)
		conds = append(conds, fmt.Sprintf(cond, len(args)))
	}
	for _, eq := range []struct{ col, v string }{
		{"username", f.Username}, {"cluster", f.Cluster}, {"type", f.Type},
		{"verb", f.Verb}, {"resource", f.Resource}, {"namespace", f.Namespace},
	} {
		if eq.v != "" {
			add(eq.col+" = $%d", eq.v)
		}
	}
	if f.StatusMin > 0 {
		add("status_code >= $%d", f.StatusMin)
	}
	if f.StatusMax > 0 {
		add("status_code <= $%d", f.StatusMax)
	}
	if !f.Since.IsZero() {
		add("time >= $%d", f.Since)
	}
	if !f.Until.IsZero() {
		add("time < $%d", f.Until)
	}
	if f.Cursor != "" {
		t, id, err := decodeCursor(f.Cursor)
		if err != nil {
			return Page{}, ErrBadCursor
		}
		args = append(args, t, id)
		conds = append(conds, fmt.Sprintf("(time, id) < ($%d, $%d)", len(args)-1, len(args)))
	}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultQueryLimit
	}
	limit = min(limit, MaxQueryLimit)

	query := selectEvents
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	args = append(args, limit+1)
	query += fmt.Sprintf(" ORDER BY time DESC, id DESC LIMIT $%d", len(args))

	rows, err := q.Pool.Query(ctx, query, args...) //nolint:gosec // conditions are constants; values are bound parameters
	if err != nil {
		return Page{}, fmt.Errorf("query audit events: %w", err)
	}
	events, err := pgx.CollectRows(rows, scanEvent)
	if err != nil {
		return Page{}, fmt.Errorf("read audit events: %w", err)
	}
	page := Page{Events: events}
	if len(events) > limit {
		page.Events = events[:limit]
		last := page.Events[limit-1]
		page.Next = encodeCursor(last.Time, last.ID)
	}
	return page, nil
}

func (q PGQuerier) Get(ctx context.Context, id int64) (StoredEvent, error) {
	rows, err := q.Pool.Query(ctx, selectEvents+" WHERE id = $1", id)
	if err != nil {
		return StoredEvent{}, fmt.Errorf("query audit event: %w", err)
	}
	e, err := pgx.CollectExactlyOneRow(rows, scanEvent)
	if errors.Is(err, pgx.ErrNoRows) {
		return StoredEvent{}, ErrEventNotFound
	}
	if err != nil {
		return StoredEvent{}, fmt.Errorf("read audit event: %w", err)
	}
	return e, nil
}

func scanEvent(row pgx.CollectableRow) (StoredEvent, error) {
	var (
		e               StoredEvent
		status, latency int32
	)
	err := row.Scan(&e.ID, &e.Time, &e.Type, &e.Username, &e.Groups, &e.Cluster, &e.Verb, &e.Resource,
		&e.Subresource, &e.Namespace, &e.Name, &status, &latency, &e.SourceIP, &e.UserAgent, &e.RequestID, &e.Details)
	e.StatusCode = int(status)
	e.Latency = time.Duration(latency) * time.Millisecond
	return e, err
}

// The cursor is the (time, id) of the last event of a page; PostgreSQL keeps
// microseconds, so the time is encoded in microseconds.
func encodeCursor(t time.Time, id int64) string {
	raw := strconv.FormatInt(t.UnixMicro(), 10) + ":" + strconv.FormatInt(id, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCursor(c string) (time.Time, int64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return time.Time{}, 0, err
	}
	us, ids, ok := strings.Cut(string(raw), ":")
	if !ok {
		return time.Time{}, 0, ErrBadCursor
	}
	micros, err1 := strconv.ParseInt(us, 10, 64)
	id, err2 := strconv.ParseInt(ids, 10, 64)
	if err := errors.Join(err1, err2); err != nil {
		return time.Time{}, 0, err
	}
	return time.UnixMicro(micros).UTC(), id, nil
}
