import { createApiClient } from '../api/client';
import { OWNER_PRINCIPAL, type AnalyzeRequest, type AnalyzeResponse, type EntitySummary, type Profile, type TagSummary } from '../api/types';
import { effectiveServer } from '../env/server-url';
import type { CaptureConnection } from '../jobs/capture-submit';
import { outboundAnalyze, type OutboundRules } from '../models/outbound';
import { tokenFor, type BoundToken } from '../server-change';
import type { Store } from './settings';

export interface ApiServiceDeps {
  serverUrl: Store<string>;
  token: Store<BoundToken>;
  /** Used when the saved server URL does not pass the check. */
  defaultServerUrl: string;
  fetchImpl?: typeof fetch;
  /** Domain lists and redaction settings, applied to every request about a page. */
  rules: { [K in keyof OutboundRules]: Store<OutboundRules[K]> };
}

/** The settings in `stores`, read once each, after they load. */
export async function readRules(stores: ApiServiceDeps['rules']): Promise<OutboundRules> {
  const { domainAllow, domainDeny, redactEnabled, redactCustom } = stores;
  await Promise.all([domainAllow.ready, domainDeny.ready, redactEnabled.ready, redactCustom.ready]);
  return {
    domainAllow: domainAllow.get(),
    domainDeny: domainDeny.get(),
    redactEnabled: redactEnabled.get(),
    redactCustom: redactCustom.get(),
  };
}

/**
 * The server in effect, a client for it with the token saved for its
 * origin, and the outbound rules, read together: what each capture submit
 * attempt runs with.
 */
export async function serverConnection(deps: ApiServiceDeps): Promise<CaptureConnection> {
  const { serverUrl, token, defaultServerUrl, fetchImpl } = deps;
  await Promise.all([serverUrl.ready, token.ready]);
  const baseUrl = effectiveServer(serverUrl.get(), defaultServerUrl);
  const api = createApiClient({ baseUrl, token: tokenFor(token.get(), baseUrl), fetchImpl });
  return { serverUrl: baseUrl, api, rules: await readRules(deps.rules) };
}

/**
 * The server calls pages make, run in the worker so the token never leaves
 * it. Server and token are read per call; the token goes only to the
 * server origin it was saved for. A request about a page passes the
 * domain lists and redaction here, in the worker, whatever page asked.
 * Failures reject with the API client errors, or `CaptureOff` for a page
 * the lists refuse; `describeError` reads their `kind`, which survives
 * messaging.
 */
export class ApiService {
  constructor(private readonly deps: ApiServiceDeps) {}

  /** A client for the saved server and token; the settings service tests the connection with it. */
  async connect() {
    const { serverUrl, token, defaultServerUrl, fetchImpl } = this.deps;
    await Promise.all([serverUrl.ready, token.ready]);
    const baseUrl = effectiveServer(serverUrl.get(), defaultServerUrl);
    return createApiClient({ baseUrl, token: tokenFor(token.get(), baseUrl), fetchImpl });
  }

  /** Refused with `CaptureOff`, before anything is sent, when the domain lists refuse the page. */
  async analyze(req: AnalyzeRequest): Promise<AnalyzeResponse> {
    const body = outboundAnalyze(req, await readRules(this.deps.rules));
    return (await this.connect()).analyze(body);
  }

  async entities(q: string, limit: number): Promise<EntitySummary[]> {
    return (await this.connect()).entities(q, limit);
  }

  async profiles(): Promise<Profile[]> {
    return (await this.connect()).profiles();
  }

  /**
   * Whether the stored token is the server owner's: the owner alone reads
   * every note, a restricted principal's included. Rejects when the caller
   * cannot be read; pages treat that as not the owner.
   */
  async isOwner(): Promise<boolean> {
    return (await (await this.connect()).whoami()).principal === OWNER_PRINCIPAL;
  }

  async tags(prefix: string, limit: number): Promise<TagSummary[]> {
    return (await this.connect()).tags(prefix, limit);
  }
}
