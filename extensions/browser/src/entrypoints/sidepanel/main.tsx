import { createBus, createExtensionTransport, type PortLike, type RuntimeLike } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { createRoot } from 'react-dom/client';
import '../../ui/styles.css';
import { createPortFeed } from '../../data/events';
import { createPreviewHolds } from '../../data/preview-holds';
import { createWorkerSource, watchActiveTab } from '../../data/rpc-source';
import { PageSearch } from '../../routes/views/PageSections';
import type { PageEvents } from '../../services/page';
import { pageIn } from '../../page';
import { followWindow, useFollowedWindow, type FollowedWindow, type WindowApis } from '../../followed-window';
import { ensureTabsAccess, requestClipAccess, tabsGrant, turnOnLookups } from '../../access';
import { EVENT_STREAM_PORT } from '../../services/events';
import { pendingRoute, pendingSwitcher } from '../../routes/pending';
import { captureService } from '../../services/contracts';
import { suggestService } from '../../assist/suggest';
import { SWITCH_PROFILE } from '../../commands';
import { PREVIEW_PORT } from '../../services/preview';
import { createFormDraft } from '../../assist/related-draft';
import { watchSettingsChanged } from '../../data/settings-events';
import { LiveStanceStyle } from '../../data/stance-style';
import { settingsService } from '../../services/settings';
import { Settings } from '../options/Settings';
import { CaptureForm, type FormServices } from './capture/CaptureForm';
import { ActivePending } from './capture/Pending';
import { Sidebar, type SidebarProps } from './Sidebar';

declare const chrome: {
  runtime: RuntimeLike & { connect(info: { name: string }): PortLike };
  windows: WindowApis['windows'];
  tabs: WindowApis['tabs'];
  commands: { getAll(): Promise<Array<{ name?: string; shortcut?: string }>> };
};

// Live updates: while this port is open the worker holds the server's
// event stream and relays each event's kind here.
const events = createPortFeed({ connect: () => chrome.runtime.connect({ name: EVENT_STREAM_PORT }) });

// The window this page acts on: the side panel's own, or, in a popup
// window or tab, the last focused normal window (src/followed-window.ts).
const followed = followWindow({ windows: chrome.windows, tabs: chrome.tabs });

// The capture form's sends: worker services; the followed window's active tab from the browser.
const formServices = (w: FollowedWindow): FormServices => ({
  // The first clip of a site asks for it here, in the click handler.
  clipAccess: { request: (url) => requestClipAccess(url) },
  capture: captureService.get(),
  // The tabs grant is asked first thing in the click, then the setting saved.
  lookups: { turnOn: () => turnOnLookups(ensureTabsAccess, (patch) => settingsService.get().update(patch), tabsGrant) },
  suggest: suggestService.get(),
  ...pageIn(w),
  // The ingest preview is held over a port: closing the panel lets go of it.
  preview: createPreviewHolds({ connect: () => chrome.runtime.connect({ name: PREVIEW_PORT }) }),
  settings: settingsService.get(),
  watchSettings: (onChange) => watchSettingsChanged(onChange),
});
// The form's draft lives as long as the panel page: opening a related
// object and coming back keeps it.
const draft = createFormDraft();

// The switch-profile key as the user has it (they can change or clear it
// in the browser's shortcut settings); none when unknown.
const shortcut = chrome.commands.getAll().then(
  (all) => all.find((c) => c.name === SWITCH_PROFILE)?.shortcut ?? '',
  () => '',
);

// The worker's activeTab.changed broadcasts, for the followed window: the page
// sections read the page again. Events from anything but an extension page
// (a content script's one-shot message) are dropped.
const bus = createBus<PageEvents>({
  transport: createExtensionTransport({ runtime: chrome.runtime, context: 'sidepanel', allowPeers: 'extension-pages' }),
  context: 'sidepanel',
}) as unknown as MessageBus<PageEvents>;

/** The sidebar on the followed window: routes and the switcher are taken for it, as it changes. */
function FollowingSidebar({ followed: w, ...props }: Omit<SidebarProps, 'windowId'> & { followed: FollowedWindow }) {
  return <Sidebar {...props} windowId={useFollowedWindow(w)} />;
}

void Promise.all([followed, shortcut]).then(([w, keys]) => {
  const services = formServices(w);
  const tabChanged = watchActiveTab(bus, w.get);
  // Knowledge reads go to the worker over RPC; the page holds no token. Any
  // settings write (the worker's settings:changed) re-reads the session's
  // profile; page reads are about the followed window's active tab,
  // resolved in the worker, and are read again when that window changes.
  const source = createWorkerSource((listener) => watchSettingsChanged(listener), {
    windowId: w.get,
    tabChanged: (listener) => {
      const offTab = tabChanged(listener);
      const offWindow = w.subscribe(listener);
      return () => {
        offTab();
        offWindow();
      };
    },
  });
  // Every stance picker in the panel (the capture form, the options view)
  // draws in the saved stance style, read again after each settings write.
  createRoot(document.getElementById('root')!).render(
    <LiveStanceStyle settings={settingsService.get()} watch={watchSettingsChanged}>
      <FollowingSidebar
        followed={w}
        source={source}
        routes={pendingRoute}
        switcher={pendingSwitcher}
        shortcut={keys}
        // Settings open here, in place of the capture form; their root's Back closes them.
        options={(close, page) => <Settings onClose={close} page={page} />}
        home={
          <>
            <PageSearch />
            {/* Pending captures of the shown page (capture mode) above the form. */}
            <div className="flex min-w-0 flex-col gap-3">
              <ActivePending services={services} />
              <CaptureForm services={services} draft={draft} />
            </div>
          </>
        }
        events={events}
      />
    </LiveStanceStyle>,
  );
});
