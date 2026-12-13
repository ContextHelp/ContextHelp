import { defineService } from '@exo/messaging';
import type { Target } from '../routes/targets';

export type { Target } from '../routes/targets';

/** Where the gesture behind a navigation came from (the clicked tab, the command's window). */
export interface Opening {
  tabId?: number;
  windowId?: number;
}

/**
 * The one place that decides where a target opens (DR-4): the sidebar
 * today; a surface such as a full-tab dashboard registers in the worker to
 * claim targets. Menus, commands, the omnibox and "open" links call it.
 * Opening the panel needs a live user gesture: a call over RPC from a page
 * carries none, so there it only moves an already open sidebar.
 */
export interface NavigateService {
  navigate(target: Target, at?: Opening): Promise<void>;
}

export const navigateService = defineService<NavigateService>('navigate');
