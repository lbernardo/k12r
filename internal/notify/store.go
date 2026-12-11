package notify

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	// ErrNotFound: no channel has that id.
	ErrNotFound = errors.New("notification channel not found")
	// ErrNameTaken: another channel already uses the name.
	ErrNameTaken = errors.New("a channel with this name already exists")
)

// Store keeps channels. Secrets arrive and leave sealed (Channel.Sealed).
type Store interface {
	List(ctx context.Context) ([]Channel, error)
	Get(ctx context.Context, id string) (Channel, error)
	// Create inserts c; Update replaces everything but Status and CreatedAt.
	Create(ctx context.Context, c Channel) error
	Update(ctx context.Context, c Channel) error
	Delete(ctx context.Context, id string) error
	SetStatus(ctx context.Context, id string, s Status) error
}

// MemStore is an in-memory Store, for tests.
type MemStore struct {
	mu sync.Mutex
	m  map[string]Channel
}

func NewMemStore() *MemStore { return &MemStore{m: map[string]Channel{}} }

func (s *MemStore) List(context.Context) ([]Channel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Channel, 0, len(s.m))
	for _, c := range s.m {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Channel) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (s *MemStore) Get(_ context.Context, id string) (Channel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.m[id]
	if !ok {
		return Channel{}, ErrNotFound
	}
	return c, nil
}

func (s *MemStore) nameTaken(c Channel) bool {
	for id, o := range s.m {
		if id != c.ID && o.Name == c.Name {
			return true
		}
	}
	return false
}

func (s *MemStore) Create(_ context.Context, c Channel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nameTaken(c) {
		return ErrNameTaken
	}
	s.m[c.ID] = c
	return nil
}

func (s *MemStore) Update(_ context.Context, c Channel) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.m[c.ID]
	if !ok {
		return ErrNotFound
	}
	if s.nameTaken(c) {
		return ErrNameTaken
	}
	c.Status, c.CreatedAt = old.Status, old.CreatedAt
	s.m[c.ID] = c
	return nil
}

func (s *MemStore) Delete(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[id]; !ok {
		return ErrNotFound
	}
	delete(s.m, id)
	return nil
}

func (s *MemStore) SetStatus(_ context.Context, id string, st Status) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.m[id]
	if !ok {
		return ErrNotFound
	}
	c.Status = st
	s.m[id] = c
	return nil
}

// PGStore keeps channels in the notification_channels table.
type PGStore struct{ Pool *pgxpool.Pool }

const channelColumns = `id, name, kind, enabled, events, config, secrets, last_attempt_at, last_ok, last_error, last_event, created_at, updated_at`

func scanChannel(row pgx.Row) (Channel, error) {
	var (
		c      Channel
		events []string
		cfg    []byte
	)
	err := row.Scan(&c.ID, &c.Name, &c.Kind, &c.Enabled, &events, &cfg, &c.Sealed,
		&c.Status.LastAttemptAt, &c.Status.LastOK, &c.Status.LastError, &c.Status.LastEvent, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	for _, e := range events {
		c.Events = append(c.Events, EventType(e))
	}
	return c, json.Unmarshal(cfg, &c.Config)
}

func (s PGStore) List(ctx context.Context) ([]Channel, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+channelColumns+` FROM notification_channels ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Channel
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s PGStore) Get(ctx context.Context, id string) (Channel, error) {
	return scanChannel(s.Pool.QueryRow(ctx, `SELECT `+channelColumns+` FROM notification_channels WHERE id = $1`, id))
}

func eventStrings(es []EventType) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = string(e)
	}
	return out
}

func uniqueViolation(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func (s PGStore) Create(ctx context.Context, c Channel) error {
	cfg, err := json.Marshal(c.Config)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO notification_channels (id, name, kind, enabled, events, config, secrets)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, c.ID, c.Name, string(c.Kind), c.Enabled, eventStrings(c.Events), cfg, c.Sealed)
	if uniqueViolation(err) {
		return ErrNameTaken
	}
	return err
}

func (s PGStore) Update(ctx context.Context, c Channel) error {
	cfg, err := json.Marshal(c.Config)
	if err != nil {
		return err
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE notification_channels SET name=$2, kind=$3, enabled=$4, events=$5, config=$6, secrets=$7, updated_at=now()
		WHERE id=$1`, c.ID, c.Name, string(c.Kind), c.Enabled, eventStrings(c.Events), cfg, c.Sealed)
	if uniqueViolation(err) {
		return ErrNameTaken
	}
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s PGStore) Delete(ctx context.Context, id string) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM notification_channels WHERE id = $1`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s PGStore) SetStatus(ctx context.Context, id string, st Status) error {
	_, err := s.Pool.Exec(ctx, `UPDATE notification_channels SET last_attempt_at=$2, last_ok=$3, last_error=$4, last_event=$5 WHERE id=$1`,
		id, st.LastAttemptAt, st.LastOK, st.LastError, st.LastEvent)
	return err
}
