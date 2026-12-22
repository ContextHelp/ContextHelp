/** @jest-environment node */
import { NotSent } from '../jobs/capture-submit';
import { GRANT_DENIED, NOT_DUE, TRY_FAILED } from '../models/captures';
import { CaptureOff, CaptureRefused } from '../models/outbound';
import { LimitReached, NotImplemented } from '../services/contracts';
import { describeError } from './errors';

/** What crosses extension messaging: own fields, name and message; no prototype. */
const wire = (e: Error) => JSON.parse(JSON.stringify({ ...e, name: e.name, message: e.message })) as unknown;

describe('describeError: capture refusals, fixed text, no URL', () => {
  const limit = new LimitReached({ ok: false, reason: 'daily-limit', origin: 'https://ctxt.example.test', limit: 500, left: 2 });

  it.each([
    ['LimitReached', limit, 'Daily capture limit reached: 2 of 500 left today. Nothing was sent.'],
    ['CaptureOff', new CaptureOff(), 'Capture is off for this site in Options.'],
    ['CaptureRefused incognito', new CaptureRefused('incognito'), 'Private windows are not captured.'],
    ['CaptureRefused server', new CaptureRefused('server'), 'Pages of your ctxt server are not captured.'],
    ['CaptureRefused scheme', new CaptureRefused('scheme'), 'This page cannot be captured.'],
    ['CaptureRefused origin', new CaptureRefused('origin'), 'The page changed while it was read, so nothing was captured. Clip again.'],
    ['GrantDenied', Object.assign(new Error('access not held'), { name: 'GrantDenied' }), GRANT_DENIED],
    ['NotImplemented', new NotImplemented('capture: content script in tab'), 'This browser cannot capture from the page yet.'],
    ['NotSent, its next try not due', new NotSent(false), NOT_DUE],
    ['NotSent, the try failed', new NotSent(true), TRY_FAILED],
  ])('%s, as thrown and as it arrives over messaging', (_, err, text) => {
    expect(describeError(err)).toBe(text);
    expect(describeError(wire(err))).toBe(text);
    expect(text).not.toMatch(/https?:|example/);
  });

  it('a Retry that did not send says so, never a generic failure', () => {
    expect(NOT_DUE).toMatch(/^Not sent yet/);
    expect(TRY_FAILED).toMatch(/^Not sent/);
    expect(describeError({ kind: 'not-sent', tried: true, message: 'anything else' })).toBe(TRY_FAILED);
  });

  it('a refusal with an unknown reason still reads as a refusal', () => {
    expect(describeError({ name: 'CaptureRefused', reason: 'other' })).toBe('This page cannot be captured.');
  });
});
