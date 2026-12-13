import { createBus, createExtensionTransport } from '@exo/messaging';
import type { RuntimeLike, TabsLike } from '@exo/messaging';
import type { MessageBus, ServiceAllow, Unsubscribe } from '@exo/types';
import { CONTENT_NAMESPACE, type ContentProtocol } from '../content/protocol';
import { relatedService, type RelatedService } from '../assist/related';
import { apiService } from '../services/api';
import { captureService, lookupService, type CaptureService, type LookupService } from '../services/contracts';
import { inboxService, type InboxService } from '../services/inbox';
import { knowledgeService, type KnowledgeService } from '../services/knowledge';
import { navigateService, type NavigateService } from '../services/navigate';
import { pageCaptureService, type PageCaptureService } from '../services/page-capture';
import { pageService, sidepanelService, type PageService, type SidepanelService } from '../services/page';
import { sessionService, type SessionService } from '../services/session';
import { pendingService, type PendingService } from '../services/pending';
import { settingsService } from '../services/settings';
import type { ApiService } from './api';
import type { SettingsService } from './settings';

/**
 * Who reaches the worker's token services and its event hub: extension
 * pages of this extension. Content scripts never do: a content script
 * shares its process with the page, so whatever it can ask for, the page
 * can too. Exo decides from browser-reported sender fields only; content
 * scripts in about:blank and about:srcdoc frames count as content scripts.
 */
export const PAGES_ONLY = 'extension-pages' satisfies ServiceAllow;

/** Who reaches the page capture service: this extension's content scripts. */
export const CONTENT_SCRIPTS_ONLY = 'content-scripts' satisfies ServiceAllow;

/**
 * The worker's message bus. `allowPeers` gates its event hub: a content
 * script's event port gets one terminal refusal and is closed, is never
 * fanned out to, and what it publishes, over the port or one-shot, is
 * dropped. Pages relay through this hub, so it is
 * the only gate on content script -> worker -> page. Pages set no
 * allowPeers: they subscribe to no bus event. A page that starts to must
 * set it on its own transport too, against one-shot events sent to it
 * directly. `runtime` must carry getURL: Exo pins "extension page" to
 * getURL('') and, without it, takes any extension origin under our id.
 */
export function workerBus(runtime: RuntimeLike, tabs?: TabsLike): MessageBus {
  return createBus({
    transport: createExtensionTransport({ runtime, tabs, context: 'background', allowPeers: PAGES_ONLY }),
    context: 'background',
  }) as unknown as MessageBus;
}

/**
 * The worker's bus to content scripts: it sends extract requests to one
 * tab and serves nothing. No event streams, so it opens no port hub of its
 * own, and the same `allowPeers` as the worker bus, so one-shot events a
 * content script publishes on it are dropped.
 */
export function contentBus(runtime: RuntimeLike, tabs?: TabsLike): MessageBus<ContentProtocol> {
  return createBus<ContentProtocol>({
    transport: createExtensionTransport({ runtime, tabs, context: 'background', allowPeers: PAGES_ONLY, streams: false }),
    context: 'background',
    namespace: CONTENT_NAMESPACE,
  }) as unknown as MessageBus<ContentProtocol>;
}

export interface TokenServices {
  api: ApiService;
  settings: SettingsService;
}

/**
 * Serve the services that run with the token on `bus`, to extension pages
 * only; any other caller is refused before the method runs. Content-script
 * flows that need the worker get their own narrow service, never these.
 */
export function serveTokenServices(bus: MessageBus, { api, settings }: TokenServices): Unsubscribe {
  const offs = [
    settingsService.serve(settings, { bus, allow: PAGES_ONLY }),
    apiService.serve(api, { bus, allow: PAGES_ONLY }),
  ];
  return () => {
    for (const off of offs) off();
  };
}

export interface PageServices {
  capture: CaptureService;
  lookup: LookupService;
  knowledge: KnowledgeService;
  navigate: NavigateService;
  inbox: InboxService;
  /** Related objects and seen-before for a draft (FR-19). */
  related: RelatedService;
  session: SessionService;
  pending: PendingService;
  page: PageService;
  sidepanel: SidepanelService;
}

/**
 * Serve capture, pending captures, note to inbox, lookups, related,
 * knowledge, the sidebar's page sections, navigation and the session's
 * profile on `bus`, to extension pages only, like the token services: they
 * read the token or the captures of every page, send what the user wrote,
 * navigation moves the sidebar, and the session's profile stays out of
 * content scripts' reach. Content scripts get a
 * narrower service of their own when capture staging needs one.
 */
export function servePageServices(
  bus: MessageBus,
  { capture, lookup, knowledge, navigate, inbox, related, session, pending, page, sidepanel }: PageServices,
): Unsubscribe {
  const offs = [
    pendingService.serve(pending, { bus, allow: PAGES_ONLY }),
    captureService.serve(capture, { bus, allow: PAGES_ONLY }),
    inboxService.serve(inbox, { bus, allow: PAGES_ONLY }),
    lookupService.serve(lookup, { bus, allow: PAGES_ONLY }),
    relatedService.serve(related, { bus, allow: PAGES_ONLY }),
    knowledgeService.serve(knowledge, { bus, allow: PAGES_ONLY }),
    navigateService.serve(navigate, { bus, allow: PAGES_ONLY }),
    sessionService.serve(session, { bus, allow: PAGES_ONLY }),
    pageService.serve(page, { bus, allow: PAGES_ONLY }),
    sidepanelService.serve(sidepanel, { bus, allow: PAGES_ONLY }),
  ];
  return () => {
    for (const off of offs) off();
  };
}

/**
 * Serve the in-page card's staging service on `bus`, to content scripts
 * only: the one worker service a page reaches. It stages and nothing else;
 * pages stage through the capture service.
 */
export function servePageCapture(bus: MessageBus, pageCapture: PageCaptureService): Unsubscribe {
  return pageCaptureService.serve(pageCapture, { bus, allow: CONTENT_SCRIPTS_ONLY });
}
