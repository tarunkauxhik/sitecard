package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/tarunkauxhik/sitecard/internal/db"
)

type scanReportStore struct {
	*db.Store
	pool *pgxpool.Pool
}

func (s scanReportStore) GetAI(ctx context.Context, id string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var report json.RawMessage
	err := s.pool.QueryRow(ctx, `
		SELECT ai_report || jsonb_build_object('source', ai_source)
		FROM reports WHERE scan_id = $1::text::uuid AND ai_report IS NOT NULL
	`, id).Scan(&report)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read AI report: %w", err)
	}
	return report, nil
}
