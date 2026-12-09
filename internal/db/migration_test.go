package db

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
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
	var checks []string
	var skipped, unchanged bool
	err = tx.QueryRow(ctx, `SELECT expected_checks, browser_skipped,
		status = 'done' AND score_version = 1 AND
		scores = '{"overall":85,"grade":"B","checks":{"headers":85,"dns_tls":null}}'::jsonb
		FROM scans JOIN reports ON scans.id = reports.scan_id`).Scan(&checks, &skipped, &unchanged)
	if err != nil || !slices.Equal(checks, []string{"headers", "dns_tls", "tech"}) || skipped || !unchanged {
		t.Fatalf("old scan checks=%v skipped=%t unchanged=%t err=%v", checks, skipped, unchanged, err)
	}
}
