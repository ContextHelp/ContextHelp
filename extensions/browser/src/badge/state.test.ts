import type { Capture, CaptureState } from '../models/captures';
import { BADGE_COUNT, BADGE_ERROR, BADGE_OFF, BADGE_QUEUED } from '../ui/badge-colors';
import { BADGE_TITLE, badgeStatus, badgeView, LOOKUPS_OFF_TEXT, NO_STATUS } from './state';

function capture(state: CaptureState, serverOrigin = 'http://localhost:8080'): Capture {
  return { state, serverOrigin } as Capture;
}

describe('badge status from the captures', () => {
  it('counts captures waiting to send, per server', () => {
    const s = badgeStatus([
      capture('queued'),
      capture('queued', 'https://work.example'),
      capture('held', 'https://work.example'),
      capture('pending'),
      capture('sent'),
      capture('done'),
      capture('cancelled'),
    ]);
    expect(s.queued).toEqual({ 'http://localhost:8080': 1, 'https://work.example': 2 });
    expect(s.error).toBe(false);
  });

  it.each<CaptureState>(['failed', 'rejected', 'unauthorized'])('a %s capture is an error', (state) => {
    expect(badgeStatus([capture('done'), capture(state)]).error).toBe(true);
  });

  it('a rejected token still counts its captures as queued', () => {
    expect(badgeStatus([capture('unauthorized'), capture('queued')]).queued).toEqual({ 'http://localhost:8080': 2 });
  });

  it('nothing waiting and nothing failed is no status', () => {
    expect(badgeStatus([capture('done'), capture('pending')])).toEqual(NO_STATUS);
  });
});

describe('badge precedence: error > queued > captured count', () => {
  const queued = { queued: { a: 1, b: 1 }, error: false };

  it('an error wins over everything, red "!"', () => {
    const v = badgeView({ status: { queued: { a: 2 }, error: true }, count: 3, lookupsOff: true });
    expect(v).toEqual({ text: '!', ...BADGE_ERROR, title: BADGE_TITLE });
  });

  it('queued wins over the count: amber, across all servers', () => {
    expect(badgeView({ status: queued, count: 3, lookupsOff: false })).toEqual({
      text: '2',
      ...BADGE_QUEUED,
      title: '2 captures queued',
    });
    expect(badgeView({ status: { queued: { a: 1 }, error: false }, count: 0, lookupsOff: true }).title).toBe(
      '1 capture queued',
    );
    // Amber with dark text, not white: the one badge whose text is not white.
    expect(badgeView({ status: queued, count: 0, lookupsOff: false })).toMatchObject({ background: '#e6a100', color: '#2b1b00' });
  });

  it('the captured count shows when nothing is queued and there is no error: green', () => {
    expect(badgeView({ status: NO_STATUS, count: 1, lookupsOff: false })).toEqual({
      text: '1',
      ...BADGE_COUNT,
      title: 'Captured 1 time',
    });
    expect(badgeView({ status: NO_STATUS, count: 4, lookupsOff: false }).title).toBe('Captured 4 times');
  });

  it('lookups off: the grey dash, never a count', () => {
    expect(badgeView({ status: NO_STATUS, count: 3, lookupsOff: true }).text).toBe(LOOKUPS_OFF_TEXT);
    expect(badgeView({ status: NO_STATUS, count: 0, lookupsOff: true })).toEqual({
      text: LOOKUPS_OFF_TEXT,
      ...BADGE_OFF,
      title: BADGE_TITLE,
    });
  });

  it('idle: no badge', () => {
    expect(badgeView({ status: NO_STATUS, count: 0, lookupsOff: false })).toEqual({ text: '', title: BADGE_TITLE });
  });
});

describe('large numbers', () => {
  it('shows 999+ from a thousand on; the tooltip keeps the number', () => {
    const off = { lookupsOff: false };
    expect(badgeView({ status: NO_STATUS, count: 999, ...off }).text).toBe('999');
    expect(badgeView({ status: NO_STATUS, count: 1000, ...off })).toMatchObject({ text: '999+', title: 'Captured 1000 times' });
    expect(badgeView({ status: { queued: { a: 1200 }, error: false }, count: 0, ...off })).toMatchObject({
      text: '999+',
      title: '1200 captures queued',
    });
  });
});
