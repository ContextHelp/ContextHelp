import { sameOrigin } from './env/server-url.ts';

interface ServerEntry {
  url: string;
  token: string;
}

/**
 * The token to store when the server settings are saved. A token belongs
 * to the server it was issued by: when the origin changes, the old token is
 * dropped (`cleared`) unless the user entered a different one for the new
 * server.
 */
export function tokenToSave(saved: ServerEntry, next: ServerEntry): { token: string; cleared: boolean } {
  if (sameOrigin(saved.url, next.url) || next.token !== saved.token) {
    return { token: next.token, cleared: false };
  }
  return { token: '', cleared: saved.token !== '' };
}
