import { useEffect, useState, useSyncExternalStore, type ReactNode } from 'react';
import type { EventFeed } from '../../data/events';
import { DataProvider } from '../../data/provider';
import type { KnowledgeSource } from '../../data/source';
import { followHandoff, type RouteStore } from '../../routes/handoff';
import { createMemoryHistory, type RouteHistory } from '../../routes/history';
import { RouteRoot } from '../../routes/RouteRoot';
import { toPath } from '../../routes/targets';
import { Button } from '../../ui/primitives/button';

export interface SidebarProps {
  source: KnowledgeSource;
  /** Where the worker's navigate() leaves routes for the sidebar. */
  routes: RouteStore;
  /** This sidebar's window; undefined when unknown (takes any route). */
  windowId: number | undefined;
  /** The start view: the capture form. */
  home: ReactNode;
  /** The server's events as the worker relays them; holding it keeps the worker's stream open. */
  events?: EventFeed;
}

const RECENT = toPath({ kind: 'recent' });

/** The link to Recent captures, on every view but that one. */
function RecentLink({ history }: { history: RouteHistory }) {
  const location = useSyncExternalStore(history.subscribe, history.location, history.location);
  if (location === RECENT) return null;
  return (
    <Button type="button" variant="ghost" size="sm" className="self-end" onClick={() => history.push(RECENT)}>
      Recent captures
    </Button>
  );
}

/**
 * The sidebar: the shared route components over in-memory history (the
 * panel URL never changes), opened on whatever route navigate() hands over.
 */
export function Sidebar({ source, routes, windowId, home, events }: SidebarProps) {
  const [history] = useState(() => createMemoryHistory());
  useEffect(() => followHandoff(routes, windowId, (path) => history.push(path)), [routes, windowId, history]);
  return (
    <DataProvider source={source} events={events}>
      <div className="flex w-full min-w-0 flex-col px-3 pt-2">
        <RecentLink history={history} />
      </div>
      <RouteRoot history={history} home={home} />
    </DataProvider>
  );
}
