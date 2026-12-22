/**
 * Suggested tags and mentions for an open capture form and the
 * `#`/`@` autocomplete: the contract extension pages call, and the
 * pure helpers both sides share. The worker runs the requests
 * (suggest-worker.ts); pages never call the server.
 */
import { defineService } from '@exo/messaging';
import type { BackendKind, SuggestionFeedback } from '../api/types';

export type { BackendKind, SuggestionFeedback };

/** The server's embedder kind for draft content (ADR-092 rule 18). */
export type Embedding = BackendKind;

/** Longest typed token (after the sigil) sent as `?q`; a longer one is not sent. */
export const PREFIX_MAX_CHARS = 64;
/** Rows asked per suggest request. */
export const SUGGEST_LIMIT = 8;
/** Typing pause before a prefix request. */
export const PREFIX_DEBOUNCE_MS = 150;
/** Most decisions one capture body carries (server cap). */
export const FEEDBACK_MAX = 100;

/**
 * What a server would do with draft content: `model` the suggest model,
 * `embedding` the embedder for related and seen-before. Null: not reported
 * yet for this server (no answer read, or an older server).
 */
// Type alias, not an interface: it crosses the message bus.
export type Backends = { model: BackendKind | null; embedding: BackendKind | null };

/** A suggestion as pages show it: `value` with its sigil (`#go`, `@person.ada`). */
export type Suggestion = { value: string; kind: 'tag' | 'mention'; existing: boolean; count: number };

/**
 * One answer: the rows, and the backends the server reported, carried
 * over per server from earlier answers where this one is silent (a
 * match-only `POST` reports the model it used, not the one it would use).
 */
export type SuggestAnswer = { rows: Suggestion[]; backends: Backends };

/**
 * Suggestions when a form opens: the worker reads the tab's URL and title
 * itself, and the profile (the worker's rule; a page names none).
 */
export type DraftRequest = { tabId: number };

/** Completions for the `#`/`@` token at the caret; `tabId` is the page the form is about. */
export type PrefixRequest = { tabId: number; sigil: '#' | '@'; query: string };

export interface SuggestService {
  /**
   * Match-only suggest for the tab: URL and title, no draft content,
   * for every server whatever its suggest model. Null:
   * nothing was sent (domain lists, a non-loopback server without lookups,
   * a tab never captured).
   */
  draft(request: DraftRequest): Promise<SuggestAnswer | null>;
  /**
   * Existing tags or entities for a typed token. Null: nothing was sent
   * (as for `draft`, an empty token, or one over PREFIX_MAX_CHARS).
   */
  prefix(request: PrefixRequest): Promise<SuggestAnswer | null>;
}

export const suggestService = defineService<SuggestService>('suggest');

const KINDS: readonly string[] = ['none', 'local', 'hosted'];

/** A reported backend kind, or null for anything else. */
export function backendOf(v: unknown): BackendKind | null {
  return typeof v === 'string' && KINDS.includes(v) ? (v as BackendKind) : null;
}

/** Characters as a person counts them (code points), for the `?q` cap. */
export function charCount(s: string): number {
  return Array.from(s).length;
}

/** A tag label typed as one `#token`: no whitespace or comma. */
export function typeableTag(label: string): boolean {
  return label !== '' && !/[\s,]/.test(label);
}

/** The value as the capture body's feedback names it: a tag without `#`, a mention with `@`. */
export function feedbackValue(s: Pick<Suggestion, 'value' | 'kind'>): string {
  return s.kind === 'tag' ? s.value.replace(/^#/, '') : s.value;
}

/**
 * The decisions made on suggestions, as `suggestions_feedback`: one per
 * value, at most FEEDBACK_MAX.
 */
export function feedbackOf(decided: ReadonlyMap<string, { row: Suggestion; accepted: boolean }>): SuggestionFeedback[] {
  return [...decided.values()]
    .slice(0, FEEDBACK_MAX)
    .map(({ row, accepted }) => ({ value: feedbackValue(row), kind: row.kind, accepted }));
}
