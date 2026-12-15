package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tarunkauxhik/sitecard/internal/scoring"
	"github.com/tarunkauxhik/sitecard/internal/telemetry"
)

const queryTimeout = 3 * time.Second

var cacheEligibleChecks = `cardinality(expected_checks) > 0 AND NOT EXISTS (
	SELECT 1 FROM unnest(expected_checks) AS expected(name)
	WHERE NOT EXISTS (
		SELECT 1 FROM findings f WHERE f.scan_id = scans.id AND f."check" = expected.name
		AND (f.status = 'ok' OR (f.status = 'blocked' AND f.payload->'blocked_by_bot_protection' = 'true'::jsonb))
	)
) AND EXISTS (
	SELECT 1 FROM reports r WHERE r.scan_id = scans.id AND r.score_version = ` + strconv.Itoa(scoring.ScoreVersion) + `
)`

var ErrScanNotFound = errors.New("scan not found")

type Scan struct {
	ID             string
	URL            string
	Status         string
	RequestedAt    time.Time
	CompletedAt    *time.Time
	DeadlineAt     time.Time
	ExpectedChecks []string
	BrowserSkipped bool
	CacheEligible  bool
	Checks         []CheckResult
	Score          *Score
}

type Score struct {
	scoring.Scores
	Version int `json:"version"`
}

type Store struct {
	pool *pgxpool.Pool
}

func Open(ctx context.Context, dsn string) (*Store, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, &queryError{"configure scan store", err}
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func ScanChecks(browser bool) []string {
	checks := []string{"headers", "dns_tls", "tech"}
	if browser {
		checks = append(checks, "perf", "screenshot")
	}
	return checks
}

func (s *Store) CreateScan(ctx context.Context, domain string, scan Scan) (Scan, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	if len(scan.ExpectedChecks) == 0 {
		scan.ExpectedChecks = ScanChecks(false)
	}
	kinds := []string{"fast"}
	if slices.Contains(scan.ExpectedChecks, "perf") || slices.Contains(scan.ExpectedChecks, "screenshot") {
		kinds = append(kinds, "browser")
	}

	accepted := scan
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var siteID int64
		err := tx.QueryRow(ctx, `INSERT INTO sites (domain) VALUES ($1)
			ON CONFLICT (domain) DO UPDATE SET domain = EXCLUDED.domain RETURNING id`, domain).Scan(&siteID)
		if err != nil {
			return &queryError{"upsert site", err}
		}

		for {
			insert, err := tx.Exec(ctx, `INSERT INTO scans (id, site_id, url, status, trigger, requested_at, deadline_at, expected_checks, browser_skipped)
				VALUES ($1::text::uuid, $2, $3, $4, 'user', $5, $6, $7, $8)
				ON CONFLICT (url_hash) WHERE status IN ('queued', 'running') DO NOTHING`,
				scan.ID, siteID, scan.URL, scan.Status, scan.RequestedAt, scan.DeadlineAt, scan.ExpectedChecks, scan.BrowserSkipped)
			if err != nil {
				return &queryError{"insert scan", err}
			}
			if insert.RowsAffected() == 1 {
				break
			}
			accepted, err = readScanSummary(tx.QueryRow(ctx, `SELECT id, url, status, completed_at, browser_skipped, false
				FROM scans WHERE url_hash = sitecard_url_hash($1) AND url = $1 AND status IN ('queued', 'running')`, scan.URL))
			if err == nil {
				return nil
			}
			if !errors.Is(err, ErrScanNotFound) {
				return &queryError{"find conflicting active scan", err}
			}
			// The conflicting scan completed before SELECT took its snapshot.
			accepted = scan
		}

		for _, kind := range kinds {
			payload, err := marshalTask(scan, kind)
			if err != nil {
				return fmt.Errorf("marshal %s scan task: %w", kind, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO outbox (topic, key, payload, traceparent) VALUES ($1, $2, $3, NULLIF($4, ''))`,
				"scan.tasks."+kind, scan.ID, payload, telemetry.Traceparent(ctx)); err != nil {
				return &queryError{"insert outbox row", err}
			}
		}
		return nil
	})
	var operationErr *queryError
	if err != nil && !errors.As(err, &operationErr) {
		err = &queryError{"create scan transaction", err}
	}
	if err != nil {
		return Scan{}, err
	}
	return accepted, nil
}

func (s *Store) GetScanSummary(ctx context.Context, id string) (Scan, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	scan, err := readScanSummary(s.pool.QueryRow(ctx, `SELECT id, url, status, completed_at, browser_skipped,
		CASE WHEN status IN ('done', 'partial') THEN `+cacheEligibleChecks+` ELSE false END
		FROM scans WHERE id = $1::text::uuid`, id))
	if err != nil && !errors.Is(err, ErrScanNotFound) {
		err = &queryError{"get scan summary", err}
	}
	return scan, err
}

func (s *Store) FindCachedScan(ctx context.Context, url string) (Scan, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	scan, err := readScanSummary(s.pool.QueryRow(ctx, `SELECT id, url, status, completed_at, browser_skipped, true
		FROM scans WHERE url_hash = sitecard_url_hash($1) AND url = $1 AND status IN ('done', 'partial')
		AND completed_at > statement_timestamp() - interval '24 hours'
		AND `+cacheEligibleChecks+`
		ORDER BY completed_at DESC LIMIT 1`, url))
	if err != nil && !errors.Is(err, ErrScanNotFound) {
		err = &queryError{"find cached scan", err}
	}
	return scan, err
}

func readScanSummary(row pgx.Row) (Scan, error) {
	var scan Scan
	err := row.Scan(&scan.ID, &scan.URL, &scan.Status, &scan.CompletedAt, &scan.BrowserSkipped, &scan.CacheEligible)
	if errors.Is(err, pgx.ErrNoRows) {
		return Scan{}, ErrScanNotFound
	}
	return scan, err
}

func (s *Store) GetScan(ctx context.Context, id string) (Scan, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var scan Scan
	err := s.pool.QueryRow(ctx, `SELECT scans.id, url, status, requested_at, deadline_at, completed_at, expected_checks, browser_skipped,
		COALESCE((SELECT jsonb_agg(jsonb_build_object(
			'check', "check", 'status', status, 'duration_ms', duration_ms,
			'error', payload->'error', 'findings', payload->'findings',
			'blocked_by_bot_protection', payload->'blocked_by_bot_protection'
		) ORDER BY "check") FROM findings WHERE scan_id = scans.id), '[]'::jsonb),
		reports.scores || jsonb_build_object('version', reports.score_version)
		FROM scans LEFT JOIN reports ON reports.scan_id = scans.id WHERE scans.id = $1::text::uuid`, id).
		Scan(&scan.ID, &scan.URL, &scan.Status, &scan.RequestedAt, &scan.DeadlineAt, &scan.CompletedAt, &scan.ExpectedChecks, &scan.BrowserSkipped, &scan.Checks, &scan.Score)
	if errors.Is(err, pgx.ErrNoRows) {
		return Scan{}, ErrScanNotFound
	}
	if err != nil {
		return Scan{}, &queryError{"get scan", err}
	}
	return scan, nil
}

func marshalTask(scan Scan, kind string) ([]byte, error) {
	return json.Marshal(struct {
		Version  int    `json:"version"`
		ScanID   string `json:"scan_id"`
		Kind     string `json:"kind"`
		URL      string `json:"url"`
		Deadline string `json:"deadline"`
		Attempt  int    `json:"attempt"`
	}{Version: 1, ScanID: scan.ID, Kind: kind, URL: scan.URL, Deadline: scan.DeadlineAt.UTC().Format(time.RFC3339Nano), Attempt: 1})
}

type queryError struct {
	operation string
	cause     error
}

func (e *queryError) Error() string { return fmt.Sprintf("%s: %v", e.operation, e.cause) }
func (e *queryError) Unwrap() error { return e.cause }

// LogValue keeps connection strings and SQL values out of structured logs.
func (e *queryError) LogValue() slog.Value {
	var pgErr *pgconn.PgError
	if errors.As(e.cause, &pgErr) {
		return slog.GroupValue(slog.String("operation", e.operation), slog.String("sqlstate", pgErr.Code))
	}
	return slog.GroupValue(slog.String("operation", e.operation), slog.String("type", fmt.Sprintf("%T", e.cause)))
}
