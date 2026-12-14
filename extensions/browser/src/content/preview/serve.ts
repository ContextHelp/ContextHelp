/**
 * The content script's end of the worker's preview request (FR-23). The
 * request is checked and copied: only the pipeline name, include
 * selectors, whether blocks can be included, or the server label are
 * passed on, each bounded. The answer
 * says whether a preview is shown and nothing else.
 */
import type { MessageBus, Unsubscribe } from '@exo/types';
import {
  CONTENT_PREVIEW,
  MAX_PREVIEW_INCLUDE,
  MAX_PREVIEW_LABEL,
  MAX_PREVIEW_PIPELINE,
  MAX_PREVIEW_SELECTOR,
  UntrustedSender,
  fromWorker,
  type ContentProtocol,
} from '../protocol';
import type { PreviewSource } from './overlay';

/** The overlay, as the preview request drives it. */
export interface Previewer {
  show(source: PreviewSource): void;
  remove(): void;
}

function invalid(what: string): never {
  throw new TypeError(`content: invalid preview request (${what})`);
}

const isText = (v: unknown): v is string => typeof v === 'string';

/** The source to draw, or null to take the preview off; anything else is `TypeError`. */
function checkRequest(d: unknown): PreviewSource | null {
  if (typeof d !== 'object' || d === null) invalid('not an object');
  const v = d as Record<string, unknown>;
  switch (v.show) {
    case 'none':
      return null;
    case 'server':
      if (!isText(v.label) || v.label.length === 0 || v.label.length > MAX_PREVIEW_LABEL) invalid('label');
      return { kind: 'server', label: v.label };
    case 'page': {
      if (v.pipeline !== undefined && (!isText(v.pipeline) || v.pipeline.length > MAX_PREVIEW_PIPELINE)) invalid('pipeline');
      const include = v.include ?? [];
      if (!Array.isArray(include) || include.length > MAX_PREVIEW_INCLUDE) invalid('include');
      for (const sel of include as unknown[]) {
        if (!isText(sel) || sel.length === 0 || sel.length > MAX_PREVIEW_SELECTOR) invalid('include selector');
      }
      if (v.includable !== undefined && typeof v.includable !== 'boolean') invalid('includable');
      return {
        kind: 'page',
        ...(v.pipeline ? { pipeline: v.pipeline } : {}),
        include: [...(include as string[])],
        ...(v.includable ? { includable: true } : {}),
      };
    }
    default:
      invalid('show');
  }
}

/**
 * Answer the worker's preview request on `bus`. Only the worker may ask: a
 * page's own script (another content script) is refused. A preview that
 * fails to draw answers not shown.
 */
export function servePreview(bus: MessageBus<ContentProtocol>, previewer: Previewer): Unsubscribe {
  return bus.onMessage(CONTENT_PREVIEW, async ({ data, sender }) => {
    if (!fromWorker(sender)) throw new UntrustedSender();
    const source = checkRequest(data);
    if (source === null) {
      previewer.remove();
      return { shown: false };
    }
    try {
      previewer.show(source);
      return { shown: true };
    } catch {
      return { shown: false };
    }
  });
}
