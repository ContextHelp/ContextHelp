import { MiddlewareRejection, createServiceProxy } from '@exo/messaging';
import type { MessageBus, MessageSender, Unsubscribe } from '@exo/types';
import { apiService } from '../services/api';
import { settingsService } from '../services/settings';
import type { ApiService } from './api';
import type { SettingsService } from './settings';

/**
 * Worker services that run with the token. Extension pages call them;
 * content scripts never do: a content script shares its process with the
 * page, so whatever it can ask for, the page can too. Content-script flows
 * that need the worker get their own narrow service, never these.
 */
export const PAGE_ONLY_SERVICES: readonly string[] = [apiService.key, settingsService.key];

const GUARD = 'extension-pages-only';

/**
 * True when the sender is an extension page of this extension: the
 * transport verified the extension id, and the browser-stamped origin (URL
 * on Firefox) is this extension's base URL. Content scripts carry the
 * page's origin; a `tab` alone says nothing, since options opened in a tab
 * carry one too.
 */
export function fromExtensionPage(sender: MessageSender, extensionBase: string): boolean {
  const base = extensionBase.replace(/\/+$/, '');
  const origin = sender.origin;
  return sender.trusted && origin !== undefined && (origin === base || origin.startsWith(`${base}/`));
}

/** The service key an RPC call names, read from its payload. */
function serviceKey(data: unknown): string | undefined {
  const key = (data as { key?: unknown } | null)?.key;
  return typeof key === 'string' ? key : undefined;
}

/**
 * Refuse calls to {@link PAGE_ONLY_SERVICES} on `bus` unless they come
 * from an extension page. `extensionBase` is `runtime.getURL('')`.
 * Install on the worker's bus before serving.
 */
export function refuseNonPages(bus: MessageBus, extensionBase: string): Unsubscribe {
  return bus.use(async (ctx, next) => {
    const key = ctx.kind === 'request' ? serviceKey(ctx.data) : undefined;
    if (key !== undefined && PAGE_ONLY_SERVICES.includes(key) && !fromExtensionPage(ctx.sender, extensionBase)) {
      throw new MiddlewareRejection(GUARD, `the ${key} service answers extension pages only`);
    }
    return next();
  });
}

export interface WorkerServices {
  api: ApiService;
  settings: SettingsService;
}

// Temporary: Exo cannot yet serve several services on one bus or pass the sender; remove when it can.
/**
 * Serve the token-bearing services on the worker's `bus`, guarded by
 * {@link refuseNonPages}. One service proxy carries both: each proxy
 * registers its own RPC handler, and a bus takes one per message name.
 */
export function serveWorkerServices(bus: MessageBus, extensionBase: string, services: WorkerServices): Unsubscribe {
  const offGuard = refuseNonPages(bus, extensionBase);
  const rpc = createServiceProxy(bus);
  const offs = [
    rpc.registerService(settingsService.key, services.settings),
    rpc.registerService(apiService.key, services.api),
  ];
  return () => {
    for (const off of offs) off();
    offGuard();
  };
}
