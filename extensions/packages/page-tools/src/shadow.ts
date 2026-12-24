/**
 * `@property` rules only register at document level; inside a shadow root
 * they are ignored, so utilities that rely on a registered initial value
 * (Tailwind's shadows, rings, transforms) would read an unset variable.
 * Give every registered property its initial value inside the root instead.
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

function canAdopt(root: ShadowRoot): boolean {
  return (
    typeof CSSStyleSheet === 'function' &&
    typeof CSSStyleSheet.prototype.replaceSync === 'function' &&
    'adoptedStyleSheets' in root
  );
}

/**
 * A shadow root on `host` with `css` in it, adopted where supported, else as
 * a `<style>`: the page's styles stay out, and these stay in. Closed by
 * default: the page cannot read what is drawn or typed in it.
 */
export function attachStyledShadow(
  host: HTMLElement,
  { css, mode = 'closed' }: { css: string; mode?: ShadowRootMode },
): ShadowRoot {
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
  return root;
}
