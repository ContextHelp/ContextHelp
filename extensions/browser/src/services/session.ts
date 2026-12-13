import { defineService } from '@exo/messaging';

/** The session's profile as pages see it. */
export interface SessionView {
  /** The profile captures and reads use: the one picked this session, else the options default; null: neither. */
  activeProfile: string | null;
  /** The options default; null: none set. */
  defaultProfile: string | null;
}

/**
 * The sidebar's active profile (FR-22), served by the worker to extension
 * pages only. Switching never changes the options default ("make default"
 * goes through the settings service). `setActiveProfile(null)` goes back to
 * the options default. Rejects a slug that is not a short single-line string.
 */
export interface SessionService {
  get(): Promise<SessionView>;
  setActiveProfile(slug: string | null): Promise<SessionView>;
}

export const sessionService = defineService<SessionService>('session');
