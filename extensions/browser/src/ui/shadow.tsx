import type { ReactNode } from 'react';
import { createRoot } from 'react-dom/client';
import { PortalContainerProvider } from './portal';

/**
 * `@property` rules only register at document level; inside a shadow root
 * they are ignored, so Tailwind utilities that rely on a registered initial
 * value (shadows, rings, transforms) would read an unset variable. Give
 * every registered property its initial value inside the root instead.
 */
export function shadowSafeCss(css: string): string {
  const decls: string[] = [];
  for (const m of css.matchAll(/@property\s+(--[\w-]+)\s*\{([^}]*)\}/g)) {
    const init = /initial-value\s*:\s*([^;]+)/.exec(m[2])?.[1].trim();
    decls.push(`${m[1]}:${init ?? 'initial'}`);
  }
  if (decls.length === 0) return css;
  return `${css}\n@layer properties{:host,*,::before,::after,::backdrop{${decls.join(';')}}}`;
}

export interface ShadowMount {
  render(node: ReactNode): void;
  unmount(): void;
  /** The shadow root; closed roots are reachable only through this handle. */
  readonly root: ShadowRoot;
}

function canAdopt(root: ShadowRoot): boolean {
  return (
    typeof CSSStyleSheet === 'function' &&
    typeof CSSStyleSheet.prototype.replaceSync === 'function' &&
    'adoptedStyleSheets' in root
  );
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
  const root = host.attachShadow({ mode });
  const sheet = shadowSafeCss(css);
  if (canAdopt(root)) {
    const s = new CSSStyleSheet();
    s.replaceSync(sheet);
    root.adoptedStyleSheets = [s];
  } else {
    const style = document.createElement('style');
    style.textContent = sheet;
    root.append(style);
  }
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
