import { Job, type BackoffPolicy, type JobConstructor } from '@exo/jobs';
import type { ApiClient } from '../api/client';
import { Rejected, Unauthorized, Unreachable } from '../api/errors';
import type {
  CaptureBase,
  CaptureElementRequest,
  CaptureItemRequest,
  CapturePageRequest,
  CaptureSelectionRequest,
  InboxRequest,
} from '../api/types';
import { sameOrigin } from '../env/server-url.ts';
import { ElementNotSendable, elementContents, NOT_DUE, SERVER_CHANGED, TRY_FAILED, type Capture, type CaptureStore } from '../models/captures';
import {
  CAPTURE_OFF,
  CaptureOff,
  checkDomain,
  linkAllowed,
  REDACTED_LISTS,
  REDACTED_TEXT,
  redactFields,
  redactor,
  selectorRedactor,
  type OutboundRules,
} from '../models/outbound';
import { isPositionSelector } from '../models/selection-draft';
import { SettingsUnavailable } from '../models/settings';
import { redactQueryValues } from '../url/list-query';
import { CAPTURE_BACKOFF, retryAfterDelay } from './retry-delay';

/** Why a capture waits when the server was not reached (network, timeout): Recent's words. */
export const UNREACHABLE = 'server unreachable';

/**
 * A user's Retry of a queued capture did not send it: its next try was not
 * due (`tried` false: nothing was sent) or it ran and failed. The capture
 * stays queued (or, out of attempts, failed). `kind` survives extension
 * messaging; the message is one of the fixed texts.
 */
export class NotSent extends Error {
  readonly kind = 'not-sent' as const;
  override readonly name = 'NotSent';
  constructor(readonly tried: boolean) {
    super(tried ? TRY_FAILED : NOT_DUE);
  }
}

/** Registry and queue key. Set as the class name too, so minified builds keep it. */
export const CAPTURE_SUBMIT = 'capture.submit';

export interface CaptureSubmitPayload {
  captureId: string;
}

/** What capture submit and the job poll call on the server. */
export type CaptureClient = Pick<ApiClient, 'capturePage' | 'captureSelection' | 'captureElement' | 'captureItem' | 'inbox' | 'job'>;

/** The configured server, a client for it and the outbound rules, read together. */
export interface CaptureConnection {
  serverUrl: string;
  api: CaptureClient;
  /** Domain lists and redaction, applied to every attempt. */
  rules: OutboundRules;
}

export interface CaptureSubmitDeps {
  captures: CaptureStore;
  /**
   * Resolved per attempt: a new token applies to the next try; a new
   * server origin holds the capture instead of sending it there.
   */
  connect: () => CaptureConnection | Promise<CaptureConnection>;
  /** Clock for a Retry-After given as a date. Default Date.now. */
  now?: () => number;
}

export type CaptureRequest =
  | { method: 'capturePage'; body: CapturePageRequest }
  | { method: 'captureSelection'; body: CaptureSelectionRequest }
  | { method: 'captureElement'; body: CaptureElementRequest }
  | { method: 'captureItem'; body: CaptureItemRequest }
  | { method: 'inbox'; body: InboxRequest };

/**
 * Whether a selection's text-quote anchor goes into its request body. Off
 * until selection capture with anchors ships (ADR-092 rule 19): anchors are
 * staged and pass the outbound redaction, but no request carries them.
 * Turning it on needs its own gate. This constant is the only switch.
 */
export const SEND_ANCHORS = false;

/**
 * Whether capture bodies carry `suggestions_feedback`. Off: on Firefox the
 * decisions are `technicalAndInteraction` data, sent only while the user
 * has granted that optional type, and Exo cannot report the grant yet
 * (ADR-092 rule 29); until it can, neither build sends them. Decisions are
 * still staged with the capture. This constant is the only switch.
 */
export const SEND_SUGGESTIONS_FEEDBACK = false;

/** auth_state of every capture: the extension cannot tell a page's sign-in state (no cookies). */
export const AUTH_STATE = 'unknown';

export interface CaptureRequestOptions {
  /** Defaults to SEND_ANCHORS. */
  anchors?: boolean;
  /** Defaults to SEND_SUGGESTIONS_FEEDBACK. */
  suggestionsFeedback?: boolean;
}

/** The API call a capture maps to; empty optional fields are omitted. */
export function captureRequest(
  c: Capture,
  body: string,
  { anchors = SEND_ANCHORS, suggestionsFeedback = SEND_SUGGESTIONS_FEEDBACK }: CaptureRequestOptions = {},
): CaptureRequest {
  const hints = c.hints.length ? { hints: c.hints } : {};
  const mentions = c.mentions.length ? { mentions: c.mentions } : {};
  const profile = c.profile ? { profile: c.profile } : {};
  const stance = c.stance ? { stance: c.stance } : {};
  // The inbox takes no feedback: a note's decisions are not reported.
  const feedback = suggestionsFeedback && c.suggestionsFeedback?.length ? { suggestions_feedback: c.suggestionsFeedback } : {};
  if (c.kind === 'note') {
    return {
      method: 'inbox',
      body: {
        content: body,
        source: c.url,
        ...(c.note ? { inbox_note: c.note } : {}),
        ...hints,
        ...mentions,
        ...profile,
        ...stance,
        idempotency_key: c.idempotencyKey,
      },
    };
  }
  if (c.kind === 'item') {
    // No url, title, source_key or attach_to: an item is keyed on its source and linked into its list.
    const fields = c.fields && Object.keys(c.fields).length ? { fields: { ...c.fields } } : {};
    const list = c.listRef ?? { url: c.url, pages: [c.url] };
    return {
      method: 'captureItem',
      body: {
        content: body,
        ...(c.sourceKey ? { source: c.sourceKey } : {}),
        ...fields,
        list: { url: list.url, ...(list.query ? { query: list.query } : {}), pages: [...list.pages] },
        ...hints,
        ...mentions,
        ...(c.note ? { note: c.note } : {}),
        ...profile,
        ...stance,
        ...(c.pipeline ? { pipeline: c.pipeline } : {}),
        ...feedback,
        auth_state: AUTH_STATE,
        idempotency_key: c.idempotencyKey,
        ...(c.sittingId ? { sitting_id: c.sittingId } : {}),
      },
    };
  }
  const base: CaptureBase = {
    url: c.url,
    title: c.title,
    ...hints,
    ...mentions,
    ...(c.note ? { note: c.note } : {}),
    ...(c.stance ? { stance: c.stance } : {}),
    ...profile,
    ...stance,
    ...(c.pipeline ? { pipeline: c.pipeline } : {}),
    ...feedback,
    auth_state: AUTH_STATE,
    ...(c.attachTo ? { attach_to: c.attachTo } : {}),
    source_key: c.sourceKey,
    idempotency_key: c.idempotencyKey,
    ...(c.sittingId ? { sitting_id: c.sittingId } : {}),
  };
  switch (c.kind) {
    case 'page':
      return { method: 'capturePage', body: { ...base, content: body } };
    case 'selection': {
      const anchor = anchors && c.anchor ? { anchor: { ...c.anchor } } : {};
      return { method: 'captureSelection', body: { ...base, selection: body, ...anchor } };
    }
    case 'element': {
      const selectors = c.selectors ?? [];
      // Checked again as it goes: a selector of any other shape could carry a page value.
      if (!selectors.every(isPositionSelector)) throw new ElementNotSendable('selector is not tags and positions only');
      const contents = elementContents(selectors, body);
      return { method: 'captureElement', body: { ...base, elements: selectors.map((selector, i) => ({ selector, content: contents[i] })) } };
    }
  }
}

/**
 * The request checked and redacted for sending: `CaptureOff` when the
 * domain lists refuse the page or an item's link (its host, kept when the
 * link was too long to send), then title, note, hints, mentions, the
 * captured text, an anchor and a list's detected query redacted. URLs are
 * checked, not redacted, but for a list's: the search text in `list.url`
 * and each of `list.pages` is redacted as `list.query` is
 * (`redactQueryValues`), so it never goes out in clear in one field and
 * redacted in another. The server keys the list on the sent url and query:
 * the same list page under the same redaction rules stays one list.
 */
export function outboundCapture(
  c: Capture,
  body: string,
  rules: OutboundRules,
  opts: CaptureRequestOptions = {},
): CaptureRequest {
  checkDomain(c.url, rules);
  if (c.kind === 'item') {
    const links = [c.sourceKey, c.fields?.link ?? '', c.linkHost ? `https://${c.linkHost}/` : ''];
    if (!links.every((l) => linkAllowed(l, rules))) throw new CaptureOff();
  }
  const req = captureRequest(c, body, opts);
  const r = redactor(rules);
  const text = redactFields(req.body, REDACTED_TEXT, REDACTED_LISTS, r);
  const out = { ...req, body: redactFields(text, ['elements.selector'], [], selectorRedactor(rules)) } as CaptureRequest;
  if (out.method !== 'captureItem') return out;
  const { list } = out.body;
  const pages = list.pages ? { pages: list.pages.map((p) => redactQueryValues(p, r)) } : {};
  return { ...out, body: { ...out.body, list: { ...list, url: redactQueryValues(list.url, r), ...pages } } };
}

/** `error` of a capture whose `attach_to` names an object the caller cannot see, or none. */
export const ATTACH_NOT_FOUND =
  'The capture you chose to add to is gone or not shared with you, so nothing was saved. Clip again as a new capture.';
/** `error` of an element capture that cannot go as kept (`ElementNotSendable`): it is settled, not retried. */
export const ELEMENT_UNSENDABLE = 'This element capture cannot be sent as it was kept, so nothing was saved. Pick the elements again.';
/** `error` of a capture whose `attach_to` names a list object (lists gain members only by item capture). */
export const ATTACH_LIST = 'A list cannot take this capture, so nothing was saved. Clip again as a new capture.';

/** What a rejected capture records: the attach refusals in words, else the server message. */
function rejectionText(c: Capture, e: Rejected): string {
  if (!c.attachTo) return e.message;
  if (e.status === 404) return ATTACH_NOT_FOUND;
  if (e.status === 400 && e.code === 'INVALID_REQUEST' && /attach_to names a list/.test(e.message)) return ATTACH_LIST;
  return e.message;
}

/**
 * One submit attempt. Unreachable, 5xx and anything unexpected are rethrown
 * so the job runtime retries; 401 and other 4xx settle the capture and
 * return. A capture that is no longer queued (sent by an earlier run of an
 * at-least-once job, discarded, requeued elsewhere) is left alone. One
 * staged for another server than the configured one is held, not sent.
 * One from a page the domain lists refuse is rejected, not sent. While a
 * setting the send depends on cannot be read, it is held with that reason.
 */
export async function submitCapture({ captures, connect }: CaptureSubmitDeps, captureId: string): Promise<void> {
  const capture = await captures.get(captureId);
  if (capture?.state !== 'queued') return;
  const body = await captures.body(captureId);
  if (body === null) {
    await captures.transition(captureId, 'failed', { error: 'capture body missing' });
    return;
  }

  let conn: CaptureConnection;
  try {
    conn = await connect();
  } catch (e) {
    // A setting the send depends on cannot be read: held with the fixed reason, nothing sent.
    if (!(e instanceof SettingsUnavailable)) throw e;
    await captures.transition(captureId, 'held', { error: e.message });
    return;
  }
  const { serverUrl, api, rules } = conn;
  if (!sameOrigin(capture.serverOrigin, serverUrl)) {
    await captures.transition(captureId, 'held', { error: SERVER_CHANGED });
    return;
  }

  let req: CaptureRequest;
  try {
    req = outboundCapture(capture, body, rules);
  } catch (e) {
    if (e instanceof ElementNotSendable) {
      await captures.transition(captureId, 'rejected', { error: ELEMENT_UNSENDABLE });
      return;
    }
    if (!(e instanceof CaptureOff)) throw e;
    await captures.transition(captureId, 'rejected', { error: CAPTURE_OFF });
    return;
  }
  try {
    if (req.method === 'inbox') {
      const obj = await api.inbox(req.body);
      await captures.transition(captureId, 'done', { objectId: obj.id, error: undefined });
      return;
    }
    if (req.method === 'captureItem') {
      const r = await api.captureItem(req.body);
      // 200: an item already stored under its source; nothing was enqueued.
      if (!r.job_id && r.object_id) {
        await captures.transition(captureId, 'done', { objectId: r.object_id, error: undefined });
        return;
      }
      await captures.transition(captureId, 'sent', { jobId: r.job_id, error: undefined });
      return;
    }
    const { job_id } = await callCapture(api, req);
    await captures.transition(captureId, 'sent', { jobId: job_id, error: undefined });
  } catch (e) {
    if (e instanceof Unauthorized) {
      await captures.transition(captureId, 'unauthorized', { error: e.message });
      return;
    }
    if (e instanceof Rejected) {
      await captures.transition(captureId, 'rejected', { error: rejectionText(capture, e) });
      return;
    }
    // Kept for the outbox: why the capture is still waiting, and why it failed. A server not
    // reached reads as Recent shows it, without the transport's reason.
    await captures.recordError(captureId, e instanceof Unreachable ? UNREACHABLE : e instanceof Error ? e.message : String(e));
    throw e;
  }
}

function callCapture(api: CaptureClient, req: Exclude<CaptureRequest, { method: 'inbox' | 'captureItem' }>) {
  switch (req.method) {
    case 'capturePage':
      return api.capturePage(req.body);
    case 'captureSelection':
      return api.captureSelection(req.body);
    case 'captureElement':
      return api.captureElement(req.body);
  }
}

/**
 * Submit one capture. ADR-092 rule 27: at most 8 attempts. Between them,
 * a full-jitter draw above the 30 s alarm floor from an exponential
 * ceiling of 1 s … 64 s (capped at 5 min), so retry n waits
 * [30 s, 30 s + 2^(n−1) s); a 429 or 503 with Retry-After waits what the
 * server asked instead. The runtime holds every delay to 1 h
 * (retry-delay.ts). When the attempts run out the runtime parks the job as
 * failed and the capture is marked failed (see registry.ts).
 */
export abstract class CaptureSubmit extends Job {
  static readonly tries: number = 8;
  static readonly backoff: BackoffPolicy = CAPTURE_BACKOFF;

  constructor(readonly payload: CaptureSubmitPayload) {
    super(payload);
  }

  protected abstract deps(): CaptureSubmitDeps;

  handle(): Promise<void> {
    return submitCapture(this.deps(), this.payload.captureId);
  }

  /** The server's Retry-After on a 429 or 503; otherwise the class backoff. */
  nextDelay(_failures: number, error: unknown): number | undefined {
    return retryAfterDelay(error, (this.deps().now ?? Date.now)());
  }
}

export type CaptureSubmitClass = JobConstructor<CaptureSubmit> & (new (payload: CaptureSubmitPayload) => CaptureSubmit);

/** The job class bound to its dependencies, named `capture.submit`. */
export function captureSubmitJob(deps: CaptureSubmitDeps): CaptureSubmitClass {
  class BoundCaptureSubmit extends CaptureSubmit {
    protected deps(): CaptureSubmitDeps {
      return deps;
    }
  }
  Object.defineProperty(BoundCaptureSubmit, 'name', { value: CAPTURE_SUBMIT });
  return BoundCaptureSubmit;
}

/** The capture a queued job record is about, if it is a capture.submit record. */
export function captureIdOf(record: { class: string; args: readonly unknown[] }): string | undefined {
  if (record.class !== CAPTURE_SUBMIT) return undefined;
  const id = (record.args[0] as Partial<CaptureSubmitPayload> | undefined)?.captureId;
  return typeof id === 'string' ? id : undefined;
}
