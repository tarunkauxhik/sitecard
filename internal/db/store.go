package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tarunkauxhik/sitecard/internal/scoring"
)

const queryTimeout = 3 * time.Second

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

func (s *Store) CreateScan(ctx context.Context, domain string, scan Scan) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	if len(scan.ExpectedChecks) == 0 {
		scan.ExpectedChecks = ScanChecks(false)
	}
	kinds := []string{"fast"}
	if slices.Contains(scan.ExpectedChecks, "perf") || slices.Contains(scan.ExpectedChecks, "screenshot") {
		kinds = append(kinds, "browser")
	}

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var siteID int64
		err := tx.QueryRow(ctx, `INSERT INTO sites (domain) VALUES ($1)
			ON CONFLICT (domain) DO UPDATE SET domain = EXCLUDED.domain RETURNING id`, domain).Scan(&siteID)
		if err != nil {
			return &queryError{"upsert site", err}
		}

		if _, err := tx.Exec(ctx, `INSERT INTO scans (id, site_id, url, status, trigger, requested_at, deadline_at, expected_checks, browser_skipped)
			VALUES ($1::text::uuid, $2, $3, $4, 'user', $5, $6, $7, $8)`,
			scan.ID, siteID, scan.URL, scan.Status, scan.RequestedAt, scan.DeadlineAt, scan.ExpectedChecks, scan.BrowserSkipped); err != nil {
			return &queryError{"insert scan", err}
		}

		for _, kind := range kinds {
			payload, err := marshalTask(scan, kind)
			if err != nil {
				return fmt.Errorf("marshal %s scan task: %w", kind, err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO outbox (topic, key, payload) VALUES ($1, $2, $3)`,
				"scan.tasks."+kind, scan.ID, payload); err != nil {
				return &queryError{"insert outbox row", err}
			}
		}
		return nil
	})
	var operationErr *queryError
	if err != nil && !errors.As(err, &operationErr) {
		return &queryError{"create scan transaction", err}
	}
	return err
}

func (s *Store) GetScan(ctx context.Context, id string) (Scan, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var scan Scan
	err := s.pool.QueryRow(ctx, `SELECT scans.id, url, status, requested_at, completed_at, expected_checks, browser_skipped,
		COALESCE((SELECT jsonb_agg(jsonb_build_object(
			'check', "check", 'status', status, 'duration_ms', duration_ms,
			'error', payload->'error', 'findings', payload->'findings'
		) ORDER BY "check") FROM findings WHERE scan_id = scans.id), '[]'::jsonb),
		reports.scores || jsonb_build_object('version', reports.score_version)
		FROM scans LEFT JOIN reports ON reports.scan_id = scans.id WHERE scans.id = $1::text::uuid`, id).
		Scan(&scan.ID, &scan.URL, &scan.Status, &scan.RequestedAt, &scan.CompletedAt, &scan.ExpectedChecks, &scan.BrowserSkipped, &scan.Checks, &scan.Score)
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
