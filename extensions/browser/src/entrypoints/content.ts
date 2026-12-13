import { defineContentScript } from '@exo/cli';
import { defineMessages } from '@exo/messaging';
import { LogLevel, Logger } from '@exo/splice';
import type { MessageBus } from '@exo/types';
import { startCard } from '../content/card/mount';
import { highlightStanceDefault } from '../content/card/stance-default';
import { CONTENT_NAMESPACE, serveContent } from '../content/protocol';
import type { ContentProtocol } from '../content/protocol';
import { pageCaptureService, type PageCaptureService } from '../services/page-capture';
import css from '../ui/styles.css?inline';

/**
 * The in-page card's way to the worker: the page capture service, on a bus
 * opened on first use, with no event port.
 */
function pageCapture(): Pick<PageCaptureService, 'stageSelection'> {
  let proxy: ReturnType<typeof pageCaptureService.get> | undefined;
  return {
    stageSelection(draft) {
      proxy ??= pageCaptureService.get({
        bus: defineMessages({ context: 'content-script', streams: false }) as unknown as MessageBus,
      });
      return proxy.stageSelection(draft);
    },
  };
}

// Page extraction, selection helper and element picker, served to the
// worker, and the in-page capture card, which stages through the one
// worker service content scripts reach. It never calls the server and
// never sees the token.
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
    startCard({ service: pageCapture(), stanceDefault: highlightStanceDefault, css });
  },
});
