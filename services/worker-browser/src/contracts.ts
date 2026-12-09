import { readFileSync } from 'node:fs';
import { validator } from '@exodus/schemasafe';

export interface Task {
  version: 1;
  scan_id: string;
  kind: 'browser';
  url: string;
  deadline: string;
  attempt: number;
}

export interface Finding {
  id: string;
  severity: 'critical' | 'warning' | 'info' | 'pass';
  title: string;
  evidence?: string;
}

export interface CheckResult {
  status: 'ok' | 'failed' | 'timeout' | 'blocked';
  error?: string;
  blocked_by_bot_protection?: boolean;
  findings: Finding[];
}

export interface Result extends CheckResult {
  version: 1;
  scan_id: string;
  check: 'perf' | 'screenshot';
  duration_ms: number;
}

function loadSchema(name: 'task' | 'result') {
  return JSON.parse(readFileSync(new URL(`../../../contracts/${name}.schema.json`, import.meta.url), 'utf8'));
}

const validateTask = validator(loadSchema('task'));
const validateResult = validator(loadSchema('result'), { jsonCheck: true });

export function parseTask(value: Buffer | null): Task {
  const task = JSON.parse(new TextDecoder('utf-8', { fatal: true }).decode(value ?? undefined));
  if (!validateTask(task) || task.kind !== 'browser' || !Number.isFinite(Date.parse(task.deadline))) {
    throw new Error('Invalid browser task');
  }
  const url = new URL(task.url);
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.port) {
    throw new Error('Invalid browser task URL');
  }
  return { ...task, url: url.href };
}

export function assertResult(result: unknown): void {
  if (!validateResult(result as Parameters<typeof validateResult>[0])) {
    throw new Error('Browser result violates its schema');
  }
}
