import type { ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { attachStyledShadow } from '@ideacrafters/page-tools';
import { PortalContainerProvider } from './portal';

export interface ShadowMount {
  render(node: ReactNode): void;
  unmount(): void;
  /** The shadow root; closed roots are reachable only through this handle. */
  readonly root: ShadowRoot;
}

/**
 * Mount React UI in a shadow root on `host`, for UI drawn inside web pages.
 * The stylesheet goes into the root (adopted where supported, else a
 * `<style>`), and primitives portal into a container inside the root, so
 * popovers and menus stay styled and out of the page's reach. Closed by
 * default: the page cannot read stance or note text from it.
 */
export function mountInShadow(
  host: HTMLElement,
  { css, mode = 'closed' }: { css: string; mode?: ShadowRootMode },
): ShadowMount {
  const root = attachStyledShadow(host, { css, mode });
  const app = document.createElement('div');
  const portal = document.createElement('div');
  portal.dataset.portal = '';
  root.append(app, portal);
  const react = createRoot(app);
  return {
    root,
    render(node) {
      react.render(<PortalContainerProvider container={portal}>{node}</PortalContainerProvider>);
    },
    unmount() {
      react.unmount();
      root.replaceChildren();
    },
  };
}
