import type { JobStatus } from '../api/types';
import { GRANT_DENIED, SERVER_CHANGED } from '../models/captures';
import type { CaptureState, CaptureSummary, ServerCapture } from './source';

/**
 * What a row offers: retry for failures and refusals, discard for
 * refusals, server failures and server cancellations, resend and discard
 * for held.
 */
export type RecentAction = 'retry' | 'resend' | 'discard';

/** Rows the Recent view shows. */
export const RECENT_LIMIT = 20;

/** One row of the Recent view: a local capture, or a server job no local capture sent. */
export interface RecentRow {
  /** The capture id, or `job:<id>` for a server-only row. */
  key: string;
  /** Set for local captures only: retry, resend and discard act on it. */
  captureId?: string;
  title: string;
  url: string;
  state: CaptureState;
  objectId?: string;
  /** Origin of the server a local capture was staged for. */
  serverOrigin?: string;
  /** Why it failed or was refused, to show; a held row says its server instead. */
  error?: string;
  /**
   * The server accepted it and its job failed. A retry replays its
   * idempotency key, and the server re-runs a failed job on replay.
   */
  serverFailed?: boolean;
  /** When it was captured (RFC 3339). */
  at: string;
  actions: RecentAction[];
}

/**
 * Local captures only, by their local state. A capture the server failed
 * is retried with its key (the server re-runs it) or discarded. One that
 * failed before the server accepted it (out of attempts) is retried. A
 * capture still sent locally whose job the server list shows finished has
 * nothing to act on until the worker settles it. One the server cancelled
 * is discarded only: the server re-runs failed jobs on replay, not
 * cancelled ones. A refused one is retried or discarded; refused before it
 * had content (site access not granted), it has nothing to send: discard
 * only.
 */
function actionsOf(c: CaptureSummary, row: RecentRow): RecentAction[] {
  if (row.state === 'held') return ['resend', 'discard'];
  if (row.state !== c.state) return [];
  if (row.state === 'cancelled') return ['discard'];
  if (row.state === 'failed') return row.serverFailed ? ['retry', 'discard'] : ['retry'];
  if (row.state === 'rejected') return c.error === GRANT_DENIED ? ['discard'] : ['retry', 'discard'];
  return [];
}

/** A server job's status as a capture state. */
function stateOf(status: JobStatus): CaptureState {
  switch (status) {
    case 'completed':
      return 'done';
    case 'failed':
      return 'failed';
    case 'cancelled':
      return 'cancelled';
    default:
      return 'sent';
  }
}

const titleOf = (title: string, url: string) => title.trim() || url;
const newestFirst = (a: { at: string }, b: { at: string }) => (a.at < b.at ? 1 : a.at > b.at ? -1 : 0);

/**
 * The newest `limit` local captures merged with the server's recent capture
 * jobs. A job a local capture sent folds into that capture's row: while
 * the capture is still `sent` locally, a finished job shows its outcome.
 * Jobs no local capture sent (another device, an earlier install) are rows
 * of their own, with nothing to act on.
 */
export function mergeRecent(local: CaptureSummary[], server: ServerCapture[], limit = RECENT_LIMIT): RecentRow[] {
  const jobs = new Map(server.map((j) => [j.jobId, j]));
  const sentLocally = new Set(local.flatMap((c) => (c.jobId ? [c.jobId] : [])));
  const rows: RecentRow[] = local.map((c) => {
    const row: RecentRow = {
      key: c.id,
      captureId: c.id,
      title: titleOf(c.title, c.url),
      url: c.url,
      state: c.state,
      serverOrigin: c.serverOrigin,
      at: c.createdAt,
      ...(c.objectId ? { objectId: c.objectId } : {}),
      ...(c.error && c.error !== SERVER_CHANGED ? { error: c.error } : {}),
      actions: [],
    };
    const j = c.jobId ? jobs.get(c.jobId) : undefined;
    if (c.state === 'sent' && j && stateOf(j.status) !== 'sent') {
      row.state = stateOf(j.status);
      if (j.objectId) row.objectId = j.objectId;
      if (j.error) row.error = j.error;
    }
    // A failed capture with a job id failed on the server: only a 202 sets it.
    if (row.state === 'failed' && c.jobId) row.serverFailed = true;
    row.actions = actionsOf(c, row);
    return row;
  });
  for (const j of server) {
    if (sentLocally.has(j.jobId)) continue;
    rows.push({
      key: `job:${j.jobId}`,
      title: j.url,
      url: j.url,
      state: stateOf(j.status),
      at: j.createdAt,
      ...(j.objectId ? { objectId: j.objectId } : {}),
      ...(j.error ? { error: j.error } : {}),
      ...(stateOf(j.status) === 'failed' ? { serverFailed: true } : {}),
      actions: [],
    });
  }
  return rows.sort(newestFirst).slice(0, limit);
}
