/** The API token and the server origin it was saved for. */
export interface BoundToken {
  origin: string;
  token: string;
}

export const NO_TOKEN: BoundToken = { origin: '', token: '' };

/** Scheme, host and port of `url`; empty if it does not parse. */
function originOf(url: string): string {
  try {
    const { origin } = new URL(url.trim());
    return origin === 'null' ? '' : origin;
  } catch {
    return '';
  }
}

/**
 * The token to send to `serverUrl`: the saved one only when the server is
 * on the origin the token was saved for, else none. A server URL changed
 * behind the worker's back (another context writing storage) so never
 * receives the token.
 */
export function tokenFor(bound: BoundToken, serverUrl: string): string {
  const origin = originOf(serverUrl);
  return bound.token !== '' && origin !== '' && origin === bound.origin ? bound.token : '';
}

/**
 * The token to keep when the settings are saved with `serverUrl`. An
 * `entered` token is bound to that server's origin (empty removes it).
 * Without one, the saved token stays while the origin stays; when the
 * server changes it is dropped (`cleared`), and the user enters the token
 * for the new server.
 */
export function bindToken(
  saved: BoundToken,
  serverUrl: string,
  entered?: string,
): { bound: BoundToken; cleared: boolean } {
  const origin = originOf(serverUrl);
  if (entered !== undefined && origin !== '') {
    return { bound: entered === '' ? NO_TOKEN : { origin, token: entered }, cleared: false };
  }
  if (entered === undefined && tokenFor(saved, serverUrl) !== '') {
    return { bound: saved, cleared: false };
  }
  return { bound: NO_TOKEN, cleared: saved.token !== '' };
}
