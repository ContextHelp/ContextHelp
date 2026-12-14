/**
 * What the worker hands the content script to repaint a page (FR-21): the
 * page's highlights with their anchors and what the hover card shows,
 * nothing else. Bounded: the worker cuts what it sends to these limits,
 * and the script checks them again, since the request lands in a process
 * the page shares.
 */
import { MAX_ANCHOR_EXACT_BYTES, codePoints, utf8Bytes } from '../../models/selection-draft';
import { isStance, type Stance } from '../../ui/stance';
import { ANCHOR_CONTEXT, type QuoteAnchor } from '../selection';

/** Highlights per request: the most the page-captures lookup answers. */
export const PAINT_MAX_HIGHLIGHTS = 500;
/** A highlight's id (the object id). */
export const PAINT_MAX_ID_CHARS = 64;
/** The note the hover card shows, in characters; a longer one is cut with "…". */
export const PAINT_MAX_NOTE_CHARS = 1000;
/** A timestamp (RFC 3339). */
export const PAINT_MAX_DATE_CHARS = 40;
/** The page URL: the lookup's own `source` limit. */
export const PAINT_MAX_URL_BYTES = 8 * 1024;
/** The whole request, JSON-encoded, in UTF-8 bytes. */
export const PAINT_MAX_BYTES = 1024 * 1024;

// Type aliases, not interfaces: they cross the message bus.
export type PaintHighlight = {
  /** The capture's object id. */
  id: string;
  anchor: QuoteAnchor;
  /** Null: none, or a viewer's row, which carries none. */
  stance: Stance | null;
  /** Empty: none, or a viewer's row. */
  note: string;
  capturedAt: string;
  /** The stance before the current one, and when it was set. */
  previous?: { stance: Stance; at: string };
};

export type PaintRequest = {
  /** The page the highlights belong to, canonical; the script paints only on that page. */
  url: string;
  highlights: PaintHighlight[];
};

/** Ids only, never page text: what was painted and what did not resolve. */
export type PaintResult = { painted: string[]; missing: string[] };

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null;

function text(v: unknown, what: string, max: number, { empty = true } = {}): string {
  if (typeof v !== 'string' || codePoints(v) > max || (!empty && v.trim() === '')) {
    throw new TypeError(`paint: invalid ${what}`);
  }
  return v;
}

function checkAnchor(v: unknown): QuoteAnchor {
  if (!isObject(v)) throw new TypeError('paint: invalid anchor');
  const exact = text(v.exact, 'anchor', MAX_ANCHOR_EXACT_BYTES, { empty: false });
  if (utf8Bytes(exact) > MAX_ANCHOR_EXACT_BYTES) throw new TypeError('paint: invalid anchor');
  return { exact, prefix: text(v.prefix, 'anchor', ANCHOR_CONTEXT), suffix: text(v.suffix, 'anchor', ANCHOR_CONTEXT) };
}

function checkHighlight(v: unknown): PaintHighlight {
  if (!isObject(v)) throw new TypeError('paint: invalid highlight');
  if (v.stance !== null && !isStance(v.stance)) throw new TypeError('paint: invalid stance');
  const h: PaintHighlight = {
    id: text(v.id, 'id', PAINT_MAX_ID_CHARS, { empty: false }),
    anchor: checkAnchor(v.anchor),
    stance: v.stance,
    note: text(v.note, 'note', PAINT_MAX_NOTE_CHARS),
    capturedAt: text(v.capturedAt, 'date', PAINT_MAX_DATE_CHARS),
  };
  if (v.previous !== undefined) {
    const p = v.previous;
    if (!isObject(p) || !isStance(p.stance)) throw new TypeError('paint: invalid previous stance');
    h.previous = { stance: p.stance, at: text(p.at, 'date', PAINT_MAX_DATE_CHARS) };
  }
  return h;
}

/**
 * The request as the content script may act on it; `TypeError` for
 * anything malformed or over a limit, so nothing of it is painted.
 */
export function checkPaintRequest(data: unknown): PaintRequest {
  if (!isObject(data) || !Array.isArray(data.highlights)) throw new TypeError('paint: invalid request');
  const url = text(data.url, 'url', PAINT_MAX_URL_BYTES, { empty: false });
  if (utf8Bytes(url) > PAINT_MAX_URL_BYTES) throw new TypeError('paint: invalid url');
  if (data.highlights.length > PAINT_MAX_HIGHLIGHTS) throw new TypeError('paint: too many highlights');
  const highlights = data.highlights.map(checkHighlight);
  if (new Set(highlights.map((h) => h.id)).size !== highlights.length) throw new TypeError('paint: duplicate id');
  const req = { url, highlights };
  if (utf8Bytes(JSON.stringify(req)) > PAINT_MAX_BYTES) throw new TypeError('paint: request too large');
  return req;
}
