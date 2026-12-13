import { defineContentScript } from '@exo/cli';
import { defineMessages } from '@exo/messaging';
import { LogLevel, Logger } from '@exo/splice';
import { CONTENT_NAMESPACE, serveContent } from '../content/protocol';
import type { ContentProtocol } from '../content/protocol';

// Page extraction, selection helper and element picker, served to the
// worker. Host access is a runtime grant (see exo.config.ts), so the
// script runs only on origins the user has granted. It never calls the
// server and never sees the token.
export default defineContentScript({
  matches: ['<all_urls>'],
  main() {
    // Missing selectors are the normal case on most pages; keep the page's
    // console clean.
    Logger.setLevel(LogLevel.ERROR);
    serveContent(defineMessages<ContentProtocol>({ context: 'content-script', namespace: CONTENT_NAMESPACE }));
  },
});
