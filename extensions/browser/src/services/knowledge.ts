import { defineService } from '@exo/messaging';
import type { EntitySummary, KnowledgeObject } from '../api/types';
import type { JobsPage, SearchPage, SearchParams } from '../data/source';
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
  /** The object version the patch applies to (sent as If-Match). */
  ifMatch?: string;
}

/** One past state of an object. */
export interface ObjectRevision {
  version: number;
  changedAt: string;
  changes: ObjectPatch;
}

/** A saved list or collection of objects, one page at a time. */
export interface KnowledgeList {
  id: string;
  title: string;
  items: KnowledgeObject[];
  /** Next page; absent on the last one. */
  cursor?: string;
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
    history(id: string): Promise<ObjectRevision[]>;
  };
  entities: {
    get(slug: string): Promise<EntitySummary>;
    backlinks(slug: string): Promise<KnowledgeObject[]>;
  };
  lists: { get(id: string): Promise<KnowledgeList> };
  jobs: { list(params: { cursor?: string }): Promise<JobsPage> };
}

export const knowledgeService = defineService<KnowledgeService>('knowledge');
