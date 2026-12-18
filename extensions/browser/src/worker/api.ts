import { createApiClient } from '../api/client';
import { OWNER_PRINCIPAL, type EntitySummary, type PipelineSummary, type Profile, type TagSummary } from '../api/types';
import type { CaptureConnection } from '../jobs/capture-submit';
import type { OutboundRules } from '../models/outbound';
import { SettingsUnavailable } from '../models/settings';
import { tokenFor, type BoundToken } from '../server-change';
import type { Store } from './settings';
import type { GuardedStore } from './settings-store';

export interface ApiServiceDeps {
  serverUrl: GuardedStore<string>;
  token: Store<BoundToken>;
  fetchImpl?: typeof fetch;
  /** Domain lists and redaction settings, applied to every request about a page. */
  rules: { [K in keyof OutboundRules]: GuardedStore<OutboundRules[K]> };
}

/**
 * The outbound rules in `stores`, read once each. A domain list that
 * cannot be read refuses (`SettingsUnavailable`), never an empty list;
 * an unreadable preset gives the Default preset, and an unreadable exact-text
 * list no exact text; each part that reads is applied.
 */
export async function readRules(stores: ApiServiceDeps['rules']): Promise<OutboundRules> {
  const domainAllow = await stores.domainAllow.read();
  if (!domainAllow.ok) throw new SettingsUnavailable('domainAllow');
  const domainDeny = await stores.domainDeny.read();
  if (!domainDeny.ok) throw new SettingsUnavailable('domainDeny');
  const redactPreset = await stores.redactPreset.read();
  const redactCustom = await stores.redactCustom.read();
  return {
    domainAllow: domainAllow.value,
    domainDeny: domainDeny.value,
    redactPreset: redactPreset.ok ? redactPreset.value : 'default',
    redactCustom: redactCustom.ok ? redactCustom.value : [],
  };
}

/** The saved server, or `SettingsUnavailable` when it cannot be read: never a build default. */
export async function readServer(serverUrl: GuardedStore<string>): Promise<string> {
  const r = await serverUrl.read();
  if (!r.ok) throw new SettingsUnavailable('serverUrl');
  return r.value;
}

/**
 * The saved server, a client for it with the token saved for its origin,
 * and the outbound rules: what each capture submit attempt runs with.
 * Refuses when the server or a domain list cannot be read.
 */
export async function serverConnection(deps: ApiServiceDeps): Promise<CaptureConnection> {
  const { token, fetchImpl } = deps;
  const baseUrl = await readServer(deps.serverUrl);
  await token.ready;
  const api = createApiClient({ baseUrl, token: tokenFor(token.get(), baseUrl), fetchImpl });
  return { serverUrl: baseUrl, api, rules: await readRules(deps.rules) };
}

/**
 * The saved server, the token saved for its origin and a client: what the
 * event stream (src/worker/events.ts) starts with. Refuses when the server
 * cannot be read, so no stream opens. Worker only.
 */
export async function streamConnection(deps: ApiServiceDeps) {
  const { token, fetchImpl } = deps;
  const baseUrl = await readServer(deps.serverUrl);
  await token.ready;
  const bound = tokenFor(token.get(), baseUrl);
  return { serverUrl: baseUrl, token: bound, api: createApiClient({ baseUrl, token: bound, fetchImpl }) };
}

/**
 * The server calls pages make, run in the worker so the token never leaves
 * it. Server and token are read per call (refused when the server setting
 * cannot be read); the token goes only to the
 * server origin it was saved for. None of them carries page content:
 * captures and notes go through the capture and inbox services. Failures
 * reject with the API client errors; `describeError` reads their `kind`,
 * which survives messaging.
 */
export class ApiService {
  constructor(private readonly deps: ApiServiceDeps) {}

  /** A client for the saved server and token; the settings service tests the connection with it. */
  async connect() {
    const { token, fetchImpl } = this.deps;
    const baseUrl = await readServer(this.deps.serverUrl);
    await token.ready;
    return createApiClient({ baseUrl, token: tokenFor(token.get(), baseUrl), fetchImpl });
  }

  async entities(q: string, limit: number): Promise<EntitySummary[]> {
    return (await this.connect()).entities(q, limit);
  }

  async profiles(): Promise<Profile[]> {
    return (await this.connect()).profiles();
  }

  /** The server's pipelines in use, for the default pipeline picker. */
  async pipelines(): Promise<PipelineSummary[]> {
    return (await this.connect()).pipelines();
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
