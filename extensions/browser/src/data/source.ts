import type { EntitySummary, Job, JobStatus, KnowledgeObject, Profile } from '../api/types';
import type { PageBlock, PageCapture, PageCapturesView, PageView, RelatedView, SpreadView, StanceTally } from '../services/page';
import type { ConnectionState } from '../worker/settings';
import type { Stance } from '../ui/stance';
import type { PendingService } from '../services/pending';
import type { RelatedAnswer, RelatedRequest } from '../assist/related';

/**
 * What the data layer reads, as a port. The worker's knowledge service
 * (typed RPC) implements it in the extension; tests pass a fake. Pages never
 * call HTTP or RPC for knowledge themselves: they use the hooks over this.
 */
export interface KnowledgeSource {
  search(q: string, params: SearchParams): Promise<SearchPage>;
  objects: { get(id: string): Promise<KnowledgeObject> };
  entities: {
    get(slug: string): Promise<EntitySummary>;
    backlinks(slug: string, params?: PageParams): Promise<BacklinksPage>;
  };
  lists: { get(id: string, params?: PageParams): Promise<KnowledgeList> };
  jobs: { list(params: { cursor?: string }): Promise<JobsPage> };
  /**
   * The page in this page's window's active tab. Optional: absent,
   * hooks hide the sections. The worker resolves the tab and applies the
   * lookup rules (lookups on, a local server, the domain lists, the
   * history opt-out); pages never pass a URL or a title. `profile` only
   * scopes the cache: the worker reads the profile itself.
   */
  thisPage?: {
    view(params?: ThisPageParams): Promise<PageView>;
    /** Objects related to the page's object by its mentions: a history-off search behind the lookup gate, or why not. */
    related(params: ThisPageParams & { objectId: string }): Promise<RelatedView>;
    /** The page's highlight captures (stance, note, whose), with what is not shown; or why not read. */
    captures(params?: ThisPageParams): Promise<PageCapturesView>;
    /** The caller's stance spread for a mention of the page's object; or why not. */
    stanceSpread(params: ThisPageParams & { objectId: string; slug: string }): Promise<SpreadView>;
  };
  /**
   * The server's UI link when it serves one (`<server>/ui/` answers 200).
   * Optional: absent, no link.
   */
  uiLink?(): Promise<string | null>;
  profiles(): Promise<Profile[]>;
  captures: {
    /** Every local capture, newest first. */
    list(): Promise<CaptureSummary[]>;
    /** The configured server's recent capture jobs (GET /api/v1/capture/recent). */
    recent(): Promise<ServerCapture[]>;
    /** A failed or rejected capture, sent again with the same idempotency key. */
    retry(id: string): Promise<void>;
    /** A held capture, sent to the server now configured with the same key. */
    resend(id: string): Promise<void>;
    /** Drop a capture that is not in flight. */
    discard(id: string): Promise<void>;
  };
  session: {
    get(): Promise<Session>;
    /** Switch this session's profile; null goes back to the options default. */
    setActiveProfile(slug: string | null): Promise<unknown>;
    /**
     * Save `slug` as the options default ("make default"). Optional:
     * absent, pages offer no such action.
     */
    makeDefault?(slug: string): Promise<void>;
  };
  /**
   * Pending captures of the page in a tab (capture mode): list, carry,
   * "Capture N", discard all; one is removed with `captures.discard`.
   * Optional: absent, the sidebar shows no pending list.
   */
  pending?: PendingService;
  /**
   * The saved server and token as the connection test finds them.
   * Optional: absent, the page shows no health.
   */
  connection?: { test(): Promise<ConnectionState> };
  /**
   * Whether the saved token is the server owner's. Optional: absent or
   * failing, pages take the caller as not the owner.
   */
  caller?: { isOwner(): Promise<boolean> };
  /**
   * Related objects and seen-before for the capture form's draft.
   * Optional: absent, the form shows neither. The worker reads the tab and
   * decides what of the draft is sent.
   */
  related?: { forDraft(request: RelatedRequest): Promise<RelatedAnswer> };
  /**
   * Changes made elsewhere (another extension page, the worker): session
   * switched, captures moved state. Optional; without it only the event
   * feed and this page's own writes refresh data.
   */
  subscribe?(listener: (change: SourceChange) => void): () => void;
}

export interface SearchParams {
  /** Active profile (a lens; part of every cache key). */
  profile: string | null;
  facets?: Record<string, string[]>;
  cursor?: string;
  limit: number;
  sort?: string;
}

/** Where a paged read resumes: the previous page's cursor; none for the first page. */
export interface PageParams {
  cursor?: string;
}

/** A this-page read: the profile it is read in (a cache scope; the worker reads its own). */
export interface ThisPageParams {
  profile?: string | null;
}

/** One page of a multi-row read. */
export interface Page<T> {
  items: T[];
  /** Next page; absent on the last one. */
  cursor?: string;
}

export interface SearchPage extends Page<KnowledgeObject> {
  total?: number;
}

export type JobsPage = Page<Job>;

/**
 * A saved list or collection: its metadata and one page of its objects.
 *
 * @provisional The server has no lists yet; the shape may change when they land.
 */
export interface KnowledgeList extends Page<KnowledgeObject> {
  id: string;
  title: string;
}

export type { PageBlock, PageCapture, PageCapturesView, PageView, RelatedView, SpreadView, StanceTally };

/** Objects that mention an entity. */
export type BacklinksPage = Page<KnowledgeObject>;

export interface Session {
  /** The profile captures and reads use: picked this session, else the options default; null: neither. */
  activeProfile: string | null;
  /** The options default, when the source knows it; null: none set (or unreadable). */
  defaultProfile?: string | null;
  /** The options default could not be read by the worker. */
  defaultUnreadable?: boolean;
  /** The saved server as the panel names it (its instance name, else its host and port); null or absent: none known. */
  server?: string | null;
  /** A server may be saved but cannot be named (its setting unreadable, no host in it). */
  serverUnknown?: boolean;
  /** Origin of the active (saved) server, when the source knows it. */
  serverOrigin?: string;
}

/** Where a capture is (src/models/captures.ts). */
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

/** A capture as lists show it; the captures model owns the full record. */
export interface CaptureSummary {
  id: string;
  kind: 'page' | 'selection' | 'element' | 'item' | 'note';
  url: string;
  title: string;
  profile: string;
  state: CaptureState;
  stance?: Stance;
  note?: string;
  /** Server job id, once the server took the capture. */
  jobId?: string;
  objectId?: string;
  /** Origin of the server the capture was staged for. */
  serverOrigin: string;
  /** Why it failed, was refused or is held. */
  error?: string;
  createdAt: string;
  updatedAt: string;
}

export type { ConnectionState };
/** A capture job on the configured server, as the worker passes it on. */
export interface ServerCapture {
  jobId: string;
  status: JobStatus;
  /** The captured page. */
  url: string;
  objectId?: string;
  error?: string;
  createdAt: string;
}

/** `page`: the window's active tab changed or loaded; its page sections are read again. */
export type SourceChange = { kind: 'session' } | { kind: 'captures' } | { kind: 'jobs' } | { kind: 'page' };

/**
 * A source method whose server side is not built yet. Matched by name, not
 * class: it may cross the RPC boundary as plain data.
 */
export class NotSupported extends Error {
  override readonly name = 'NotSupported';
  constructor(feature: string) {
    super(`${feature} is not supported by this server`);
  }
}

export function isNotSupported(e: unknown): boolean {
  return typeof e === 'object' && e !== null && (e as { name?: unknown }).name === 'NotSupported';
}
