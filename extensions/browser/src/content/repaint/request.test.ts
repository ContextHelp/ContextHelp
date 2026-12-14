/** @jest-environment node */
/**
 * The content script's check of a paint request. The worker bounds what it
 * sends; the script checks again before it touches the page, and refuses
 * the whole request when anything is off.
 */
import { MAX_ANCHOR_EXACT_BYTES } from '../../models/selection-draft';
import {
  PAINT_MAX_BYTES,
  PAINT_MAX_HIGHLIGHTS,
  PAINT_MAX_NOTE_CHARS,
  checkPaintRequest,
  type PaintHighlight,
  type PaintRequest,
} from './request';

const H: PaintHighlight = {
  id: 'o1',
  anchor: { exact: 'quote', prefix: 'before ', suffix: ' after' },
  stance: 'agree',
  note: 'mine',
  capturedAt: '2026-11-03T09:01:00Z',
  previous: { stance: 'neutral', at: '2026-11-02T09:01:00Z' },
};
const req = (highlights: unknown[], url: unknown = 'https://example.com/a') => ({ url, highlights });

describe('checkPaintRequest', () => {
  it('passes a well-formed request through unchanged, extra keys dropped', () => {
    const ok: PaintRequest = req([H, { ...H, id: 'o2', stance: null, note: '', previous: undefined }]) as PaintRequest;
    const out = checkPaintRequest({ ...ok, extra: 1, highlights: ok.highlights.map((h) => ({ ...h, more: 'x' })) });
    expect(out.highlights[0]).toEqual(H);
    expect(out.highlights[1]).toEqual({ id: 'o2', anchor: H.anchor, stance: null, note: '', capturedAt: H.capturedAt });
    expect(out).not.toHaveProperty('extra');
  });

  it.each([
    ['not an object', null],
    ['no url', { highlights: [] }],
    ['url too long', req([], 'https://e.x/' + 'a'.repeat(9000))],
    ['highlights not a list', { url: 'https://e.x/', highlights: {} }],
    ['too many', req(Array.from({ length: PAINT_MAX_HIGHLIGHTS + 1 }, (_, i) => ({ ...H, id: `o${i}` })))],
    ['no id', req([{ ...H, id: '' }])],
    ['long id', req([{ ...H, id: 'x'.repeat(65) }])],
    ['unknown stance', req([{ ...H, stance: 'maybe' }])],
    ['empty quote', req([{ ...H, anchor: { exact: '', prefix: '', suffix: '' } }])],
    ['quote over the limit', req([{ ...H, anchor: { ...H.anchor, exact: 'x'.repeat(MAX_ANCHOR_EXACT_BYTES + 1) } }])],
    ['context over 32', req([{ ...H, anchor: { ...H.anchor, prefix: 'p'.repeat(33) } }])],
    ['note too long', req([{ ...H, note: 'n'.repeat(PAINT_MAX_NOTE_CHARS + 1) }])],
    ['bad date', req([{ ...H, capturedAt: 7 }])],
    ['bad previous', req([{ ...H, previous: { stance: 'maybe', at: 'x' } }])],
    ['duplicate id', req([H, H])],
    ['over 1 MiB', req(Array.from({ length: 80 }, (_, i) => ({ ...H, id: `o${i}`, anchor: { ...H.anchor, exact: 'x'.repeat(MAX_ANCHOR_EXACT_BYTES) } })))],
  ])('refuses %s', (_, bad) => {
    expect(() => checkPaintRequest(bad)).toThrow(TypeError);
  });

  it('the byte cap is the whole message', () => {
    expect(PAINT_MAX_BYTES).toBe(1024 * 1024);
  });
});
