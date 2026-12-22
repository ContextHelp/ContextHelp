/**
 * Failures the API client raises. Every client call rejects with one of
 * these, never a raw TypeError/DOMException. `kind` mirrors the class so an
 * error that crossed a structured clone (extension messaging drops the
 * prototype) can still be told apart.
 */

import { GRANT_DENIED, NEEDS_RECAPTURE, NOT_DUE, TRY_FAILED } from '../models/captures';
import { CAPTURE_OFF, REFUSED_TEXT } from '../models/outbound';
import { UNAVAILABLE_TEXT } from '../models/settings';

export type ApiErrorKind = 'unreachable' | 'unauthorized' | 'rejected' | 'server';

export abstract class ApiError extends Error {
  abstract readonly kind: ApiErrorKind;
  readonly status?: number;
}

/** Why the server could not be reached. `aborted` = the caller's signal fired. */
export type UnreachableReason = 'network' | 'timeout' | 'aborted';

/** No HTTP response: refused connection, DNS, CORS, timeout or abort. */
export class Unreachable extends ApiError {
  readonly kind = 'unreachable' as const;
  constructor(
    readonly reason: UnreachableReason,
    options?: { cause?: unknown },
  ) {
    super(`server unreachable (${reason})`, options);
    this.name = 'Unreachable';
  }
}

/** Server error envelope: `{"error": {"code", "message", "details"}}`. */
export interface ErrorEnvelope {
  error: { code: string; message: string; details?: Record<string, unknown> };
}

function envelope(body: unknown): ErrorEnvelope['error'] | undefined {
  if (typeof body !== 'object' || body === null) return undefined;
  const e = (body as { error?: unknown }).error;
  if (typeof e !== 'object' || e === null) return undefined;
  const { code, message } = e as { code?: unknown; message?: unknown };
  return typeof code === 'string' && typeof message === 'string'
    ? (e as ErrorEnvelope['error'])
    : undefined;
}

/** 401: missing or invalid API token. */
export class Unauthorized extends ApiError {
  readonly kind = 'unauthorized' as const;
  readonly status = 401;
  constructor(readonly body: unknown = '') {
    super(envelope(body)?.message || 'unauthorized');
    this.name = 'Unauthorized';
  }
}

/** Any other 4xx. `body` is the parsed JSON body, or its text when not JSON. */
export class Rejected extends ApiError {
  readonly kind = 'rejected' as const;
  /** Envelope `error.code`, when the body carries one. */
  readonly code?: string;
  constructor(
    readonly status: number,
    readonly body: unknown,
  ) {
    const env = envelope(body);
    super(env?.message || (typeof body === 'string' && body) || `HTTP ${status}`);
    this.name = 'Rejected';
    this.code = env?.code;
  }
}

/**
 * 5xx, or a success response whose body is not the expected JSON.
 * `retryAfter` is the response's Retry-After header, as sent.
 */
export class ServerError extends ApiError {
  readonly kind = 'server' as const;
  constructor(
    readonly status: number,
    readonly body: unknown,
    readonly retryAfter?: string,
  ) {
    super(envelope(body)?.message || `HTTP ${status}`);
    this.name = 'ServerError';
  }
}

/** What a page shows for a worker method the extension does not do yet. */
export const NOT_YET = 'This browser cannot capture from the page yet.';

/**
 * Text for the worker's capture refusals, matched by name (they cross
 * messaging as plain data). Fixed per refusal: never the page URL or the
 * server origin.
 */
function describeRefusal(e: unknown): string | undefined {
  const { name, reason, refusal } = (e ?? {}) as { name?: unknown; reason?: unknown; refusal?: { left?: unknown; limit?: unknown } };
  switch (name) {
    case 'LimitReached': {
      const n = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : '?');
      return `Daily capture limit reached: ${n(refusal?.left)} of ${n(refusal?.limit)} left today. Nothing was sent.`;
    }
    case 'CaptureRefused':
      return REFUSED_TEXT[reason as keyof typeof REFUSED_TEXT] ?? REFUSED_TEXT.scheme;
    case 'GrantDenied':
      return GRANT_DENIED;
    case 'NotImplemented':
      return NOT_YET;
    default:
      return undefined;
  }
}

/** Friendly, user-facing text per failure, including the worker's capture refusals. */
export function describeError(e: unknown): string {
  const refused = describeRefusal(e);
  if (refused) return refused;
  const kind = (e as { kind?: unknown } | null)?.kind;
  const status = (e as { status?: unknown } | null)?.status;
  const message = (e as { message?: unknown } | null)?.message;
  switch (kind) {
    case 'unreachable':
      return (e as { reason?: unknown }).reason === 'timeout'
        ? 'The server took too long to answer. Check that it is running, then try again.'
        : 'Cannot reach the server. Check the URL in the extension options, that the server is running, and that this extension is allowed to access it.';
    case 'unauthorized':
      return 'The server rejected the API token. Check it in the extension options.';
    case 'rejected':
      if (status === 403) return 'The API token is not allowed to do this. Check its scopes in the extension options.';
      if (status === 404) return 'The server does not support this request (is it up to date?).';
      return typeof message === 'string' && message
        ? `The server rejected this request: ${message}`
        : 'The server rejected this request.';
    case 'capture-off':
      return CAPTURE_OFF;
    case 'settings-unavailable':
      // Only the fixed texts: a message that crossed messaging is shown when it is one of them.
      if ((Object.values(UNAVAILABLE_TEXT) as unknown[]).includes(message)) return message as string;
      return 'A setting could not be read. Save it again in the extension options.';
    case 'resend-needs-recapture':
      return NEEDS_RECAPTURE;
    case 'not-sent':
      // A queued capture's Retry: by `tried`, never the message that crossed messaging.
      return (e as { tried?: unknown }).tried === true ? TRY_FAILED : NOT_DUE;
    case 'server':
      return `The server failed (HTTP ${typeof status === 'number' ? status : '?'}). Try again shortly.`;
    default:
      return 'Something went wrong. Try again.';
  }
}
