import { ArrowLeft } from 'lucide-react';
import { useEffect, useRef, useState, useSyncExternalStore, type ReactNode } from 'react';
import type { EventFeed } from '../../data/events';
import { DataProvider } from '../../data/provider';
import type { KnowledgeSource } from '../../data/source';
import { followHandoff, type RouteStore, type SwitcherStore } from '../../routes/handoff';
import { createMemoryHistory, type RouteHistory } from '../../routes/history';
import { RouteRoot } from '../../routes/RouteRoot';
import { toPath } from '../../routes/targets';
import { Button } from '../../ui/primitives/button';
import { RenderErrorBoundary } from './RenderError';
import { SidebarHeader } from './SidebarHeader';

export interface SidebarProps {
  source: KnowledgeSource;
  /** Where the worker's navigate() leaves routes for the sidebar. */
  routes: RouteStore;
  /** Where the switch-profile command leaves its request to open the profile list. */
  switcher: SwitcherStore;
  /** This sidebar's window; undefined when unknown (takes any route). */
  windowId: number | undefined;
  /** The switch-profile shortcut as the browser shows it; empty: none assigned. */
  shortcut?: string;
  /** The options view, shown in place of the capture form from the header's "Open options". */
  options: ReactNode;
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
 * Options in the panel, with a way back. Focus moves to it when it opens,
 * as it does to a new route's view, and back to where it was on Back.
 */
function OptionsView({ children, onBack }: { children: ReactNode; onBack: () => void }) {
  const ref = useRef<HTMLElement>(null);
  useEffect(() => {
    const before = document.activeElement;
    ref.current?.focus();
    return () => {
      if (before instanceof HTMLElement && before.isConnected) before.focus();
    };
  }, []);
  return (
    <>
      <Button type="button" variant="ghost" size="sm" className="self-start" onClick={onBack}>
        <ArrowLeft aria-hidden />
        Back
      </Button>
      <section ref={ref} tabIndex={-1} aria-label="Options" className="flex min-w-0 flex-col gap-3 outline-none">
        {children}
      </section>
    </>
  );
}

/**
 * The sidebar: the header (profile switcher and health) over every screen,
 * then the shared route components over in-memory history (the panel URL
 * never changes), opened on whatever route navigate() hands over. The
 * header's "Open options" shows options in place of the view until Back,
 * or until a route is handed over. A render error anywhere in it shows the
 * error view, never a blank panel.
 */
export function Sidebar({ source, routes, switcher, windowId, shortcut, options, home, events }: SidebarProps) {
  const [history] = useState(() => createMemoryHistory());
  const [showOptions, setShowOptions] = useState(false);
  useEffect(
    () =>
      followHandoff(routes, windowId, (path) => {
        setShowOptions(false);
        history.push(path);
      }),
    [routes, windowId, history],
  );
  return (
    <RenderErrorBoundary>
      <DataProvider source={source} events={events}>
        <RouteRoot
          history={history}
          home={home}
          view={showOptions ? <OptionsView onBack={() => setShowOptions(false)}>{options}</OptionsView> : undefined}
          header={
            <>
              <SidebarHeader switcher={switcher} windowId={windowId} shortcut={shortcut} openOptions={() => setShowOptions(true)} />
              <div className="flex w-full min-w-0 flex-col px-3 pt-2">
                <RecentLink history={history} />
              </div>
            </>
          }
        />
      </DataProvider>
    </RenderErrorBoundary>
  );
}
