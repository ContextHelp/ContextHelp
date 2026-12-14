/**
 * The page-captures lookup (S-14) on the worker's side: rows turned into
 * the highlights a content script gets to paint, and the cache that keeps
 * them for a while (FR-21).
 *
 * The cache lives in the worker's memory, not IndexedDB: the rows carry
 * the owner's notes and stances, which stay off disk; losing them when the
 * worker is evicted costs one lookup on the next page load.
 */
import type { PageCaptureRow, StanceChange } from '../api/types';
import {
  PAINT_MAX_BYTES,
  PAINT_MAX_DATE_CHARS,
  PAINT_MAX_HIGHLIGHTS,
  PAINT_MAX_ID_CHARS,
  PAINT_MAX_NOTE_CHARS,
  type PaintHighlight,
} from '../content/repaint/request';
import { ANCHOR_CONTEXT } from '../content/selection';
import { isStanceValue, type Stance } from './captures';
import { MAX_ANCHOR_EXACT_BYTES, codePoints, utf8Bytes } from './selection-draft';

/** How long a page's highlights are kept (FR-21). */
export const PAGE_CAPTURES_TTL_MS = 10 * 60_000;

const tail = (s: string, n: number) => Array.from(s).slice(-n).join('');
const head = (s: string, n: number) => Array.from(s).slice(0, n).join('');
const isText = (v: unknown, max: number): v is string => typeof v === 'string' && codePoints(v) <= max;

/** A note cut to what the hover card shows. */
function cutNote(note: string): string {
  return codePoints(note) <= PAINT_MAX_NOTE_CHARS ? note : `${head(note, PAINT_MAX_NOTE_CHARS - 1)}…`;
}

/**
 * The stance before the current one, and when it was set: from the last
 * change, dated by the change that set it (else by the last change).
 */
function previousOf(history: StanceChange[] | undefined): PaintHighlight['previous'] {
  if (!Array.isArray(history) || history.length === 0) return undefined;
  const last = history[history.length - 1];
  const prev = last?.previous;
  if (!isStanceValue(prev)) return undefined;
  const set = [...history.slice(0, -1)].reverse().find((c) => c?.next === prev);
  const at = set?.changed_at ?? last.changed_at;
  return isText(at, PAINT_MAX_DATE_CHARS) ? { stance: prev, at } : undefined;
}

/** A row as a highlight, every field bounded; null for a row that cannot be painted. */
function toHighlight(row: PageCaptureRow): PaintHighlight | null {
  if (typeof row !== 'object' || row === null) return null;
  const { object_id: id, anchor, created_at: capturedAt } = row;
  if (!isText(id, PAINT_MAX_ID_CHARS) || id === '') return null;
  if (typeof anchor !== 'object' || anchor === null) return null;
  const { exact, prefix, suffix } = anchor;
  if (typeof exact !== 'string' || exact.trim() === '' || utf8Bytes(exact) > MAX_ANCHOR_EXACT_BYTES) return null;
  if (!isText(capturedAt, PAINT_MAX_DATE_CHARS)) return null;
  const stance: Stance | null = row.stance === undefined || row.stance === null ? null : row.stance;
  if (stance !== null && !isStanceValue(stance)) return null;
  const h: PaintHighlight = {
    id,
    anchor: {
      exact,
      prefix: tail(typeof prefix === 'string' ? prefix : '', ANCHOR_CONTEXT),
      suffix: head(typeof suffix === 'string' ? suffix : '', ANCHOR_CONTEXT),
    },
    stance,
    note: typeof row.note === 'string' ? cutNote(row.note) : '',
    capturedAt,
  };
  const previous = previousOf(row.stance_history);
  if (previous) h.previous = previous;
  return h;
}

/**
 * A page's highlights as the worker keeps them: what is sent to paint,
 * and what is not shown because of the message limit, so the side panel
 * can say so ("not shown (limit)") instead of losing them.
 */
export type PageHighlights = {
  /** At most 500, within 1 MiB with the URL, in the server's order (oldest first). */
  highlights: PaintHighlight[];
  /** Ids of paintable rows past either limit, in order. */
  overLimit: string[];
  /** The server holds more highlights than its first page (S-14 answer's `next_cursor` not null). */
  truncated: boolean;
  /**
   * Ids of highlights answered without the owner's fields (no `stance`
   * key): someone else's capture, which counts toward no stance value.
   */
  notOwn: string[];
};

/**
 * The highlights for `url` from the lookup's rows: rows that cannot be
 * painted dropped, at most 500 highlights and as many as fit in a 1 MiB
 * paint request, in the server's order (oldest first). Once one does not
 * fit, it and every later paintable row are over the limit.
 */
export function pageHighlights(url: string, rows: readonly PageCaptureRow[], truncated = false): PageHighlights {
  const highlights: PaintHighlight[] = [];
  const overLimit: string[] = [];
  const notOwn: string[] = [];
  const seen = new Set<string>();
  // `{"url":…,"highlights":[]}` plus one comma per highlight after the first.
  let bytes = utf8Bytes(JSON.stringify({ url, highlights: [] }));
  for (const row of rows) {
    const h = toHighlight(row);
    if (!h || seen.has(h.id)) continue;
    seen.add(h.id);
    const size = utf8Bytes(JSON.stringify(h)) + (highlights.length > 0 ? 1 : 0);
    if (overLimit.length > 0 || highlights.length >= PAINT_MAX_HIGHLIGHTS || bytes + size > PAINT_MAX_BYTES) {
      overLimit.push(h.id);
      continue;
    }
    bytes += size;
    highlights.push(h);
    // The owner gets `stance` on every row, null when none (S-14). Display
    // only: the server is the boundary (S-10, S-14) and sends no `stance`
    // on another owner's row; a row with one is shown as the caller's own.
    if (!('stance' in row)) notOwn.push(h.id);
  }
  return { highlights, overLimit, truncated, notOwn };
}

interface Entry {
  page: PageHighlights;
  fetchedAt: number;
}

/** The page's highlights per server origin and canonical URL, for 10 minutes, in memory. */
export class PageCapturesCache {
  private readonly entries = new Map<string, Entry>();
  private readonly now: () => number;

  constructor({ now = () => Date.now() }: { now?: () => number } = {}) {
    this.now = now;
  }

  fresh(serverOrigin: string, url: string): PageHighlights | null {
    const key = JSON.stringify([serverOrigin, url]);
    const e = this.entries.get(key);
    if (!e) return null;
    if (this.now() - e.fetchedAt >= PAGE_CAPTURES_TTL_MS) {
      this.entries.delete(key);
      return null;
    }
    return e.page;
  }

  put(serverOrigin: string, url: string, page: PageHighlights): void {
    this.entries.set(JSON.stringify([serverOrigin, url]), { page, fetchedAt: this.now() });
  }

  /** Drop `url` on every server; whether anything was dropped. */
  invalidate(url: string): boolean {
    let dropped = false;
    for (const key of [...this.entries.keys()]) {
      if ((JSON.parse(key) as [string, string])[1] === url) dropped = this.entries.delete(key) || dropped;
    }
    return dropped;
  }

  /** Drop every page listing `objectId`, painted or over the limit; the URLs dropped. */
  invalidateObject(objectId: string): string[] {
    const urls: string[] = [];
    for (const [key, e] of [...this.entries]) {
      if (e.page.highlights.some((h) => h.id === objectId) || e.page.overLimit.includes(objectId)) {
        this.entries.delete(key);
        urls.push((JSON.parse(key) as [string, string])[1]);
      }
    }
    return urls;
  }

  clear(): void {
    this.entries.clear();
  }

  size(): number {
    return this.entries.size;
  }
}
