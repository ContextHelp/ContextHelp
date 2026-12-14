/** @jest-environment node */
/**
 * The page-captures answer (S-14) as the worker turns it into a paint
 * request: owner fields kept, every size bounded, nothing but what the
 * hover card shows. And the in-memory cache it is kept in (TTL 10 min).
 */
import type { PageCaptureRow } from '../api/types';
import {
  PAINT_MAX_BYTES,
  PAINT_MAX_HIGHLIGHTS,
  PAINT_MAX_NOTE_CHARS,
  checkPaintRequest,
} from '../content/repaint/request';
import { ANCHOR_CONTEXT } from '../content/selection';
import { MAX_ANCHOR_EXACT_BYTES, utf8Bytes } from './selection-draft';
import { PAGE_CAPTURES_TTL_MS, PageCapturesCache, pageHighlights } from './page-captures';

const URL = 'https://example.com/a';

function row(over: Partial<PageCaptureRow> = {}): PageCaptureRow {
  return {
    object_id: 'o1',
    anchor: { exact: 'the retry budget resets', prefix: 'shared by all requests. ', suffix: ' whenever a request' },
    note: 'contradicts the design doc',
    created_at: '2026-11-03T09:01:00Z',
    stance: 'disagree',
    stance_history: [
      { previous: null, next: 'lean-agree', changed_at: '2026-11-03T10:00:00Z', principal: 'owner' },
      { previous: 'lean-agree', next: 'disagree', changed_at: '2026-11-09T10:00:00Z' },
    ],
    ...over,
  };
}

describe('pageHighlights', () => {
  it('keeps what the hover card shows: stance, note, date, previous stance with the date it was set', () => {
    expect(pageHighlights(URL, [row()])).toEqual({
      overLimit: [],
      truncated: false,
      notOwn: [],
      highlights: [
        {
          id: 'o1',
          anchor: { exact: 'the retry budget resets', prefix: 'shared by all requests. ', suffix: ' whenever a request' },
          stance: 'disagree',
          note: 'contradicts the design doc',
          capturedAt: '2026-11-03T09:01:00Z',
          previous: { stance: 'lean-agree', at: '2026-11-03T10:00:00Z' },
        },
      ],
    });
  });

  it('no history, or a first stance only: no previous stance', () => {
    expect(pageHighlights(URL, [row({ stance_history: [] })]).highlights[0]).not.toHaveProperty('previous');
    const first = row({ stance: 'agree', stance_history: [{ previous: null, next: 'agree', changed_at: '2026-11-03T10:00:00Z' }] });
    expect(pageHighlights(URL, [first]).highlights[0]).not.toHaveProperty('previous');
  });

  it('a cleared stance paints as none and still shows what it was', () => {
    const cleared = row({
      stance: null,
      stance_history: [{ previous: 'agree', next: null, changed_at: '2026-11-05T10:00:00Z' }],
    });
    expect(pageHighlights(URL, [cleared]).highlights[0]).toMatchObject({
      stance: null,
      previous: { stance: 'agree', at: '2026-11-05T10:00:00Z' },
    });
  });

  it("a viewer's row (no stance, note or history keys) paints as no stance, no note", () => {
    const viewer = { object_id: 'o2', anchor: row().anchor, created_at: '2026-11-03T09:01:00Z' } as PageCaptureRow;
    expect(pageHighlights(URL, [viewer]).highlights[0]).toEqual({
      id: 'o2',
      anchor: row().anchor,
      stance: null,
      note: '',
      capturedAt: '2026-11-03T09:01:00Z',
    });
  });

  it("marks the rows answered without the owner's fields (someone else's capture) as not the caller's", () => {
    const viewer = { object_id: 'o2', anchor: row().anchor, created_at: '2026-11-03T09:01:00Z' } as PageCaptureRow;
    const ownNone = row({ object_id: 'o3', stance: null, note: '', stance_history: [] });
    expect(pageHighlights(URL, [row(), viewer, ownNone]).notOwn).toEqual(['o2']);
  });

  it('drops rows it cannot paint: no anchor, empty quote, unknown stance, no id', () => {
    const rows = [
      row({ object_id: 'ok' }),
      row({ object_id: 'no-anchor', anchor: undefined as unknown as PageCaptureRow['anchor'] }),
      row({ object_id: 'empty', anchor: { exact: '  ', prefix: '', suffix: '' } }),
      row({ object_id: 'odd', stance: 'maybe' as PageCaptureRow['stance'] }),
      row({ object_id: '' }),
      null as unknown as PageCaptureRow,
    ];
    expect(pageHighlights(URL, rows).highlights.map((h) => h.id)).toEqual(['ok']);
  });

  it('bounds every field: context to the 32 characters a capture keeps, quote to the stored limit, note cut', () => {
    const long = row({
      object_id: 'o1',
      anchor: { exact: 'q', prefix: 'p'.repeat(64) + 'END', suffix: 'START' + 's'.repeat(64) },
      note: 'n'.repeat(PAINT_MAX_NOTE_CHARS + 50),
    });
    const [h] = pageHighlights(URL, [long]).highlights;
    expect(Array.from(h.anchor.prefix)).toHaveLength(ANCHOR_CONTEXT);
    expect(h.anchor.prefix.endsWith('END')).toBe(true);
    expect(Array.from(h.anchor.suffix)).toHaveLength(ANCHOR_CONTEXT);
    expect(h.anchor.suffix.startsWith('START')).toBe(true);
    expect(Array.from(h.note)).toHaveLength(PAINT_MAX_NOTE_CHARS);
    expect(h.note.endsWith('…')).toBe(true);

    const huge = row({ object_id: 'big', anchor: { exact: 'x'.repeat(MAX_ANCHOR_EXACT_BYTES + 1), prefix: '', suffix: '' } });
    expect(pageHighlights(URL, [huge]).highlights).toEqual([]);
  });

  it('at most 500 highlights and 1 MiB per message, oldest first as the server sends them; the rest reported over the limit', () => {
    const many = Array.from({ length: PAINT_MAX_HIGHLIGHTS + 20 }, (_, i) => row({ object_id: `o${i}` }));
    const req = pageHighlights(URL, many);
    expect(req.highlights).toHaveLength(PAINT_MAX_HIGHLIGHTS);
    expect(req.highlights[0].id).toBe('o0');
    expect(req.overLimit).toEqual(Array.from({ length: 20 }, (_, i) => `o${PAINT_MAX_HIGHLIGHTS + i}`));

    const heavy = Array.from({ length: 200 }, (_, i) =>
      row({ object_id: `h${i}`, anchor: { exact: 'x'.repeat(MAX_ANCHOR_EXACT_BYTES), prefix: '', suffix: '' } }),
    );
    const capped = pageHighlights(URL, heavy);
    const sent = { url: URL, highlights: capped.highlights };
    expect(utf8Bytes(JSON.stringify(sent))).toBeLessThanOrEqual(PAINT_MAX_BYTES);
    expect(capped.highlights.length).toBeGreaterThan(0);
    expect(capped.highlights.length).toBeLessThan(200);
    // None dropped silently: what is not sent is reported, in order.
    expect([...capped.highlights.map((h) => h.id), ...capped.overLimit]).toEqual(heavy.map((r) => r.object_id));
    // What the worker sends passes the content script's own check.
    expect(checkPaintRequest(JSON.parse(JSON.stringify(sent)))).toEqual(sent);
  });

  it('rows it cannot paint are not counted over the limit; the server saying more exist is kept', () => {
    const rows = [
      ...Array.from({ length: PAINT_MAX_HIGHLIGHTS }, (_, i) => row({ object_id: `o${i}` })),
      row({ object_id: 'odd', stance: 'maybe' as PageCaptureRow['stance'] }),
      row({ object_id: 'o0' }),
      row({ object_id: 'late' }),
    ];
    const got = pageHighlights(URL, rows, true);
    expect(got.overLimit).toEqual(['late']);
    expect(got.truncated).toBe(true);
    expect(pageHighlights(URL, [row()]).truncated).toBe(false);
  });
});

describe('PageCapturesCache', () => {
  const ORIGIN = 'http://localhost:8080';
  const H = pageHighlights(URL, [row()]);

  it('answers within 10 minutes, then forgets', () => {
    const clock = { t: 0 };
    const cache = new PageCapturesCache({ now: () => clock.t });
    cache.put(ORIGIN, URL, H);
    expect(cache.fresh(ORIGIN, URL)).toEqual(H);
    expect(cache.fresh('http://127.0.0.1:9', URL)).toBeNull();
    clock.t = PAGE_CAPTURES_TTL_MS;
    expect(cache.fresh(ORIGIN, URL)).toBeNull();
    expect(cache.size()).toBe(0);
  });

  it('drops a page, the pages listing an object, or everything', () => {
    const cache = new PageCapturesCache({ now: () => 0 });
    cache.put(ORIGIN, URL, H);
    cache.put(ORIGIN, 'https://example.com/b', { highlights: [], overLimit: [], truncated: false, notOwn: [] });
    cache.put(ORIGIN, 'https://example.com/c', { highlights: [], overLimit: ['o1'], truncated: false, notOwn: [] });
    expect(cache.invalidateObject('o1')).toEqual([URL, 'https://example.com/c']);
    expect(cache.fresh(ORIGIN, URL)).toBeNull();
    expect(cache.invalidate('https://example.com/b')).toBe(true);
    cache.put(ORIGIN, URL, H);
    cache.clear();
    expect(cache.size()).toBe(0);
  });
});
