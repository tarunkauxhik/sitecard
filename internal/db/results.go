package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/tarunkauxhik/sitecard/internal/scoring"
)

type CheckResult struct {
	Check                  string          `json:"check"`
	Status                 string          `json:"status"`
	DurationMS             int32           `json:"duration_ms"`
	Error                  string          `json:"error"`
	Findings               json.RawMessage `json:"findings"`
	BlockedByBotProtection bool            `json:"blocked_by_bot_protection,omitempty"`
}

// RecordResult returns whether a new result committed and the terminal status, if it completed the scan.
func (s *Store) RecordResult(ctx context.Context, scanID string, result CheckResult) (bool, string, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	payload, err := json.Marshal(struct {
		Error                  string          `json:"error"`
		Findings               json.RawMessage `json:"findings"`
		BlockedByBotProtection bool            `json:"blocked_by_bot_protection,omitempty"`
	}{Error: result.Error, Findings: result.Findings, BlockedByBotProtection: result.BlockedByBotProtection})
	if err != nil {
		return false, "", fmt.Errorf("encode finding payload: %w", err)
	}

	var saved bool
	var completed string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id, status string
		var expected []string
		err := tx.QueryRow(ctx, `SELECT id, status, expected_checks FROM scans WHERE id = $1::text::uuid FOR UPDATE`, scanID).
			Scan(&id, &status, &expected)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrScanNotFound
		}
		if err != nil {
			return &queryError{"lock scan", err}
		}
		if (status != "queued" && status != "running") || !slices.Contains(expected, result.Check) {
			return nil
		}

		inserted, err := tx.Exec(ctx, `INSERT INTO findings (scan_id, "check", status, payload, duration_ms)
			VALUES ($1::text::uuid, $2, $3, $4, $5) ON CONFLICT (scan_id, "check") DO NOTHING`,
			id, result.Check, result.Status, payload, result.DurationMS)
		if err != nil {
			return &queryError{"insert finding", err}
		}
		if inserted.RowsAffected() == 0 {
			return nil
		}
		saved = true

		var received, ok int
		if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE status = 'ok')
			FROM findings WHERE scan_id = $1::text::uuid AND "check" = ANY($2::text[])`, id, expected).Scan(&received, &ok); err != nil {
			return &queryError{"count expected findings", err}
		}
		if received == len(expected) {
			completed = completionStatus(ok, received)
			return completeScan(ctx, tx, id, completed)
		}
		if status == "queued" {
			if _, err := tx.Exec(ctx, `UPDATE scans SET status = 'running' WHERE id = $1::text::uuid`, id); err != nil {
				return &queryError{"start scan", err}
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, ErrScanNotFound) {
		err = &queryError{"record result transaction", err}
	}
	if err != nil {
		return false, "", err
	}
	return saved, completed, nil
}

func (s *Store) SweepExpired(ctx context.Context, afterCommit func(id, status string)) error {
	const batchSize = 50
	for {
		completed, err := s.sweepExpiredBatch(ctx, batchSize)
		if err != nil {
			return err
		}
		for _, scan := range completed {
			afterCommit(scan.id, scan.status)
		}
		if len(completed) < batchSize {
			return nil
		}
	}
}

type sweptScan struct{ id, status string }

func (s *Store) sweepExpiredBatch(ctx context.Context, batchSize int) ([]sweptScan, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var completed []sweptScan
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text FROM scans
			WHERE status IN ('queued', 'running') AND deadline_at < now() - interval '2 seconds'
			ORDER BY deadline_at, id LIMIT $1 FOR UPDATE SKIP LOCKED`, batchSize)
		if err != nil {
			return &queryError{"lock expired scans", err}
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return &queryError{"read expired scans", err}
		}
		for _, id := range ids {
			// Read findings after locking so a result committed during lock acquisition is visible.
			var hasOK bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM findings f JOIN scans s ON s.id = f.scan_id
				WHERE f.scan_id = $1::text::uuid AND f.status = 'ok' AND f."check" = ANY(s.expected_checks))`, id).Scan(&hasOK); err != nil {
				return &queryError{"check expired scan findings", err}
			}
			status := "failed"
			if hasOK {
				status = "partial"
			}
			if err := completeScan(ctx, tx, id, status); err != nil {
				return err
			}
			completed = append(completed, sweptScan{id, status})
		}
		return nil
	})
	if err != nil {
		return nil, &queryError{"sweep expired scans transaction", err}
	}
	return completed, nil
}

func completionStatus(ok, received int) string {
	switch {
	case ok == 0:
		return "failed"
	case ok == received:
		return "done"
	default:
		return "partial"
	}
}

// Both callers hold the scan row lock until the status, report, and outbox row commit together.
func completeScan(ctx context.Context, tx pgx.Tx, id, status string) error {
	var completedAt time.Time
	if err := tx.QueryRow(ctx, `UPDATE scans SET status = $2, completed_at = statement_timestamp()
		WHERE id = $1::text::uuid RETURNING completed_at`, id, status).Scan(&completedAt); err != nil {
		return &queryError{"complete scan", err}
	}
	if err := insertReport(ctx, tx, id); err != nil {
		return err
	}
	payload, err := marshalCompleted(id, status, completedAt)
	if err != nil {
		return fmt.Errorf("encode scan completion: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO outbox (topic, key, payload) VALUES ('scan.completed', $1, $2)`, id, payload); err != nil {
		return &queryError{"insert completion outbox row", err}
	}
	return nil
}

func insertReport(ctx context.Context, tx pgx.Tx, id string) error {
	rows, err := tx.Query(ctx, `SELECT f."check", f.status, f.payload->'findings',
		COALESCE((f.payload->>'blocked_by_bot_protection')::boolean, false) FROM findings f JOIN scans s ON s.id = f.scan_id
		WHERE f.scan_id = $1::text::uuid AND f."check" = ANY(s.expected_checks) AND f."check" IN ('headers', 'dns_tls', 'perf')`, id)
	if err != nil {
		return &queryError{"query findings for report", err}
	}
	checks, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (scoring.CheckResult, error) {
		var check scoring.CheckResult
		err := row.Scan(&check.Check, &check.Status, &check.Findings, &check.BlockedByBotProtection)
		return check, err
	})
	if err != nil {
		return &queryError{"read findings for report", err}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO reports (scan_id, scores, score_version)
		VALUES ($1::text::uuid, $2, $3)`, id, scoring.Calculate(checks), scoring.ScoreVersion); err != nil {
		return &queryError{"insert scan report", err}
	}
	return nil
}

func marshalCompleted(id, status string, at time.Time) ([]byte, error) {
	return json.Marshal(struct {
		Version     int       `json:"version"`
		ScanID      string    `json:"scan_id"`
		Status      string    `json:"status"`
		CompletedAt time.Time `json:"completed_at"`
	}{Version: 1, ScanID: id, Status: status, CompletedAt: at.UTC()})
}
