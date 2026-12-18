import { defineContentScript } from '@exo/cli';
import { defineMessages } from '@exo/messaging';
import { LogLevel, Logger } from '@exo/splice';
import type { MessageBus } from '@exo/types';
import { startCard } from '../content/card/mount';
import { startCaptureMode } from '../content/mode/mode';
import { hidePreview, showPreview } from '../content/preview/overlay';
import { servePreview } from '../content/preview/serve';
import { CONTENT_NAMESPACE, serveCardOpener, serveContent, serveItems, servePickStop, serveSelection, serveUnmark } from '../content/protocol';
import { NoSelection, selectionText } from '../content/selection';
import type { ContentProtocol } from '../content/protocol';
import { startRepaint } from '../content/repaint/paint';
import { servePainter } from '../content/repaint/serve';
import { pageCaptureService, type PageCaptureService } from '../services/page-capture';
import css from '../content/card/card.css?inline';
import previewCss from '../content/preview/preview.css?inline';

/**
 * The in-page card's way to the worker: the page capture service, on a bus
 * opened on first use, with no event port.
 */
function pageCapture(): PageCaptureService {
  let proxy: ReturnType<typeof pageCaptureService.get> | undefined;
  const get = () =>
    (proxy ??= pageCaptureService.get({
      bus: defineMessages({ context: 'content-script', streams: false }) as unknown as MessageBus,
    }));
  return {
    defaults: (request) => get().defaults(request),
    stageSelection: (draft) => get().stageSelection(draft),
    stageElement: (draft) => get().stageElement(draft),
    stagePage: (draft) => get().stagePage(draft),
    stageNote: (draft) => get().stageNote(draft),
    include: (draft) => get().include(draft),
    stageItems: (draft) => get().stageItems(draft),
    unstageItems: (draft) => get().unstageItems(draft),
  };
}

// Page extraction, selection helper and element picker, served to the
// worker, the ingest preview the worker shows and removes, and the in-page
// capture card, which opens on a selection release
// or when the worker asks (a command or menu click), and gets its defaults
// and stages through the one worker service content scripts reach; after
// its first capture, capture mode stages each further selection, a picked
// element, the whole page, a note or list items the same way (the worker
// reads an element or the page itself; list items come with their fields,
// checked by the worker); the ingest preview includes a dropped block
// anyway the same way (the worker reads the block). The worker hands it the
// page's highlights to repaint, with a read-only hover card; it answers ids
// only. It never
// calls the server, never reads
// extension storage and never sees the token.
// Not in the manifest: the worker registers it at runtime on the http(s)
// sites the user has granted, the configured server's origin always left
// out, and nothing is registered while no usable server is set (see
// src/permissions/register.ts). `matches` is only the build input.
export default defineContentScript({
  matches: ['<all_urls>'],
  main() {
    // Missing selectors are the normal case on most pages; keep the page's
    // console clean.
    Logger.setLevel(LogLevel.ERROR);
    const bus = defineMessages<ContentProtocol>({ context: 'content-script', namespace: CONTENT_NAMESPACE });
    // The side panel's picks draw the picker bar with the card's sheet.
    serveContent(bus, undefined, css);
    servePickStop(bus);
    const service = pageCapture();
    // Capture mode: on from the first capture until Done or Esc, staging
    // through the same service.
    const mode = startCaptureMode({ service, css });
    const card = startCard({ service, css, mode });
    serveCardOpener(bus, { open: (request) => card.open(request) });
    // Include anyway: a trusted click hands the block's selector to the worker.
    const includeAnyway = (block: { selector: string }) => service.include(block).then(() => undefined);
    servePreview(bus, { show: (source) => void showPreview(source, { css: previewCss, includeAnyway }), remove: hidePreview });
    // The worker's word that pending captures left (×, Discard all): their marks go.
    serveUnmark(bus, { remove: (captureId) => mode.unmark(captureId) });
    // The sidebar's Scope block, through the worker: the item picker's counts, and all on this page.
    serveItems(bus, mode.items);
    // The sidebar's Selection tab, through the worker: what is selected right now, '' for nothing.
    serveSelection(bus, () => {
      try {
        return selectionText();
      } catch (err) {
        if (err instanceof NoSelection) return '';
        throw err;
      }
    });
    servePainter(bus, startRepaint({ css }));
  },
});
