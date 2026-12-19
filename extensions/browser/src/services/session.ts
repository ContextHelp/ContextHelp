import { defineService } from '@exo/messaging';
import type { FieldView } from '../models/settings';

/** The session's profile as pages see it. */
// Type alias, not an interface: it crosses the message bus.
export type SessionView = {
  /**
   * The profile captures use: the one picked this session on the saved
   * server, else the options default when it can be read and is set; null:
   * neither (also while the server setting cannot be read).
   */
  activeProfile: string | null;
  /** The options default as saved (empty: none set); no value when it cannot be read. */
  defaultProfile: FieldView<string>;
  /**
   * The saved server as the panel names it: its instance name, else its host (with its port when
   * set, never credentials); null: none saved, or unknown.
   */
  server: string | null;
  /** Set when a server may be saved but cannot be named: the setting cannot be read, or no host is left in it. */
  serverUnknown?: true;
  /** Origin of the saved server, the active one; absent while the server setting cannot be read. */
  serverOrigin?: string;
};

/**
 * The sidebar's active profile, served by the worker to extension
 * pages only. Switching never changes the options default ("make default"
 * goes through the settings service). `setActiveProfile(null)` goes back to
 * the options default. Rejects a slug that is not a short single-line string,
 * and any pick while the server setting cannot be read (`SettingsUnavailable`).
 */
export interface SessionService {
  get(): Promise<SessionView>;
  setActiveProfile(slug: string | null): Promise<SessionView>;
}

export const sessionService = defineService<SessionService>('session');
