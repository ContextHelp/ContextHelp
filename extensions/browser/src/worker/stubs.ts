import type { EntitySummary, KnowledgeObject } from '../api/types';
import { NotSupported, type BacklinksPage, type JobsPage, type SearchPage } from '../data/source';
import { NotImplemented, type Lookup, type LookupService } from '../services/contracts';
import type { HistoryPage, KnowledgeList, KnowledgeService } from '../services/knowledge';

const todo = (method: string) => Promise.reject(new NotImplemented(method));

/** URL lookups; the lookups cache replaces it. */
export class LookupStub implements LookupService {
  forUrl(_url: string): Promise<Lookup | null> {
    return todo('lookup.forUrl');
  }
  invalidate(_url: string): Promise<void> {
    return todo('lookup.invalidate');
  }
}

/**
 * Knowledge reads and edits. Object history and lists have no server side
 * yet: those reject with NotSupported, so pages hide them. The rest has a
 * server side the worker does not call yet.
 */
export class KnowledgeStub implements KnowledgeService {
  search(): Promise<SearchPage> {
    return todo('knowledge.search');
  }
  readonly objects = {
    get: (): Promise<KnowledgeObject> => todo('knowledge.objects.get'),
    patch: (): Promise<KnowledgeObject> => todo('knowledge.objects.patch'),
    history: (): Promise<HistoryPage> => Promise.reject(new NotSupported('object history')),
  };
  readonly entities = {
    get: (): Promise<EntitySummary> => todo('knowledge.entities.get'),
    backlinks: (): Promise<BacklinksPage> => todo('knowledge.entities.backlinks'),
  };
  readonly lists = {
    get: (): Promise<KnowledgeList> => Promise.reject(new NotSupported('lists')),
  };
  readonly jobs = {
    list: (): Promise<JobsPage> => todo('knowledge.jobs.list'),
  };
}
