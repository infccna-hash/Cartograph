package server

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver

	"github.com/infccna-hash/Cartograph/internal/api"
	"github.com/infccna-hash/Cartograph/internal/topology"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Postgres stores everything in PostgreSQL. Topologies are kept whole as
// JSONB (one per run), facts and events as rows so they can be queried.
type Postgres struct{ db *sql.DB }

// OpenPostgres connects and applies any schema migration not applied yet.
// dsn example: postgres://cartograph:secret@localhost:5432/cartograph
func OpenPostgres(ctx context.Context, dsn string) (*Postgres, error) {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("cannot reach PostgreSQL: %w", err)
	}
	p := &Postgres{db: db}
	if err := p.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return p, nil
}

// migrate runs every migrations/NNN_*.sql file once, in order, and records
// it in schema_migrations. Upgrading Cartograph upgrades the schema.
func (p *Postgres) migrate(ctx context.Context) error {
	if _, err := p.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		var done bool
		if err := p.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)`, name).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		body, _ := migrations.ReadFile("migrations/" + name)
		tx, err := p.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func nullTime(s string) any {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return nil
}

// Ingest implements Store. The whole batch goes in one transaction: either
// all of the run is stored, or none of it.
func (p *Postgres) Ingest(ctx context.Context, b *api.Batch, at time.Time) (bool, error) {
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var topo, summary []byte = nil, []byte("{}")
	generated := ""
	if b.Topology != nil {
		topo, _ = json.Marshal(b.Topology)
		summary, _ = json.Marshal(b.Topology.Summary)
		generated = b.Topology.GeneratedAt
	}
	extra := []byte("{}")
	if len(b.Extra) > 0 {
		extra, _ = json.Marshal(b.Extra)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO runs (collector, run_id, generated_at, received_at, summary, topology, extra)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING`,
		b.Collector, b.RunID, nullTime(generated), at.UTC(), summary, topo, extra)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil // already stored: a resend after a lost confirmation
	}
	for _, f := range b.Facts {
		val, _ := json.Marshal(f.Value)
		obs := nullTime(f.ObservedAt)
		if obs == nil {
			obs = at.UTC()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO facts (collector, run_id, subject, attribute, value, status, source, observed_at, note)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			b.Collector, b.RunID, f.Subject, f.Attribute, val, f.Status, f.Source, obs, f.Note); err != nil {
			return false, err
		}
	}
	for _, e := range b.Events {
		body, _ := json.Marshal(e)
		obs := nullTime(e.ObservedAt)
		if obs == nil {
			obs = at.UTC()
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO events (collector, run_id, key, kind, severity, device, observed_at, body)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (collector, key) DO NOTHING`,
			b.Collector, b.RunID, e.Key, e.Kind, e.Severity, e.Device, obs, body); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

func fmtTime(t sql.NullTime) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Format(time.RFC3339)
}

// Collectors implements Store.
func (p *Postgres) Collectors(ctx context.Context) ([]api.Collector, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT collector, max(received_at), count(*),
		(SELECT run_id FROM runs r2 WHERE r2.collector = runs.collector ORDER BY generated_at DESC NULLS LAST LIMIT 1)
		FROM runs GROUP BY collector ORDER BY collector`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.Collector{}
	for rows.Next() {
		var c api.Collector
		var seen sql.NullTime
		if err := rows.Scan(&c.ID, &seen, &c.Runs, &c.LastRun); err != nil {
			return nil, err
		}
		c.LastSeen = fmtTime(seen)
		out = append(out, c)
	}
	return out, rows.Err()
}

// Runs implements Store.
func (p *Postgres) Runs(ctx context.Context, collector string, limit int) ([]api.RunInfo, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := p.db.QueryContext(ctx, `SELECT run_id, generated_at, received_at, summary FROM runs
		WHERE collector = $1 ORDER BY generated_at DESC NULLS LAST LIMIT $2`, collector, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.RunInfo{}
	for rows.Next() {
		r := api.RunInfo{Collector: collector}
		var gen, rec sql.NullTime
		var summary []byte
		if err := rows.Scan(&r.RunID, &gen, &rec, &summary); err != nil {
			return nil, err
		}
		r.GeneratedAt, r.ReceivedAt = fmtTime(gen), fmtTime(rec)
		_ = json.Unmarshal(summary, &r.Summary)
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, rows.Err()
}

// Topology implements Store.
func (p *Postgres) Topology(ctx context.Context, collector, runID string) (*topology.Topology, string, error) {
	q := `SELECT run_id, topology FROM runs WHERE collector = $1 AND topology IS NOT NULL AND ($2 = '' OR run_id = $2)
		ORDER BY generated_at DESC NULLS LAST LIMIT 1`
	var id string
	var body []byte
	err := p.db.QueryRowContext(ctx, q, collector, runID).Scan(&id, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	var t topology.Topology
	if err := json.Unmarshal(body, &t); err != nil {
		return nil, "", err
	}
	return &t, id, nil
}

// Extra implements Store. With runID "", the latest run that HAS this
// result is returned (a run may lack it, e.g. the first run has no previous
// run to compare with).
func (p *Postgres) Extra(ctx context.Context, collector, runID, name string) (json.RawMessage, string, error) {
	var id string
	var body []byte
	err := p.db.QueryRowContext(ctx, `SELECT run_id, extra -> $3 FROM runs
		WHERE collector = $1 AND ($2 = '' OR run_id = $2) AND extra ? $3
		ORDER BY generated_at DESC NULLS LAST LIMIT 1`, collector, runID, name).Scan(&id, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	return body, id, nil
}

// Events implements Store.
func (p *Postgres) Events(ctx context.Context, q EventQuery) ([]StoredEvent, error) {
	if q.Limit <= 0 {
		q.Limit = 500
	}
	var since any
	if !q.Since.IsZero() {
		since = q.Since
	}
	rows, err := p.db.QueryContext(ctx, `SELECT collector, run_id, body FROM events
		WHERE ($1 = '' OR collector = $1) AND ($2 = '' OR device = $2) AND ($3::timestamptz IS NULL OR observed_at >= $3)
		ORDER BY observed_at DESC, id DESC LIMIT $4`, q.Collector, q.Device, since, q.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StoredEvent{}
	for rows.Next() {
		var e StoredEvent
		var body []byte
		if err := rows.Scan(&e.Collector, &e.RunID, &body); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(body, &e.Event); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Facts implements Store.
func (p *Postgres) Facts(ctx context.Context, q FactQuery) ([]StoredFact, error) {
	if q.Limit <= 0 {
		q.Limit = 500
	}
	rows, err := p.db.QueryContext(ctx, `SELECT collector, run_id, subject, attribute, value, status, source, observed_at, note
		FROM facts WHERE ($1 = '' OR collector = $1) AND ($2 = '' OR subject = $2) AND attribute LIKE $3 || '%'
		ORDER BY observed_at DESC, id DESC LIMIT $4`, q.Collector, q.Subject, q.Attribute, q.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StoredFact{}
	for rows.Next() {
		var f StoredFact
		var val []byte
		var obs time.Time
		if err := rows.Scan(&f.Collector, &f.Run, &f.Subject, &f.Attribute, &val, &f.Status, &f.Source, &obs, &f.Note); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(val, &f.Value)
		f.ObservedAt = obs.UTC().Format(time.RFC3339)
		out = append(out, f)
	}
	return out, rows.Err()
}

// Close implements Store.
func (p *Postgres) Close() error { return p.db.Close() }
