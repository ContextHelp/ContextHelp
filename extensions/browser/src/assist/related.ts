/**
 * Related objects and seen-before for a capture in progress (FR-19, S-12):
 * the worker service extension pages ask, and how its rows are shown.
 * Pages never call the server: the worker reads the tab, applies the
 * lookup, domain and redaction rules and decides what of the draft is sent.
 */
import { defineService } from '@exo/messaging';
import type { ObjectSummary } from '../ui/composites/types';
import type { Stance } from '../ui/stance';

/** Embedder related and seen-before use on draft content (ADR-092 rule 18). */
export type Embedding = 'none' | 'local' | 'hosted';

export type RelatedReason = 'same_source' | 'shared_mention' | 'similar';

// Type aliases, not interfaces: they cross the message bus.
export type RelatedRow = {
  objectId: string;
  title: string;
  type: string;
  createdAt: string;
  reason: RelatedReason;
  /** The caller's own stance; null: none; absent: not the owner's to see. */
  stance?: Stance | null;
};

export type SeenBefore = { objectId: string; capturedAt: string; count: number };

/**
 * What the page asks with: the tab the form shows (the worker reads its URL
 * and title from the browser), the draft's mentions and typed text. The
 * profile, a lens, is the worker's (FR-22): a page names none.
 */
export type RelatedRequest = {
  tabId: number;
  mentions?: string[];
  /** Text the user typed for the capture; sent only as `draftSent` says. */
  content?: string;
};

/**
 * Why no request was made: `lookups` off in options, `remote` server (lookups
 * go to a local server only), or a `page` that is never looked up
 * (incognito, not http(s), the server's own, a credential-shaped URL, a
 * domain the lists refuse).
 */
export type RelatedOff = 'lookups' | 'remote' | 'page';

/**
 * Why the title and typed text were left out: the server's embedder is
 * `hosted` and the user has not opted in (no opt-in exists yet), or the
 * embedder is not known yet (`unknown`) and so may be hosted.
 */
export type Withheld = 'hosted' | 'unknown';

export type RelatedAnswer =
  | { status: 'off'; reason: RelatedOff }
  | {
      status: 'ok';
      rows: RelatedRow[];
      seenBefore: SeenBefore | null;
      /** As the server reported it for this request. */
      embedding: Embedding;
      /** Whether the title and typed text went out. */
      draftSent: boolean;
      withheld?: Withheld;
    };

export interface RelatedService {
  /** Related rows and seen-before for the draft in the tab; refusals answer `off`, never throw. */
  forDraft(request: RelatedRequest): Promise<RelatedAnswer>;
}

export const relatedService = defineService<RelatedService>('related');

/** Rows the form shows at most. */
export const MAX_RELATED = 5;

const ORDER: Record<RelatedReason, number> = { same_source: 0, shared_mention: 1, similar: 2 };

/** Row reason as the list shows it. */
export const REASON_LABEL: Record<RelatedReason, string> = {
  same_source: 'same page',
  shared_mention: 'shared mention',
  similar: 'similar',
};

/**
 * Rows as object rows: same source, then shared mentions, then similar
 * (server order kept within a reason), at most `MAX_RELATED`. The stance
 * bar is the caller's own stance, gray when there is none.
 */
export function toSummaries(rows: readonly RelatedRow[]): ObjectSummary[] {
  return rows
    .map((r, i) => ({ r, i }))
    .sort((a, b) => ORDER[a.r.reason] - ORDER[b.r.reason] || a.i - b.i)
    .slice(0, MAX_RELATED)
    .map(({ r }) => ({
      id: r.objectId,
      title: r.title || '(untitled)',
      type: r.type,
      date: r.createdAt,
      reason: REASON_LABEL[r.reason],
      stanceCounts: { [r.stance ?? 'none']: 1 },
    }));
}
