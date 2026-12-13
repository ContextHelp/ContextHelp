import { defineService } from '@exo/messaging';
import type { EntitySummary, KnowledgeObject, ObjectVersion } from '../api/types';
import type { BacklinksPage, JobsPage, Page, PageParams, SearchPage, SearchParams } from '../data/source';
import type { Stance } from '../models/captures';

/**
 * Editable object metadata (PATCH /api/v1/objects/{id}). An absent field
 * is left as it is; an empty list clears tags or mentions; `stance: null`
 * clears the stance.
 */
export interface ObjectPatch {
  type?: string;
  subtype?: string;
  /** Replaces the summaries with this one: the first summary is the title. */
  title?: string;
  /** Replaces the first summary and keeps the others. */
  summary?: string;
  tags?: string[];
  /** Each `@ns.slug` or a `ctxt://entity/...` URI. */
  mentions?: string[];
  stance?: Stance | null;
}

export interface PatchOptions {
  /**
   * The object version the patch applies to, as a read or a revision
   * carries it (sent as If-Match). A stale one is refused, nothing written.
   */
  ifMatch?: ObjectVersion;
}

/**
 * One write in an object's history.
 *
 * @provisional The server has no object history yet; the shape may change
 * when it lands. History must not expose other owners' stance changes:
 * stance is owner-private, so a revision a non-owner reads leaves them out.
 */
export interface ObjectRevision {
  /** The version this write produced. */
  version: ObjectVersion;
  changedAt: string;
  /**
   * Fields the write changed, by name, with their new values. Open: server
   * writes (re-extraction, merges, job-applied tags) change fields a user
   * patch cannot.
   */
  changes: Record<string, unknown>;
}

/** An object's history, newest first. */
export type HistoryPage = Page<ObjectRevision>;

/**
 * A saved list or collection: its metadata and one page of its objects.
 *
 * @provisional The server has no lists yet; the shape may change when they land.
 */
export interface KnowledgeList extends Page<KnowledgeObject> {
  id: string;
  title: string;
}

/**
 * How extension pages read and edit knowledge: the worker serves it and
 * makes the server calls with the token. A method whose server side is not
 * built rejects with `NotSupported` (src/data/source.ts) and pages hide the
 * feature; building it later changes no signature here.
 */
export interface KnowledgeService {
  search(q: string, params: SearchParams): Promise<SearchPage>;
  objects: {
    get(id: string): Promise<KnowledgeObject>;
    patch(id: string, patch: ObjectPatch, options?: PatchOptions): Promise<KnowledgeObject>;
    history(id: string, params?: PageParams): Promise<HistoryPage>;
  };
  entities: {
    get(slug: string): Promise<EntitySummary>;
    backlinks(slug: string, params?: PageParams): Promise<BacklinksPage>;
  };
  lists: { get(id: string, params?: PageParams): Promise<KnowledgeList> };
  jobs: { list(params: { cursor?: string }): Promise<JobsPage> };
}

export const knowledgeService = defineService<KnowledgeService>('knowledge');
