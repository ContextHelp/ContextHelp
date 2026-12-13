import { createBus, createExtensionTransport } from '@exo/messaging';
import type { RuntimeLike } from '@exo/messaging';
import type { ServiceAllow, Unsubscribe } from '@exo/types';

/** The event the worker sends extension pages after any settings write. It carries nothing. */
export const SETTINGS_CHANGED = 'settings:changed';

/**
 * Only extension pages of this extension may announce a change here (the
 * worker included): a content script's one-shot event is dropped, as on
 * the worker's own bus (src/worker/serve.ts).
 */
const PAGES_ONLY = 'extension-pages' satisfies ServiceAllow;

type Events = { [SETTINGS_CHANGED]: (data: Record<string, never>) => void };

let bus: ReturnType<typeof createBus<Events>> | undefined;

declare const browser: { runtime?: RuntimeLike };
declare const chrome: { runtime?: RuntimeLike };

/** The extension runtime: `browser` where it exists (Firefox), else `chrome`. */
function ambientRuntime(): RuntimeLike {
  let runtime: RuntimeLike | undefined;
  try {
    runtime = browser.runtime;
  } catch {
    // No `browser` global (Chrome).
  }
  try {
    runtime ??= chrome.runtime;
  } catch {
    // Neither: not an extension page.
  }
  if (!runtime) throw new Error('settings events: no extension runtime');
  return runtime;
}

/**
 * Calls `listener` whenever the worker says the settings changed; the page
 * then reads them again from the settings service. Returns the unsubscribe.
 */
export function watchSettingsChanged(listener: () => void, runtime: RuntimeLike = ambientRuntime()): Unsubscribe {
  bus ??= createBus<Events>({
    transport: createExtensionTransport({ runtime, context: 'sidepanel', allowPeers: PAGES_ONLY, streams: false }),
    context: 'sidepanel',
  });
  return bus.subscribe(SETTINGS_CHANGED, () => listener());
}
