// Context menus. Created on install and update, not on every start: the
// browser keeps them between worker runs. The click listener is registered
// on every start. A click is a user gesture: navigate() opens the panel
// inside it, before any await, on the clicked tab (Chrome) or in the current
// window (Firefox); see gestures.ts.
//
// Firefox, https://developer.mozilla.org/en-US/docs/Mozilla/Add-ons/WebExtensions/API/menus/create
// ("Creating menus in persistent and non-persistent extensions"): with an
// event page "menus persist across browser and extension restarts. You call
// `menus.create` (with a menu-specific ID) from within a `runtime.onInstalled`
// listener."
// Chrome, https://developer.chrome.com/docs/extensions/develop/concepts/service-workers/lifecycle
// (runtime.onInstalled): "Use this event to set a state or for one-time
// initialization, such as a context menu". The page names menus as one-time
// setup; it has no sentence that says outright that they persist.
import { gestureTab, openThenCapture, type Gestures, type Tab } from './gestures';
import { HOME } from './routes/targets';
import type { ExtractKind } from './services/contracts';

type Context = 'page' | 'selection' | 'link' | 'editable' | 'image' | 'video' | 'audio' | 'frame' | 'action';

/**
 * Everywhere on a web page, not the toolbar button: element capture is
 * offered wherever the right-click lands ('all' would add the toolbar
 * menu, which holds only "Open side panel").
 */
export const CONTENT_CONTEXTS = ['page', 'selection', 'link', 'editable', 'image', 'video', 'audio', 'frame'] as const;

declare const chrome: {
  contextMenus: {
    create(item: { id: string; title: string; contexts: Context[] }): void;
    removeAll(): Promise<void>;
    onClicked: { addListener(cb: (info: { menuItemId: string | number }, tab?: Tab) => void): void };
  };
  runtime: { onInstalled: { addListener(cb: (details: { reason: string }) => void): void } };
};

// The browser lists an extension's items in the order they are created:
// on a selection, selection first, then page and element.
export const MENUS = [
  { id: 'clip-selection', title: 'Capture selection to ctxt', contexts: ['selection'] },
  { id: 'clip-page', title: 'Capture page to ctxt', contexts: ['page', 'selection'] },
  { id: 'clip-element', title: 'Capture element to ctxt', contexts: CONTENT_CONTEXTS },
  { id: 'open-panel', title: 'Open ctxt side panel', contexts: ['page'] },
  { id: 'open-panel-toolbar', title: 'Open side panel', contexts: ['action'] },
] as const satisfies ReadonlyArray<{ id: string; title: string; contexts: readonly Context[] }>;

const CLIPS: Record<string, ExtractKind> = {
  'clip-page': 'page',
  'clip-selection': 'selection',
  'clip-element': 'element',
};

/** Replace this extension's menu items with MENUS. */
export async function createMenus(): Promise<void> {
  await chrome.contextMenus.removeAll();
  for (const { id, title, contexts } of MENUS) {
    chrome.contextMenus.create({ id, title, contexts: [...contexts] });
  }
}

/**
 * Run one menu item for the clicked tab. Not async: navigate() opens the
 * panel synchronously, while the gesture holds.
 */
export function handleMenuClick(id: string, clicked: Tab | undefined, g: Gestures): Promise<void> {
  const tab = gestureTab(clicked);
  const at = { tabId: tab?.id, windowId: tab?.windowId };
  const kind = CLIPS[id];
  if (kind) return openThenCapture(at, kind, tab, g);
  if (id === 'open-panel' || id === 'open-panel-toolbar') return g.navigate(HOME, at);
  return Promise.resolve();
}

/** Create the menus on install and update, and listen for clicks; call at the worker's top level. */
export function registerMenus(g: Gestures): void {
  chrome.runtime.onInstalled.addListener(() => {
    createMenus().catch((err: unknown) => console.error('menus: create:', err));
  });
  chrome.contextMenus.onClicked.addListener((info, tab) => {
    const id = String(info.menuItemId);
    handleMenuClick(id, tab, g).catch((err: unknown) => console.error(`menus: ${id}:`, err));
  });
}
