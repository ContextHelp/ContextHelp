/** The server a draft request goes to, as the hosted decision reads it. */
export interface HostedServer {
  serverUrl: string;
}

/**
 * Whether requests carrying a draft ask the server to keep it off hosted
 * backends: `no_hosted_model` on suggest drafts, `no_hosted_embedding` on
 * related. The one place that decides it. True for every server: there is
 * no per-server hosted opt-in yet. A server opted in gets false here, and
 * its requests then go without the flags.
 */
export function refusesHosted(server: HostedServer): boolean {
  void server;
  return true;
}
