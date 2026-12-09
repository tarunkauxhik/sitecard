package db

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/tarunkauxhik/sitecard/internal/db/migrations"
)

func TestBrowserChecksMigrationPreservesOldScans(t *testing.T) {
	store, ctx := openTestStore(t)
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	schema := pgx.Identifier{"migration_" + strings.ToLower(rand.Text())}.Sanitize()
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	migrate := func(name string) {
		t.Helper()
		migration, err := migrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		up, _, _ := strings.Cut(string(migration), "-- +goose Down")
		exec(up)
	}
	exec("CREATE SCHEMA " + schema)
	exec("SET LOCAL search_path TO " + schema)
	for _, name := range []string{"00001_scans.sql", "00002_findings.sql", "00003_reports.sql"} {
		migrate(name)
	}
	exec(`INSERT INTO sites (domain) VALUES ('example.com');
		INSERT INTO scans (id, site_id, url, status, trigger, requested_at, deadline_at)
			SELECT gen_random_uuid(), id, 'https://example.com', 'done', 'user', now(), now() FROM sites;
		INSERT INTO reports (scan_id, scores, score_version)
			SELECT id, '{"overall":85,"grade":"B","checks":{"headers":85,"dns_tls":null}}', 1 FROM scans`)
	migrate("00004_browser_checks.sql")
	exec(`INSERT INTO scans (id, site_id, url, status, trigger, requested_at, deadline_at)
		SELECT gen_random_uuid(), id, 'https://example.com', 'queued', 'user', now(), now() FROM sites;
		INSERT INTO scans (id, site_id, url, status, trigger, requested_at, deadline_at)
		SELECT gen_random_uuid(), id, 'https://example.com', 'running', 'user', now(), now() FROM sites`)
	migrate("00005_scan_cache.sql")
	var checks []string
	var skipped, unchanged bool
	err = tx.QueryRow(ctx, `SELECT expected_checks, browser_skipped,
		status = 'done' AND score_version = 1 AND
		scores = '{"overall":85,"grade":"B","checks":{"headers":85,"dns_tls":null}}'::jsonb
		FROM scans JOIN reports ON scans.id = reports.scan_id`).Scan(&checks, &skipped, &unchanged)
	if err != nil || !slices.Equal(checks, []string{"headers", "dns_tls", "tech"}) || skipped || !unchanged {
		t.Fatalf("old scan checks=%v skipped=%t unchanged=%t err=%v", checks, skipped, unchanged, err)
	}
	var running, cancelled int
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status = 'running'),
		count(*) FILTER (WHERE status = 'failed' AND completed_at IS NOT NULL AND outbox.topic = 'scan.completed')
		FROM scans LEFT JOIN outbox ON outbox.key = scans.id::text`).Scan(&running, &cancelled)
	if err != nil || running != 1 || cancelled != 1 {
		t.Fatalf("migration left %d running and cancelled %d duplicates, err=%v", running, cancelled, err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO scans (id, site_id, url, status, trigger, requested_at, deadline_at)
		SELECT gen_random_uuid(), id, 'https://example.com', 'queued', 'user', now(), now() FROM sites`)
	var violation *pgconn.PgError
	if !errors.As(err, &violation) || violation.ConstraintName != "scans_active_url_idx" {
		t.Fatalf("active duplicate insert = %v, want scans_active_url_idx violation", err)
	}
}
