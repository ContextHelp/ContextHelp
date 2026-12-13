import type { JobStatus } from '../api/types';
import { GRANT_DENIED, SERVER_CHANGED } from '../models/captures';
import type { CaptureState, CaptureSummary, ServerCapture } from './source';

/** What a row offers: retry for failed or refused, resend and discard for held. */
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
  /** When it was captured (RFC 3339). */
  at: string;
  actions: RecentAction[];
}

/**
 * Local captures only. A capture refused before it had content (site
 * access not granted) has nothing to send, so no retry.
 */
function actionsOf(c: CaptureSummary, state: CaptureState): RecentAction[] {
  if (state === 'held') return ['resend', 'discard'];
  if ((state === 'failed' || state === 'rejected') && c.error !== GRANT_DENIED) return ['retry'];
  return [];
}

/** A server job's status as a capture state. */
function stateOf(status: JobStatus): CaptureState {
  switch (status) {
    case 'completed':
      return 'done';
    case 'failed':
    case 'cancelled':
      return 'failed';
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
    row.actions = actionsOf(c, row.state);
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
      actions: [],
    });
  }
  return rows.sort(newestFirst).slice(0, limit);
}
