import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type ReactNode, type RefObject } from 'react';
import { useRetestConnection } from '../../data/capture-hooks';
import type { EventFeed } from '../../data/events';
import { useProfiles, useSession } from '../../data/hooks';
import { DataProvider } from '../../data/provider';
import type { KnowledgeSource } from '../../data/source';
import { followHandoff, followHandoffOf, type RouteStore, type SwitcherStore } from '../../routes/handoff';
import { createMemoryHistory } from '../../routes/history';
import { ROUTE_NAV, RouteRoot } from '../../routes/RouteRoot';
import { HOME, toPath } from '../../routes/targets';
import { ProfileSwitcher } from '../../ui/composites/ProfileSwitcher';
import { Skeleton } from '../../ui/primitives/skeleton';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '../../ui/primitives/tabs';
import type { SettingsPageName } from '../options/Settings';
import { FooterSlotProvider } from './footer-action';
import { OpenOptionsContext } from './open-options';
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
  /**
   * Settings, shown in place of the view by `openSettings`; given the
   * function that closes them (their root's Back) and the page they open
   * on (none: their root).
   */
  options: (close: () => void, page?: SettingsPageName) => ReactNode;
  /** The start view: the capture form. Its primary action goes to the footer (FooterAction). */
  home: ReactNode;
  /** The server's events as the worker relays them; holding it keeps the worker's stream open. */
  events?: EventFeed;
}

const CAPTURE = toPath(HOME);
const RECENT = toPath({ kind: 'recent' });
/** The nav's tabs by the path each opens. */
const NAV = [
  { value: 'capture', path: CAPTURE, label: 'Capture' },
  { value: 'recent', path: RECENT, label: 'Recent' },
] as const;

/**
 * Settings in the panel. Focus moves into them when they open (their
 * heading takes it), and back to where it was when they close; to the
 * gear when that is gone (the alert's way to settings hides while they
 * show). Closing them tests the connection again: the server or token may
 * be fixed.
 */
function SettingsView({ children, fallback }: { children: ReactNode; fallback: RefObject<HTMLButtonElement | null> }) {
  const retest = useRetestConnection();
  useEffect(() => {
    const before = document.activeElement;
    return () => {
      retest();
      // The body: what had focus went as they opened (the alert's way to them).
      if (before instanceof HTMLElement && before !== document.body && before.isConnected) before.focus();
      else fallback.current?.focus();
    };
  }, [retest, fallback]);
  return (
    <section aria-label="Settings" className="-m-4 flex min-w-0 flex-col">
      {children}
    </section>
  );
}

interface FooterProps {
  shortcut?: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Where the view's primary action is drawn. */
  slot: (el: HTMLDivElement | null) => void;
}

/**
 * The Capture view's footer, kept at the bottom of the panel: where
 * captures go ("Saving to server › profile", which opens the profile list)
 * and, at the end, the view's primary action.
 */
function SidebarFooter({ shortcut, open, onOpenChange, slot }: FooterProps) {
  const profiles = useProfiles();
  const session = useSession();
  const loading = profiles.isLoading || session.isLoading;
  const ref = useRef<HTMLElement>(null);
  // A field scrolled into view (focus, find) stops above the footer, not
  // under it: the page's scroll padding is the footer as tall as it is drawn.
  useLayoutEffect(() => {
    const root = document.documentElement;
    const el = ref.current;
    if (!el) return;
    const fit = () => {
      root.style.scrollPaddingBottom = `${el.offsetHeight}px`;
    };
    fit();
    const watch = new ResizeObserver(fit);
    watch.observe(el);
    return () => {
      watch.disconnect();
      root.style.scrollPaddingBottom = '';
    };
  }, []);
  return (
    <footer
      ref={ref}
      className="sticky bottom-0 mt-auto flex min-w-0 items-center gap-3 border-t border-border bg-background px-4 py-3"
    >
      {loading ? (
        <Skeleton role="status" aria-label="Loading" className="h-10 w-40 min-w-0" />
      ) : (
        <ProfileSwitcher
          profiles={profiles.data ?? []}
          profilesFailed={!!profiles.error && !profiles.data}
          active={session.activeProfile}
          defaultProfile={session.defaultProfile}
          server={session.server}
          onSelect={(slug) => void session.setActiveProfile(slug)}
          {...(session.makeDefault ? { onMakeDefault: (slug: string) => void session.makeDefault!(slug) } : {})}
          shortcut={shortcut}
          open={open}
          onOpenChange={onOpenChange}
        />
      )}
      <div ref={slot} data-slot="footer-action" className="ml-auto flex shrink-0 items-center gap-2" />
    </footer>
  );
}

/**
 * The sidebar: the header (mark, server pill, settings gear) over every
 * screen, the Capture / Recent nav, then the shared route components over
 * in-memory history (the panel URL never changes), opened on whatever
 * route navigate() hands over. On Capture the footer says where captures
 * go and holds the form's primary action. The gear shows settings in
 * place of the view (`openSettings`) until their root's Back, or until a
 * route is handed over. The switch-profile command comes back to Capture
 * with the profile list open. A render error anywhere in it shows the
 * error view, never a blank panel.
 */
export function Sidebar({ source, routes, switcher, windowId, shortcut, options, home, events }: SidebarProps) {
  const [history] = useState(() => createMemoryHistory());
  const location = useSyncExternalStore(history.subscribe, history.location, history.location);
  // Settings in place of the view: null while they do not show, else the page they opened on.
  const [settings, setSettings] = useState<{ page?: SettingsPageName } | null>(null);
  const showOptions = settings !== null;
  const gear = useRef<HTMLButtonElement>(null);
  const [switching, setSwitching] = useState(false);
  const [slot, setSlot] = useState<HTMLElement | null>(null);
  useEffect(
    () =>
      followHandoff(routes, windowId, (path) => {
        setSettings(null);
        history.push(path);
      }),
    [routes, windowId, history],
  );
  useEffect(
    () =>
      followHandoffOf(switcher, windowId, () => {
        setSettings(null);
        history.push(CAPTURE);
        setSwitching(true);
      }),
    [switcher, windowId, history],
  );
  // The one way into settings: the gear, the way out of a bad connection,
  // and the views under it (the capture form's "Open in settings").
  const openSettings = useCallback((page?: SettingsPageName) => setSettings(page ? { page } : {}), []);
  const closeSettings = useCallback(() => setSettings(null), []);
  const tab = NAV.find((n) => n.path === location)?.value ?? '';
  const onCapture = location === CAPTURE && !showOptions;
  // The list goes with the footer (a handoff, the nav, settings): Radix reports no close on unmount.
  useEffect(() => {
    if (!onCapture) setSwitching(false);
  }, [onCapture]);
  return (
    <RenderErrorBoundary>
      <DataProvider source={source} events={events}>
        <OpenOptionsContext.Provider value={openSettings}>
          <FooterSlotProvider value={onCapture ? slot : null}>
            {/*
              Automatic (arrow keys open what they reach) only while a tab is
              selected; on a view under neither, a tab opens on Enter or Space,
              so tabbing past the nav never leaves the view.
            */}
            <Tabs
              value={tab}
              activationMode={tab ? 'automatic' : 'manual'}
              onValueChange={(v) => history.push(NAV.find((n) => n.value === v)?.path ?? CAPTURE)}
              className="contents"
            >
              <RouteRoot
                history={history}
                home={home}
                view={
                  settings ? (
                    <SettingsView fallback={gear}>{options(closeSettings, settings.page)}</SettingsView>
                  ) : undefined
                }
                header={
                  <>
                    <SidebarHeader openSettings={openSettings} closeSettings={closeSettings} settingsOpen={showOptions} gearRef={gear} />
                    {!showOptions && (
                      <TabsList variant="line" aria-label="Views" className="px-4" {...ROUTE_NAV}>
                        {NAV.map((n) => (
                          <TabsTrigger key={n.value} value={n.value}>
                            {n.label}
                          </TabsTrigger>
                        ))}
                      </TabsList>
                    )}
                  </>
                }
                frame={(view) =>
                  tab && !showOptions ? (
                    // No tab stop of its own: Tab from the nav goes into the view, not to a ring round it.
                    <TabsContent value={tab} tabIndex={-1} className="flex min-w-0 flex-1 flex-col">
                      {view}
                    </TabsContent>
                  ) : (
                    view
                  )
                }
                footer={
                  onCapture ? (
                    <SidebarFooter shortcut={shortcut} open={switching} onOpenChange={setSwitching} slot={setSlot} />
                  ) : undefined
                }
              />
            </Tabs>
          </FooterSlotProvider>
        </OpenOptionsContext.Provider>
      </DataProvider>
    </RenderErrorBoundary>
  );
}
