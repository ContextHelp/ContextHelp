import { createApiClient } from '../api/client';
import type { AnalyzeRequest, AnalyzeResponse, EntitySummary, TagSummary } from '../api/types';
import { effectiveServer } from '../env/server-url';
import type { Store } from './settings';

export interface ApiServiceDeps {
  serverUrl: Store<string>;
  token: Store<string>;
  /** Used when the saved server URL does not pass the check. */
  defaultServerUrl: string;
  fetchImpl?: typeof fetch;
}

/**
 * The server calls pages make, run in the worker so the token never leaves
 * it. Server and token are read per call. Failures reject with the API
 * client errors; `describeError` reads their `kind`, which survives
 * messaging.
 */
export class ApiService {
  constructor(private readonly deps: ApiServiceDeps) {}

  private async client() {
    const { serverUrl, token, defaultServerUrl, fetchImpl } = this.deps;
    await Promise.all([serverUrl.ready, token.ready]);
    return createApiClient({
      baseUrl: effectiveServer(serverUrl.get(), defaultServerUrl),
      token: token.get(),
      fetchImpl,
    });
  }

  async analyze(req: AnalyzeRequest): Promise<AnalyzeResponse> {
    return (await this.client()).analyze(req);
  }

  async entities(q: string, limit: number): Promise<EntitySummary[]> {
    return (await this.client()).entities(q, limit);
  }

  async tags(prefix: string, limit: number): Promise<TagSummary[]> {
    return (await this.client()).tags(prefix, limit);
  }
}
