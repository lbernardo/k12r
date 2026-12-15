package backup

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Tables that are not backed up: goose's bookkeeping (the schema is created by
// the manager's migrations) and live tunnel routes, which agents rebuild.
var skipTables = map[string]bool{"goose_db_version": true, "tunnel_routes": true}

func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// dbSnapshot reads every table inside one REPEATABLE READ read-only
// transaction, so the dump is consistent without pg_dump or locks.
type dbSnapshot struct {
	tx     pgx.Tx
	Tables []string // in foreign-key order: parents first
	Schema int64    // latest applied goose migration
}

func openSnapshot(ctx context.Context, pool *pgxpool.Pool) (*dbSnapshot, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin snapshot: %w", err)
	}
	s := &dbSnapshot{tx: tx}
	if s.Tables, err = listTables(ctx, tx); err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	if s.Schema, err = schemaVersion(ctx, tx); err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	return s, nil
}

func (s *dbSnapshot) Close(ctx context.Context) { _ = s.tx.Rollback(ctx) }

// Dump writes a table as CSV with a header line.
func (s *dbSnapshot) Dump(ctx context.Context, table string, w io.Writer) error {
	sql := fmt.Sprintf("COPY (SELECT * FROM %s) TO STDOUT WITH (FORMAT csv, HEADER true)", quoteIdent(table))
	if _, err := s.tx.Conn().PgConn().CopyTo(ctx, w, sql); err != nil {
		return fmt.Errorf("dump table %s: %w", table, err)
	}
	return nil
}

func schemaVersion(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (int64, error) {
	var v int64
	err := q.QueryRow(ctx, `SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied`).Scan(&v)
	if err != nil {
		return 0, fmt.Errorf("read schema version: %w", err)
	}
	return v, nil
}

// listTables returns the backed-up tables ordered so that referenced tables
// come before the tables referencing them.
func listTables(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT table_name FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_type = 'BASE TABLE' ORDER BY table_name`)
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list tables: %w", err)
	}
	deps := map[string][]string{}
	frows, err := q.Query(ctx, `SELECT c.conrelid::regclass::text, c.confrelid::regclass::text FROM pg_constraint c
		WHERE c.contype = 'f' AND c.connamespace = current_schema()::regnamespace`)
	if err != nil {
		return nil, fmt.Errorf("list foreign keys: %w", err)
	}
	pairs, err := pgx.CollectRows(frows, func(r pgx.CollectableRow) ([2]string, error) {
		var p [2]string
		err := r.Scan(&p[0], &p[1])
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("list foreign keys: %w", err)
	}
	for _, p := range pairs {
		deps[strings.Trim(p[0], `"`)] = append(deps[strings.Trim(p[0], `"`)], strings.Trim(p[1], `"`))
	}
	var out []string
	seen := map[string]bool{}
	var visit func(string)
	visit = func(t string) {
		if seen[t] {
			return
		}
		seen[t] = true
		for _, d := range deps[t] {
			visit(d)
		}
		if !skipTables[t] {
			out = append(out, t)
		}
	}
	slices.Sort(names)
	for _, n := range names {
		visit(n)
	}
	return out, nil
}

// restoreDatabase replaces the content of the backed-up tables in a single
// transaction. tables must be in foreign-key order.
func restoreDatabase(ctx context.Context, pool *pgxpool.Pool, tables []string, open func(name string) (io.ReadCloser, error), schema int64, force bool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin restore: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	cur, err := schemaVersion(ctx, tx)
	if err != nil {
		return err
	}
	if cur != schema && !force {
		return fmt.Errorf("backup has database schema version %d but this database is at %d: restore with the manager version that made the backup, or pass --force", schema, cur)
	}
	existing, err := listTables(ctx, tx)
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		quoted := make([]string, len(existing))
		for i, t := range existing {
			quoted[i] = quoteIdent(t)
		}
		if _, err := tx.Exec(ctx, "TRUNCATE "+strings.Join(quoted, ", ")+" RESTART IDENTITY CASCADE"); err != nil {
			return fmt.Errorf("truncate tables: %w", err)
		}
	}
	have := map[string]bool{}
	for _, t := range existing {
		have[t] = true
	}
	for _, t := range tables {
		if !have[t] {
			return fmt.Errorf("table %s of the backup does not exist in this database", t)
		}
		rc, err := open(t)
		if err != nil {
			return err
		}
		_, err = tx.Conn().PgConn().CopyFrom(ctx, rc, fmt.Sprintf("COPY %s FROM STDIN WITH (FORMAT csv, HEADER true)", quoteIdent(t)))
		_ = rc.Close()
		if err != nil {
			return fmt.Errorf("restore table %s: %w", t, err)
		}
	}
	if err := resetSequences(ctx, tx, tables); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func resetSequences(ctx context.Context, tx pgx.Tx, tables []string) error {
	for _, t := range tables {
		rows, err := tx.Query(ctx, `SELECT column_name FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1 AND (column_default LIKE 'nextval(%' OR is_identity = 'YES')`, t)
		if err != nil {
			return err
		}
		cols, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, c := range cols {
			q := fmt.Sprintf(`SELECT setval(pg_get_serial_sequence($1, $2), COALESCE(MAX(%[1]s), 1), MAX(%[1]s) IS NOT NULL) FROM %[2]s`,
				quoteIdent(c), quoteIdent(t))
			if _, err := tx.Exec(ctx, q, quoteIdent(t), c); err != nil {
				return fmt.Errorf("reset sequence of %s.%s: %w", t, c, err)
			}
		}
	}
	return nil
}
