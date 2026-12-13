/**
 * jsdom gaps Radix and cmdk touch (layout observers, pointer capture,
 * scrolling, media queries). Test-only; import before rendering primitives.
 */
class NoopResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

export function installDomShims(): void {
  const g = globalThis as Record<string, unknown>;
  g.ResizeObserver ??= NoopResizeObserver;
  const proto = Element.prototype as unknown as Record<string, unknown>;
  proto.scrollIntoView ??= () => {};
  proto.hasPointerCapture ??= () => false;
  proto.setPointerCapture ??= () => {};
  proto.releasePointerCapture ??= () => {};
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
}

/** Every class token used under `el`, deduplicated. */
export function classesIn(el: ParentNode): string[] {
  const out = new Set<string>();
  for (const node of Array.from(el.querySelectorAll('[class]'))) {
    for (const c of (node.getAttribute('class') ?? '').split(/\s+/)) if (c) out.add(c);
  }
  return [...out];
}
