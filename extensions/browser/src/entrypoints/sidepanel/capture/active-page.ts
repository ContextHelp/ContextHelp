import { useEffect, useState } from 'react';
import type { Page } from '../../../page';

/** The browser's active tab, as the sidebar reads it. */
export interface ActivePageSource {
  activePage(): Promise<Page>;
  /** Calls back when the active tab changes; returns the unsubscribe. */
  watchActivePage(onChange: () => void): () => void;
}

/** The active tab, read again whenever another tab becomes active or the page changes. */
export function useActivePage(s: ActivePageSource): Page | null {
  const [page, setPage] = useState<Page | null>(null);
  useEffect(() => {
    let live = true;
    const read = () =>
      void s.activePage().then(
        (p) => live && setPage(p),
        () => live && setPage({ title: '', url: '' }),
      );
    read();
    const off = s.watchActivePage(read);
    return () => {
      live = false;
      off();
    };
  }, [s]);
  return page;
}
