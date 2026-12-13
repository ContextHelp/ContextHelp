import { useEffect, useState, type ReactNode } from 'react';
import { DataProvider } from '../../data/provider';
import type { KnowledgeSource } from '../../data/source';
import { followHandoff, type RouteStore } from '../../routes/handoff';
import { createMemoryHistory } from '../../routes/history';
import { RouteRoot } from '../../routes/RouteRoot';

export interface SidebarProps {
  source: KnowledgeSource;
  /** Where the worker's navigate() leaves routes for the sidebar. */
  routes: RouteStore;
  /** This sidebar's window; undefined when unknown (takes any route). */
  windowId: number | undefined;
  /** The start view: the capture form. */
  home: ReactNode;
}

/**
 * The sidebar: the shared route components over in-memory history (the
 * panel URL never changes), opened on whatever route navigate() hands over.
 */
export function Sidebar({ source, routes, windowId, home }: SidebarProps) {
  const [history] = useState(() => createMemoryHistory());
  useEffect(() => followHandoff(routes, windowId, (path) => history.push(path)), [routes, windowId, history]);
  return (
    <DataProvider source={source}>
      <RouteRoot history={history} home={home} />
    </DataProvider>
  );
}
