import type { Pool } from 'pg';
import { findingSchema, PROMPT_VERSION } from './report.ts';
import type { Finding } from './report.ts';
import type { ReportRecord } from './service.ts';

export function reportStore(pool: Pool) {
  async function load(id: string): Promise<{ ready: boolean; findings: Finding[] }> {
    const { rows } = await pool.query<{ ready: boolean; findings: unknown[] }>(`
      SELECT reports.ai_report IS NOT NULL AS ready,
             CASE WHEN reports.ai_report IS NULL THEN COALESCE((
               SELECT jsonb_agg(jsonb_strip_nulls(jsonb_build_object(
                 'id', finding->>'id', 'severity', finding->>'severity', 'title', finding->>'title',
                 'evidence', CASE WHEN f."check" <> 'screenshot' THEN finding->>'evidence' END
               )))
               FROM findings f CROSS JOIN LATERAL jsonb_array_elements(
                 CASE WHEN jsonb_typeof(f.payload->'findings') = 'array'
                   THEN f.payload->'findings' ELSE '[]'::jsonb END
               ) AS finding
               WHERE f.scan_id = reports.scan_id
             ), '[]'::jsonb) ELSE '[]'::jsonb END AS findings
      FROM reports JOIN scans ON reports.scan_id = scans.id
      WHERE reports.scan_id = $1 AND scans.status IN ('done', 'partial', 'failed')
    `, [id]);
    if (!rows[0]) throw new Error('Scan report is unavailable');
    const { ready, findings } = rows[0];
    return { ready, findings: findings.flatMap((finding) => {
      const parsed = findingSchema.safeParse(finding);
      return parsed.success ? [parsed.data] : [];
    }) };
  }

  return {
    load,
    /** Returns the seconds from scan completion to the stored report, or undefined if one was already stored. */
    async save(id: string, { report, source, model }: ReportRecord): Promise<number | undefined> {
      const result = await pool.query<{ ready_seconds: number | null }>(`
        UPDATE reports
        SET ai_report = $2, ai_source = $3, model = $4, prompt_version = $5, ai_created_at = statement_timestamp()
        FROM scans
        WHERE reports.scan_id = $1 AND scans.id = reports.scan_id AND ai_report IS NULL
        RETURNING EXTRACT(EPOCH FROM ai_created_at - scans.completed_at)::double precision AS ready_seconds
      `, [id, report, source, model, PROMPT_VERSION]);
      if (!result.rowCount && !(await load(id)).ready) throw new Error('AI report was not saved');
      return result.rows[0]?.ready_seconds ?? undefined;
    },
  };
}
