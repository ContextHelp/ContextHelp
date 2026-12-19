import type { JobStatus } from '../api/types';
import { GRANT_DENIED, SERVER_CHANGED } from '../models/captures';
import type { CaptureState, CaptureSummary, ServerCapture } from './source';

/**
 * What a row offers: retry for failures, refusals and queued captures,
 * discard for refusals, queued captures, server failures and server
 * cancellations, resend and discard for held.
 */
export type RecentAction = 'retry' | 'resend' | 'discard';

/**
 * The three statuses a row shows. sent: the server has it (done, or its
 * job still running). queued: waiting to be sent, whatever it waits for
 * (its turn, a reachable server, a new token, another server). failed:
 * refused, failed or cancelled.
 */
export type RecentStatus = 'sent' | 'queued' | 'failed';

export function statusOf(state: CaptureState): RecentStatus {
  switch (state) {
    case 'done':
    case 'sent':
      return 'sent';
    case 'failed':
    case 'rejected':
    case 'cancelled':
      return 'failed';
    default:
      return 'queued';
  }
}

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
  status: RecentStatus;
  /** What a local capture took; a server-only row does not say. */
  kind?: CaptureSummary['kind'];
  objectId?: string;
  /** Origin of the server a local capture was staged for. */
  serverOrigin?: string;
  /** Why it failed or was refused, to show; a held row says its server instead. */
  error?: string;
  /** Held because the server it was staged for is no longer the saved one. */
  serverChanged?: boolean;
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
 * only. A queued one (waiting for its next try) is tried now or discarded.
 */
function actionsOf(c: CaptureSummary, row: RecentRow): RecentAction[] {
  if (row.state === 'held') return ['resend', 'discard'];
  if (row.state !== c.state) return [];
  if (row.state === 'cancelled') return ['discard'];
  if (row.state === 'queued') return ['retry', 'discard'];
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
      status: statusOf(c.state),
      kind: c.kind,
      serverOrigin: c.serverOrigin,
      at: c.createdAt,
      ...(c.objectId ? { objectId: c.objectId } : {}),
      ...(c.error && c.error !== SERVER_CHANGED ? { error: c.error } : {}),
      ...(c.state === 'held' && c.error === SERVER_CHANGED ? { serverChanged: true } : {}),
      actions: [],
    };
    const j = c.jobId ? jobs.get(c.jobId) : undefined;
    if (c.state === 'sent' && j && stateOf(j.status) !== 'sent') {
      row.state = stateOf(j.status);
      if (j.objectId) row.objectId = j.objectId;
      if (j.error) row.error = j.error;
    }
    row.status = statusOf(row.state);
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
      status: statusOf(stateOf(j.status)),
      at: j.createdAt,
      ...(j.objectId ? { objectId: j.objectId } : {}),
      ...(j.error ? { error: j.error } : {}),
      ...(stateOf(j.status) === 'failed' ? { serverFailed: true } : {}),
      actions: [],
    });
  }
  return rows.sort(newestFirst).slice(0, limit);
}

/** The captures waiting for one other server. */
export interface OtherServerGroup {
  origin: string;
  rows: RecentRow[];
}

/** Recent rows as the view lays them out. */
export interface RecentGroups {
  /** Held for another server, one group per server, in the order their newest row comes. */
  others: OtherServerGroup[];
  /** The rest, captured since the start of the device's day. */
  today: RecentRow[];
  /** The rest, older. */
  earlier: RecentRow[];
}

/**
 * Rows (newest first) split for the view. A held capture staged for a
 * server other than the active one goes in that server's group; with the
 * active server unknown, a capture held because the server changed does.
 * Every other row is the active server's, split at the start of `now`'s
 * local day. Order is kept within each part.
 */
export function groupRecent(rows: readonly RecentRow[], { activeOrigin, now }: { activeOrigin: string | null; now: Date }): RecentGroups {
  const startOfDay = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const byOrigin = new Map<string, RecentRow[]>();
  const today: RecentRow[] = [];
  const earlier: RecentRow[] = [];
  for (const r of rows) {
    const other =
      r.state === 'held' && !!r.serverOrigin && (activeOrigin ? r.serverOrigin !== activeOrigin : r.serverChanged === true);
    if (other) {
      const list = byOrigin.get(r.serverOrigin!) ?? [];
      if (list.length === 0) byOrigin.set(r.serverOrigin!, list);
      list.push(r);
    } else if (Date.parse(r.at) >= startOfDay) today.push(r);
    else earlier.push(r);
  }
  return { others: [...byOrigin].map(([origin, list]) => ({ origin, rows: list })), today, earlier };
}

/**
 * The rows whose title or address holds `query` (trimmed, any case): the
 * local filter of the device's list. A blank query keeps them all.
 */
export function filterRecent(rows: RecentRow[], query: string): RecentRow[] {
  const q = query.trim().toLowerCase();
  if (!q) return rows;
  return rows.filter((r) => r.title.toLowerCase().includes(q) || r.url.toLowerCase().includes(q));
}
