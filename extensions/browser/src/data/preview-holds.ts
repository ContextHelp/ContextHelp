import { PersistentPort, type PortLike } from '@exo/messaging';
import type { FormPreview, HoldMessage } from '../services/preview';

export interface PreviewHoldsOptions {
  /** Open the preview port to the worker (`runtime.connect({ name: PREVIEW_PORT })`). */
  connect: () => PortLike;
  /** Timer hooks for tests. */
  setTimer?: (fn: () => void, ms: number) => unknown;
  clearTimer?: (handle: unknown) => void;
}

/**
 * The side panel's preview holds (FR-23), over one port opened on the
 * first hold and kept while the panel lives: the worker lets go of every
 * tab the port held when it closes, so a panel closed without cleanup
 * leaves no preview behind. A port the worker closed (it restarted) is
 * reopened and holds again the tabs still held; a release while it was
 * closed is not sent, the worker already let go.
 */
export function createPreviewHolds({ connect, setTimer, clearTimer }: PreviewHoldsOptions): FormPreview {
  const held = new Set<number>();
  let live: PortLike | undefined;
  let port: PersistentPort | undefined;

  const post = (m: HoldMessage) => {
    try {
      live?.postMessage(m);
    } catch {
      // Closed: the worker let go; the reconnect holds `held` again.
    }
  };

  const open = () => {
    port = new PersistentPort({
      connect: () => {
        const p = connect();
        live = p;
        p.onDisconnect.addListener(() => {
          if (live === p) live = undefined;
        });
        for (const tabId of held) post({ hold: tabId });
        return p;
      },
      initialBackoffMs: 250,
      maxBackoffMs: 5000,
      ...(setTimer ? { setTimer } : {}),
      ...(clearTimer ? { clearTimer } : {}),
    });
  };

  return {
    hold(tabId) {
      held.add(tabId);
      if (!port) open();
      else post({ hold: tabId });
    },
    release(tabId) {
      if (held.delete(tabId)) post({ release: tabId });
    },
  };
}
