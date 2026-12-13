import { createContext, useContext, type ReactNode } from 'react';

const PortalContainer = createContext<HTMLElement | null>(null);

/**
 * Where primitives portal their floating layers (popover, menu, hover card,
 * tooltip, dialog). Unset: document.body. In-page UI sets it to an element
 * inside its shadow root, so the layers stay under the root's stylesheet.
 */
export function PortalContainerProvider({
  container,
  children,
}: {
  container: HTMLElement | null;
  children: ReactNode;
}) {
  return <PortalContainer.Provider value={container}>{children}</PortalContainer.Provider>;
}

export function usePortalContainer(): HTMLElement | undefined {
  return useContext(PortalContainer) ?? undefined;
}
