// Runtime registration of the content script for the origins the user has
// granted. The only module that knows what gets registered and how: a later
// move to chrome.scripting.registerContentScripts changes this file alone.
// The worker entrypoint passes Exo's registerForGrantedOrigins, so app code
// stays free of CLI imports.

/** A content script registered at runtime (Exo's RuntimeContentScriptSpec). */
export interface ContentScriptSpec {
  id: string;
  /** Built file paths, relative to the extension root. */
  js: string[];
  matches: string[];
}

/** Registers each spec for the granted subset of its matches and keeps it in sync with grants. */
export type Registrar = (specs: ContentScriptSpec[]) => Promise<void>;

/** The built content script (src/entrypoints/content.ts), for any page the user grants. */
export const CONTENT_SCRIPT: ContentScriptSpec = {
  id: 'ctxt-content',
  js: ['content-scripts/content.js'],
  matches: ['<all_urls>'],
};

/**
 * Register the content script for the granted origins. Not called yet: the
 * granted set includes the server origin once the user connects, so the
 * call must leave that origin out (src/entrypoints/background.ts).
 */
export function registerContentScript(register: Registrar): Promise<void> {
  return register([CONTENT_SCRIPT]);
}
