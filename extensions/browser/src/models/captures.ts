import { defineModel } from '@exo/storage';
import type { SuggestionFeedback } from '../api/types';
import type { StorageAdapter } from '@exo/types';
import { isValidMention } from '../hint';
import { objectSchema } from './schema';
import { ITEM_FIELDS, type ItemFields } from './item-draft';

/** The reader's stance on a capture (ADR-092 rule 16). */
export type Stance = 'agree' | 'lean-agree' | 'neutral' | 'lean-disagree' | 'disagree';

/** Text-quote anchor for repainting a selection: 32 chars of context each side. */
export interface QuoteAnchor {
  exact: string;
  prefix: string;
  suffix: string;
}

export type CaptureKind = 'page' | 'selection' | 'element' | 'item' | 'note';

/**
 * The list an item capture was taken from: the list page's
 * normalized URL, the detected query when the URL has one, and the list
 * pages covered (this page only until select-all across pages walks more).
 */
export interface ListRef {
  url: string;
  query?: string;
  pages: string[];
}

/**
 * pending: staged, never sent. queued: waiting for the submit job.
 * sent: server answered 202 (jobId set). done: object exists.
 * failed: out of attempts, or the server job failed. rejected: 4xx.
 * unauthorized: 401, no further attempts until the token changes.
 * held: the configured server is not the one the capture was staged for;
 * nothing is sent until the user resends it to the new server or discards it.
 * cancelled: the server cancelled the job; a replay of its key would not
 * re-run it (the server re-runs failed jobs only), so it is discarded, never
 * retried.
 */
export type CaptureState =
  | 'pending'
  | 'queued'
  | 'sent'
  | 'done'
  | 'failed'
  | 'rejected'
  | 'unauthorized'
  | 'held'
  | 'cancelled';

/** `error` of a held capture. */
export const SERVER_CHANGED = 'server-changed';

/** `error` of a capture whose server job failed without saying why. */
export const JOB_FAILED = 'The server could not process this capture.';

/** How a server job ended, as the event stream or a job poll reports it. */
export type JobOutcome =
  | { status: 'completed'; objectId?: string }
  | { status: 'failed' | 'cancelled'; error?: string };

/**
 * `error` of a capture refused before it had content: the user did not
 * grant access to the page's site. Fixed text, shown as is.
 */
export const GRANT_DENIED = 'Access to this site was not granted, so nothing was captured. Allow access and clip again.';

/** A user's Retry of a queued capture whose next try is not due (backoff or the server's Retry-After): nothing was sent. */
export const NOT_DUE = 'Not sent yet: the next try is not due. It runs on its own.';
/** A user's Retry of a queued capture: the try ran and did not send it. */
export const TRY_FAILED = 'Not sent: the try failed. The next one runs on its own.';

/** Why a Resend to another server was refused: the stored body was made for the other kind of pipeline. */
export const NEEDS_RECAPTURE = 'This capture was made for another pipeline. Clip the page again.';

/**
 * Resend refused: on the new server the page would go to a repository
 * pipeline when it was stored for a text one, or the reverse, and the
 * stored body cannot be rebuilt. The capture stays held. `kind` survives
 * extension messaging; the message is fixed.
 */
export class ResendNeedsRecapture extends Error {
  readonly kind = 'resend-needs-recapture' as const;
  constructor() {
    super(NEEDS_RECAPTURE);
    this.name = 'ResendNeedsRecapture';
  }
}

/** What a Resend to the server now in effect stamps on a held capture. */
export interface ResendStamp {
  serverUrl: string;
  /** Absent: no profile field (the server's default). */
  profile?: string;
  /** Absent: the server's default pipeline for the kind. */
  pipeline?: string;
  fingerprint: string;
}

export interface Capture {
  id: string;
  /** Client-generated per capture; stable across retries so the server dedupes replays. */
  idempotencyKey: string;
  kind: CaptureKind;
  url: string;
  title: string;
  sourceKey: string;
  fingerprint: string;
  profile?: string;
  hints: string[];
  mentions: string[];
  note?: string;
  stance?: Stance;
  /** Decisions on suggestions made while drafting; posted with the capture body only. */
  suggestionsFeedback?: SuggestionFeedback[];
  anchor?: QuoteAnchor;
  /**
   * Element only: the CSS selectors of the captured elements, in order,
   * 1 to `MAX_CAPTURE_ELEMENTS`. The body holds their contents
   * (`elementBody`), one per selector.
   */
  selectors?: string[];
  /**
   * A pending page capture's blocks included anyway from the ingest preview,
   * as selectors, in the order included; their markdown is in the
   * body. The extension's record only: never posted.
   */
  include?: string[];
  /** An item's mapped fields (title, link, authors, date, summary); item only. */
  fields?: ItemFields;
  /** The list an item came from; item only. */
  listRef?: ListRef;
  /**
   * Host of an item's http(s) link too long to send (no source, no link
   * field): kept only so the domain lists are checked again at send; never
   * sent. Item only.
   */
  linkHost?: string;
  /** Server pipeline named at staging; absent = the server's default for the kind. */
  pipeline?: string;
  attachTo?: string;
  sittingId: string;
  /** Origin of the server the capture was staged for; it is sent there or nowhere. */
  serverOrigin: string;
  state: CaptureState;
  /** Server job id, from the 202 answer. */
  jobId?: string;
  objectId?: string;
  error?: string;
  createdAt: number;
  updatedAt: number;
}

export { MAX_CAPTURE_ELEMENTS } from './selection-draft';

/** An element capture's body: its elements' contents, in the order of its selectors. */
export function elementBody(contents: readonly string[]): string {
  return JSON.stringify(contents);
}

/**
 * An element capture that cannot go as kept: its body does not hold one
 * content per selector (it was kept in an older shape), or a selector is
 * not of the picker's tags-and-positions shape. Settled once, never sent.
 */
export class ElementNotSendable extends Error {
  override readonly name = 'ElementNotSendable';
  constructor(why: string) {
    super(`capture: element ${why}`);
  }
}

/**
 * The contents `elementBody` stored, one per selector; `ElementNotSendable`
 * when the body does not hold exactly that many strings.
 */
export function elementContents(selectors: readonly string[], body: string): string[] {
  let v: unknown;
  try {
    v = JSON.parse(body);
  } catch {
    v = undefined;
  }
  if (!Array.isArray(v) || v.length !== selectors.length || !v.every((x) => typeof x === 'string'))
    throw new ElementNotSendable('body does not match its selectors');
  return v as string[];
}

/** Captured content, kept apart from the metadata so listing the outbox stays cheap. */
export interface CapturePayload {
  id: string;
  body: string;
}

export type NewCapture = Omit<
  Capture,
  'id' | 'idempotencyKey' | 'state' | 'jobId' | 'objectId' | 'error' | 'createdAt' | 'updatedAt'
>;

const EDGES: Record<CaptureState, readonly CaptureState[]> = {
  pending: ['queued'],
  // done straight from queued: an inbox note is stored synchronously (201).
  queued: ['sent', 'done', 'failed', 'rejected', 'unauthorized', 'held'],
  sent: ['done', 'failed', 'cancelled'],
  done: [],
  failed: ['queued'],
  rejected: ['queued'],
  unauthorized: ['queued'],
  held: ['queued'],
  cancelled: [],
};

export class InvalidTransition extends Error {
  constructor(
    readonly from: CaptureState,
    readonly to: CaptureState,
  ) {
    super(`capture: invalid transition ${from} -> ${to}`);
    this.name = 'InvalidTransition';
  }
}

/** Fields a transition may set; identity, key, state and timestamps are not among them. */
export type CapturePatch = Partial<Pick<Capture, 'jobId' | 'objectId' | 'error'>>;

/** The capture moved to `next`, or InvalidTransition. Pure. */
export function transition(capture: Capture, next: CaptureState, patch: CapturePatch, now: number): Capture {
  if (!EDGES[capture.state].includes(next)) throw new InvalidTransition(capture.state, next);
  const { jobId, objectId, error } = patch;
  const out: Capture = { ...capture, state: next, updatedAt: now };
  if ('jobId' in patch) out.jobId = jobId;
  if ('objectId' in patch) out.objectId = objectId;
  if ('error' in patch) out.error = error;
  // structured clone (IndexedDB) keeps explicit undefined; drop it.
  for (const k of ['jobId', 'objectId', 'error'] as const) if (out[k] === undefined) delete out[k];
  return out;
}

// --- validation (Standard Schema, no schema library) ---

const KINDS: readonly string[] = ['page', 'selection', 'element', 'item', 'note'];
const STATES: readonly string[] = Object.keys(EDGES);
const STANCES: readonly string[] = ['agree', 'lean-agree', 'neutral', 'lean-disagree', 'disagree'];

/** Whether `v` is one of the typed stance values. */
export function isStanceValue(v: unknown): v is Stance {
  return typeof v === 'string' && STANCES.includes(v);
}

const str = (v: unknown) => typeof v === 'string';
const optStr = (v: unknown) => v === undefined || str(v);
const strList = (v: unknown) => Array.isArray(v) && v.every(str);
const num = (v: unknown) => typeof v === 'number' && Number.isFinite(v);
const anchor = (v: unknown) =>
  v === undefined ||
  (typeof v === 'object' &&
    v !== null &&
    ['exact', 'prefix', 'suffix'].every((k) => str((v as Record<string, unknown>)[k])));

const itemFields = (v: unknown) =>
  v === undefined ||
  (typeof v === 'object' &&
    v !== null &&
    !Array.isArray(v) &&
    Object.entries(v).every(([k, x]) => (ITEM_FIELDS as readonly string[]).includes(k) && str(x)));
const listRef = (v: unknown) => {
  if (v === undefined) return true;
  if (typeof v !== 'object' || v === null) return false;
  const l = v as Record<string, unknown>;
  return str(l.url) && optStr(l.query) && strList(l.pages);
};

/** At most 100 decisions, each a non-empty value, a tag or mention kind and a decision (server rule). */
export function isFeedbackList(v: unknown): v is SuggestionFeedback[] {
  return (
    Array.isArray(v) &&
    v.length <= 100 &&
    v.every((f: unknown) => {
      const o = f as Record<string, unknown> | null;
      return (
        typeof o === 'object' &&
        o !== null &&
        typeof o.value === 'string' &&
        o.value !== '' &&
        (o.kind === 'tag' || o.kind === 'mention') &&
        typeof o.accepted === 'boolean'
      );
    })
  );
}

const captureSchema = objectSchema<Capture>((c) => {
  const bad: string[] = [];
  for (const k of ['id', 'idempotencyKey', 'url', 'title', 'sourceKey', 'fingerprint', 'sittingId', 'serverOrigin'])
    if (!str(c[k])) bad.push(k);
  for (const k of ['profile', 'note', 'pipeline', 'attachTo', 'linkHost', 'jobId', 'objectId', 'error'])
    if (!optStr(c[k])) bad.push(k);
  for (const k of ['hints', 'mentions']) if (!strList(c[k])) bad.push(k);
  if (c.include !== undefined && !strList(c.include)) bad.push('include');
  if (c.selectors !== undefined && !(strList(c.selectors) && (c.selectors as string[]).length > 0)) bad.push('selectors');
  for (const k of ['createdAt', 'updatedAt']) if (!num(c[k])) bad.push(k);
  if (!KINDS.includes(c.kind as string)) bad.push('kind');
  if (!STATES.includes(c.state as string)) bad.push('state');
  if (c.stance !== undefined && !isStanceValue(c.stance)) bad.push('stance');
  if (!anchor(c.anchor)) bad.push('anchor');
  if (!itemFields(c.fields)) bad.push('fields');
  if (!listRef(c.listRef)) bad.push('listRef');
  if (c.suggestionsFeedback !== undefined && !isFeedbackList(c.suggestionsFeedback)) bad.push('suggestionsFeedback');
  return bad;
});

const payloadSchema = objectSchema<CapturePayload>((p) => (str(p.id) && str(p.body) ? [] : ['body']));

// --- store ---

export interface CaptureStoreOptions {
  /** IndexedDB in the worker; an in-memory adapter in tests. */
  adapter: StorageAdapter;
  now?: () => number;
  newId?: () => string;
  newKey?: () => string;
  /** After every write of a capture record (the toolbar badge reads queued and failed captures). */
  onChange?: () => void;
  /** After a server job moved a capture to done or failed, with the capture as saved. */
  onSettled?: (capture: Capture) => void;
}

const IN_FLIGHT: readonly CaptureState[] = ['queued', 'sent'];

/** The origin of a server URL, or an error naming it. */
export function originOf(serverUrl: string): string {
  try {
    const { origin } = new URL(serverUrl.trim());
    if (origin !== 'null') return origin;
  } catch {
    // fall through
  }
  throw new Error(`capture: invalid server URL ${JSON.stringify(serverUrl)}`);
}

function assertValid(c: Capture): void {
  const r = captureSchema['~standard'].validate(c);
  if (r instanceof Promise || r.issues) {
    const issues = r instanceof Promise ? [] : (r.issues ?? []);
    throw new Error(`capture: ${issues.map((i) => i.message).join(', ') || 'invalid'}`);
  }
}

export function createCaptureStore({
  adapter,
  now = Date.now,
  newId = () => crypto.randomUUID(),
  newKey = () => crypto.randomUUID(),
  onChange = () => undefined,
  onSettled = () => undefined,
}: CaptureStoreOptions) {
  const model = defineModel({ name: 'captures', schema: captureSchema, adapter });
  // Every write goes through here, so onChange misses none.
  const captures = {
    find: (id: string) => model.find(id),
    all: () => model.all(),
    async save(c: Capture): Promise<void> {
      await model.save(c);
      onChange();
    },
    async delete(id: string): Promise<void> {
      await model.delete(id);
      onChange();
    },
  };
  const payloads = defineModel({ name: 'capturePayloads', schema: payloadSchema, adapter });

  // Per capture id: the tail of the work waiting on it.
  const tails = new Map<string, Promise<void>>();

  /**
   * Run `fn` holding every id in `ids`, after whatever already holds one
   * of them. Ids are taken in sorted order, so two holders never wait on
   * each other. Re-entering an id held by the caller would wait forever.
   */
  async function exclusive<T>(ids: string | readonly string[], fn: () => Promise<T>): Promise<T> {
    const releases: (() => void)[] = [];
    try {
      for (const id of [...new Set(typeof ids === 'string' ? [ids] : ids)].sort()) {
        const before = tails.get(id) ?? Promise.resolve();
        let release!: () => void;
        const tail = before.then(() => new Promise<void>((r) => (release = r)));
        tails.set(id, tail);
        await before;
        releases.push(() => {
          release();
          if (tails.get(id) === tail) tails.delete(id);
        });
      }
      return await fn();
    } finally {
      for (const r of releases) r();
    }
  }

  async function drop(id: string, { queued = false }: { queued?: boolean } = {}): Promise<void> {
    const c = await load(id);
    if (IN_FLIGHT.includes(c.state) && !(queued && c.state === 'queued')) {
      throw new Error(`capture: ${id} is in flight (${c.state})`);
    }
    await captures.delete(id);
    await payloads.delete(id);
  }

  async function load(id: string): Promise<Capture> {
    const c = await captures.find(id);
    if (!c) throw new Error(`capture: ${id} not found`);
    return c;
  }

  async function listAll(): Promise<Capture[]> {
    return (await captures.all()).sort((a, b) => a.createdAt - b.createdAt);
  }

  async function waiting(serverOrigin: string): Promise<Capture[]> {
    return (await listAll()).filter((c) => c.state === 'sent' && !!c.jobId && c.serverOrigin === serverOrigin);
  }

  async function move(id: string, next: CaptureState, patch: CapturePatch = {}): Promise<Capture> {
    const c = transition(await load(id), next, patch, now());
    await captures.save(c);
    return c;
  }

  /** Move failed|rejected|unauthorized back to queued; the key stays. */
  async function requeue(id: string, from: readonly CaptureState[]): Promise<Capture> {
    const c = await load(id);
    if (!from.includes(c.state)) throw new InvalidTransition(c.state, 'queued');
    // Refused before it had content: there is nothing to send.
    if (c.error === GRANT_DENIED) throw new Error(`capture: ${GRANT_DENIED}`);
    return move(id, 'queued', { error: undefined });
  }

  return {
    /**
     * Store a new pending capture and its body, bound to its server's
     * origin. Not counted against the daily limit: only submitting counts.
     * Body first: a capture never exists without one.
     */
    async stage(input: NewCapture, body: string): Promise<Capture> {
      const t = now();
      const id = newId();
      const c: Capture = {
        ...input,
        serverOrigin: originOf(input.serverOrigin),
        id,
        idempotencyKey: newKey(),
        state: 'pending',
        createdAt: t,
        updatedAt: t,
      };
      assertValid(c);
      await payloads.save({ id, body });
      await captures.save(c);
      return c;
    },

    /**
     * Record a capture refused before it got its content (`error` says
     * why) as rejected, with an empty body, so the outbox shows the
     * refusal. It is never retried; the user discards it.
     */
    async refuse(input: NewCapture, error: string): Promise<Capture> {
      const t = now();
      const id = newId();
      const c: Capture = {
        ...input,
        serverOrigin: originOf(input.serverOrigin),
        id,
        idempotencyKey: newKey(),
        state: 'rejected',
        error,
        createdAt: t,
        updatedAt: t,
      };
      assertValid(c);
      await payloads.save({ id, body: '' });
      await captures.save(c);
      return c;
    },

    get: (id: string): Promise<Capture | null> => captures.find(id),

    async body(id: string): Promise<string | null> {
      return (await payloads.find(id))?.body ?? null;
    },

    list: listAll,

    transition: move,

    /**
     * A pending capture's hints, mentions and profile, set from its
     * sitting's carry and the target profile before "Capture N" queues it;
     * key, body and fingerprint stay. An empty profile is the server's
     * default. Only while pending; a malformed mention is refused.
     */
    async retarget(id: string, to: Pick<Capture, 'hints' | 'mentions'> & { profile: string }): Promise<Capture> {
      const c = await load(id);
      if (c.state !== 'pending') throw new InvalidTransition(c.state, 'queued');
      for (const m of to.mentions) if (!isValidMention(m)) throw new Error('capture: invalid mention');
      const { profile: _, ...rest } = c;
      const next: Capture = {
        ...rest,
        hints: [...to.hints],
        mentions: [...to.mentions],
        ...(to.profile ? { profile: to.profile } : {}),
        updatedAt: now(),
      };
      assertValid(next);
      await captures.save(next);
      return next;
    },

    /**
     * Include anyway: `selector` joins a pending capture's `include[]` and
     * `body` (the stored body with the block's markdown appended) replaces
     * its body, with the fingerprint for it. Only while pending: once
     * queued the body is what is sent. Body first, then the record read
     * again, so a capture queued in between keeps its state.
     */
    async include(id: string, change: { selector: string; body: string; fingerprint: string }): Promise<Capture> {
      if ((await load(id)).state !== 'pending') throw new InvalidTransition('pending', 'pending');
      const previous = await payloads.find(id);
      await payloads.save({ id, body: change.body });
      const c = await load(id);
      if (c.state !== 'pending') {
        if (previous) await payloads.save(previous);
        throw new InvalidTransition(c.state, 'pending');
      }
      const next: Capture = {
        ...c,
        include: [...(c.include ?? []), change.selector],
        fingerprint: change.fingerprint,
        updatedAt: now(),
      };
      assertValid(next);
      await captures.save(next);
      return next;
    },

    /** Why a queued capture is still waiting (last failed attempt); state unchanged. */
    async recordError(id: string, error: string): Promise<Capture> {
      const c = { ...(await load(id)), error, updatedAt: now() };
      await captures.save(c);
      return c;
    },

    /** User retry of a failed or rejected capture: a new round, same idempotency key. */
    retry: (id: string) => requeue(id, ['failed', 'rejected']),

    /** After the token changed: same key, the server dedupes a replay. */
    requeueUnauthorized: (id: string) => requeue(id, ['unauthorized']),

    /**
     * Bind a held capture to the server now configured and queue it, same
     * key, with the profile, pipeline and fingerprint stamped for that
     * server (never the staged ones copied to another origin), in one save.
     */
    async resend(id: string, stamp: ResendStamp): Promise<Capture> {
      const c = await load(id);
      if (c.state !== 'held') throw new InvalidTransition(c.state, 'queued');
      const { profile: _p, pipeline: _l, ...rest } = transition(c, 'queued', { error: undefined }, now());
      const next: Capture = {
        ...rest,
        serverOrigin: originOf(stamp.serverUrl),
        fingerprint: stamp.fingerprint,
        ...(stamp.profile ? { profile: stamp.profile } : {}),
        ...(stamp.pipeline ? { pipeline: stamp.pipeline } : {}),
      };
      await captures.save(next);
      return next;
    },

    /**
     * Captures waiting on a server job: sent, with a job id, bound to
     * `serverOrigin`, oldest first.
     */
    waiting,

    /**
     * A server job's outcome, applied to the sent captures that carry its id
     * and are bound to the server that reported it: done with the object,
     * failed with the reason, or cancelled (with the reason the server gave,
     * if any). Any other capture, another server's included,
     * is left alone. Worker only: pages never report outcomes. Answers the
     * ids it moved.
     */
    async settleJob(serverOrigin: string, jobId: string, outcome: JobOutcome): Promise<string[]> {
      const moved: string[] = [];
      for (const c of await waiting(serverOrigin)) {
        if (c.jobId !== jobId) continue;
        if (outcome.status === 'completed') {
          onSettled(
            await move(c.id, 'done', { error: undefined, ...(outcome.objectId ? { objectId: outcome.objectId } : {}) }),
          );
        } else if (outcome.status === 'cancelled') {
          await move(c.id, 'cancelled', { error: outcome.error || undefined });
        } else {
          onSettled(await move(c.id, 'failed', { error: outcome.error || JOB_FAILED }));
        }
        moved.push(c.id);
      }
      return moved;
    },

    /**
     * Drop a capture and its body. Not while the submit job may be using
     * it (queued or sent); held against a submit, retry or resend of the
     * same capture.
     */
    discard(id: string): Promise<void> {
      return exclusive(id, () => drop(id));
    },

    /**
     * `discard` for a caller already holding `id` (see `exclusive`).
     * `queued: true` lets a queued one go: only the job registry passes
     * it, which never runs a discard alongside a try.
     */
    drop,

    /**
     * Run `fn` holding the captures `ids`: a check, a daily limit take and
     * the move it guards run as one, never interleaved with another of
     * them or a discard of the same capture. Store methods other than
     * `discard` do not hold, so `fn` may call them.
     *
     * Lock order: a caller that needs both takes the captures first, then
     * the job registry's queue turn, never the reverse; nothing holding the
     * queue turn waits for a capture.
     */
    exclusive,
  };
}

export type CaptureStore = ReturnType<typeof createCaptureStore>;
