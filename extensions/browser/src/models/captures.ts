import { defineModel } from '@exo/storage';
import type { StandardSchemaV1, StorageAdapter } from '@exo/types';

/** The reader's stance on a capture (ADR-092 rule 16). */
export type Stance = 'agree' | 'lean-agree' | 'neutral' | 'lean-disagree' | 'disagree';

/** Text-quote anchor for repainting a selection: 32 chars of context each side. */
export interface QuoteAnchor {
  exact: string;
  prefix: string;
  suffix: string;
}

export type CaptureKind = 'page' | 'selection' | 'element' | 'note';

/**
 * pending: staged, never sent. queued: waiting for the submit job.
 * sent: server answered 202 (jobId set). done: object exists.
 * failed: out of attempts, or the server job failed. rejected: 4xx.
 * unauthorized: 401, no further attempts until the token changes.
 */
export type CaptureState = 'pending' | 'queued' | 'sent' | 'done' | 'failed' | 'rejected' | 'unauthorized';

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
  anchor?: QuoteAnchor;
  /** CSS selector of a captured element. */
  selector?: string;
  attachTo?: string;
  sittingId: string;
  state: CaptureState;
  /** Server job id, from the 202 answer. */
  jobId?: string;
  objectId?: string;
  error?: string;
  createdAt: number;
  updatedAt: number;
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
  queued: ['sent', 'done', 'failed', 'rejected', 'unauthorized'],
  sent: ['done', 'failed'],
  done: [],
  failed: ['queued'],
  rejected: ['queued'],
  unauthorized: ['queued'],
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

const KINDS: readonly string[] = ['page', 'selection', 'element', 'note'];
const STATES: readonly string[] = Object.keys(EDGES);
const STANCES: readonly string[] = ['agree', 'lean-agree', 'neutral', 'lean-disagree', 'disagree'];

type Check = (v: Record<string, unknown>) => string[];

function schema<T>(check: Check): StandardSchemaV1<T> {
  return {
    '~standard': {
      version: 1,
      vendor: 'ctxt',
      validate(value) {
        if (typeof value !== 'object' || value === null) return { issues: [{ message: 'not an object' }] };
        const issues = check(value as Record<string, unknown>);
        return issues.length
          ? { issues: issues.map((path) => ({ message: `invalid ${path}`, path: [path] })) }
          : { value: value as T };
      },
    },
  };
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

const captureSchema = schema<Capture>((c) => {
  const bad: string[] = [];
  for (const k of ['id', 'idempotencyKey', 'url', 'title', 'sourceKey', 'fingerprint', 'sittingId'])
    if (!str(c[k])) bad.push(k);
  for (const k of ['profile', 'note', 'selector', 'attachTo', 'jobId', 'objectId', 'error'])
    if (!optStr(c[k])) bad.push(k);
  for (const k of ['hints', 'mentions']) if (!strList(c[k])) bad.push(k);
  for (const k of ['createdAt', 'updatedAt']) if (!num(c[k])) bad.push(k);
  if (!KINDS.includes(c.kind as string)) bad.push('kind');
  if (!STATES.includes(c.state as string)) bad.push('state');
  if (c.stance !== undefined && !STANCES.includes(c.stance as string)) bad.push('stance');
  if (!anchor(c.anchor)) bad.push('anchor');
  return bad;
});

const payloadSchema = schema<CapturePayload>((p) => (str(p.id) && str(p.body) ? [] : ['body']));

// --- store ---

export interface CaptureStoreOptions {
  /** IndexedDB in the worker; an in-memory adapter in tests. */
  adapter: StorageAdapter;
  now?: () => number;
  newId?: () => string;
  newKey?: () => string;
}

const IN_FLIGHT: readonly CaptureState[] = ['queued', 'sent'];

export function createCaptureStore({
  adapter,
  now = Date.now,
  newId = () => crypto.randomUUID(),
  newKey = () => crypto.randomUUID(),
}: CaptureStoreOptions) {
  const captures = defineModel({ name: 'captures', schema: captureSchema, adapter });
  const payloads = defineModel({ name: 'capturePayloads', schema: payloadSchema, adapter });

  async function load(id: string): Promise<Capture> {
    const c = await captures.find(id);
    if (!c) throw new Error(`capture: ${id} not found`);
    return c;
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
    return move(id, 'queued', { error: undefined });
  }

  return {
    /** Store a new pending capture and its body. Body first: a capture never exists without one. */
    async stage(input: NewCapture, body: string): Promise<Capture> {
      const t = now();
      const id = newId();
      const c: Capture = { ...input, id, idempotencyKey: newKey(), state: 'pending', createdAt: t, updatedAt: t };
      await payloads.save({ id, body });
      await captures.save(c);
      return c;
    },

    get: (id: string): Promise<Capture | null> => captures.find(id),

    async body(id: string): Promise<string | null> {
      return (await payloads.find(id))?.body ?? null;
    },

    async list(): Promise<Capture[]> {
      return (await captures.all()).sort((a, b) => a.createdAt - b.createdAt);
    },

    transition: move,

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

    /** Drop a capture and its body. Not while the submit job may be using it. */
    async discard(id: string): Promise<void> {
      const c = await load(id);
      if (IN_FLIGHT.includes(c.state)) throw new Error(`capture: ${id} is in flight (${c.state})`);
      await captures.delete(id);
      await payloads.delete(id);
    },
  };
}

export type CaptureStore = ReturnType<typeof createCaptureStore>;
