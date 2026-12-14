// Runtime registration of the content script for the sites the user has
// granted, the configured server's origin always left out. The only module
// that knows what gets registered and how. The worker entrypoint passes
// Exo's registerForGrantedOrigins, so app code stays free of CLI imports.

import { isCapturable } from '../url/normalize';

/** A content script registered at runtime (Exo's RuntimeContentScriptSpec). */
export interface ContentScriptSpec {
  id: string;
  /** Built file paths, relative to the extension root. */
  js: string[];
  matches: string[];
  /** Re-read on every registration round (Exo calls it each time). */
  excludeMatches?: () => Promise<string[]>;
}

/** What Exo's registrar resolves with. */
export interface RegistrarHandle {
  /** Re-run registration now; never rejects for a failing spec. */
  refresh(): Promise<void>;
}

/**
 * Registers each spec for the granted subset of its matches minus its
 * exclusions, keeps it in sync with grants, and reports a spec it could
 * not reconcile through `onError` (Exo's registerForGrantedOrigins).
 */
export type Registrar = (
  specs: ContentScriptSpec[],
  options: { onError(error: unknown, id: string): void },
) => Promise<RegistrarHandle>;

/** The built content script (src/entrypoints/content.ts), for http and https pages the user grants. */
export const CONTENT_SCRIPT: Omit<ContentScriptSpec, 'excludeMatches'> = {
  id: 'ctxt-content',
  js: ['content-scripts/content.js'],
  matches: ['*://*/*'],
};

/** The exclusion that covers every page: nothing is registered. */
export const NOWHERE: readonly string[] = ['<all_urls>'];

export interface RegistrationDeps {
  registrar: Registrar;
  /**
   * Whether the browser exposes a registration API now: `scripting` is an
   * optional permission, so the registrar starts once it is granted.
   */
  available(): boolean;
  /** The configured server URL; null for none. May reject (unreadable). */
  serverUrl(): Promise<string | null>;
  /** The host match pattern of a URL on this build's browser; null for a URL that has none. */
  pattern(url: string): string | null;
  /** Whether host access for `pattern` is granted. */
  granted(pattern: string): Promise<boolean>;
  /** A round left the script as it was (the browser refused a pattern); the spec id only. */
  onError?(id: string): void;
}

/**
 * The content script on the pages the user granted, never on the
 * configured server (ADR-092 rules 11, 12): `<all_urls>`-wide grants
 * cover the server's own pages, where the script would offer capture on
 * the server UI and widen the content-script surface on that origin.
 *
 * The exclusion is read from the settings on every round. With no server,
 * an unreadable one or one with no host pattern, the exclusion is
 * NOWHERE, so the registration is removed rather than left excluding a
 * server that is no longer configured. `refresh()` after a server change;
 * grants added or removed re-run on their own (Exo listens).
 */
export class ContentScriptRegistration {
  private handle: Promise<RegistrarHandle | null> | null = null;
  private chain: Promise<void> = Promise.resolve();
  private failed = false;

  constructor(private readonly deps: RegistrationDeps) {}

  /** Start the registrar if the browser allows it now and it has not started. */
  start(): Promise<void> {
    return this.serial(async () => {
      await this.started();
    });
  }

  /** Start, or re-run registration (after a server change). */
  refresh(): Promise<void> {
    return this.serial(async () => {
      const fresh = this.handle === null;
      const handle = await this.started();
      if (handle && !fresh) {
        this.failed = false;
        await handle.refresh();
      }
    });
  }

  /**
   * Whether the content script runs on `url` now: registered without a
   * failed round, an http(s) page, not on the server's host pattern, and
   * granted. What the browser decides, read the same way.
   */
  async runsOn(url: string): Promise<boolean> {
    if (this.handle === null || (await this.handle) === null || this.failed) return false;
    if (!isCapturable(url)) return false;
    const page = this.deps.pattern(url);
    if (page === null) return false;
    const excluded = await this.excluded();
    if (excluded === NOWHERE || excluded.includes(page)) return false;
    return this.deps.granted(page);
  }

  /** The server's host pattern, or NOWHERE when there is no usable server. */
  private async excluded(): Promise<readonly string[]> {
    let server: string | null;
    try {
      server = await this.deps.serverUrl();
    } catch {
      return NOWHERE;
    }
    const pattern = server ? this.deps.pattern(server) : null;
    return pattern === null ? NOWHERE : [pattern];
  }

  private started(): Promise<RegistrarHandle | null> {
    if (this.handle !== null) return this.handle;
    if (!this.deps.available()) return Promise.resolve(null);
    this.failed = false;
    const handle = this.deps
      .registrar([{ ...CONTENT_SCRIPT, excludeMatches: async () => [...(await this.excluded())] }], {
        onError: (_error, id) => {
          this.failed = true;
          this.deps.onError?.(id);
        },
      })
      .catch((): null => {
        // Not started after all: the next start or refresh tries again.
        this.handle = null;
        return null;
      });
    this.handle = handle;
    return handle;
  }

  private serial(run: () => Promise<void>): Promise<void> {
    const next = this.chain.then(run);
    this.chain = next.catch(() => undefined);
    return next;
  }
}
