import { defineContentScript } from '@exo/cli';
import { defineMessages } from '@exo/messaging';
import { LogLevel, Logger } from '@exo/splice';
import { CONTENT_NAMESPACE, serveContent } from '../content/protocol';
import type { ContentProtocol } from '../content/protocol';

// Page extraction, selection helper and element picker, served to the
// worker. It never calls the server and never sees the token.
// Not in the manifest and not registered yet, so nothing injects it: the
// worker registers it at runtime for granted origins (see
// src/entrypoints/background.ts). `matches` is only the build input.
export default defineContentScript({
  matches: ['<all_urls>'],
  main() {
    // Missing selectors are the normal case on most pages; keep the page's
    // console clean.
    Logger.setLevel(LogLevel.ERROR);
    serveContent(defineMessages<ContentProtocol>({ context: 'content-script', namespace: CONTENT_NAMESPACE }));
  },
});
