import { openOptions } from '@exo/cli/options';
import { createBus, createExtensionTransport, type PortLike, type RuntimeLike } from '@exo/messaging';
import type { MessageBus } from '@exo/types';
import { createRoot } from 'react-dom/client';
import '../../ui/styles.css';
import { createPortFeed } from '../../data/events';
import { createPreviewHolds } from '../../data/preview-holds';
import { createWorkerSource, watchActiveTab } from '../../data/rpc-source';
import { ThisPageSections, PageSearch } from '../../routes/views/PageSections';
import type { PageEvents } from '../../services/page';
import { activePage, watchActivePage } from '../../page';
import { requestClipAccess } from '../../access';
import { EVENT_STREAM_PORT } from '../../services/events';
import { pendingRoute, pendingSwitcher } from '../../routes/pending';
import { captureService } from '../../services/contracts';
import { inboxService } from '../../services/inbox';
import { suggestService } from '../../assist/suggest';
import { SWITCH_PROFILE } from '../../commands';
import { PREVIEW_PORT } from '../../services/preview';
import { createFormDraft } from '../../assist/related-draft';
import { watchSettingsChanged } from '../../data/settings-events';
import { settingsService } from '../../services/settings';
import { reportBrave } from '../../open-in';
import { settingsLink } from '../../options-link';
import { CaptureForm, type FormServices } from './capture/CaptureForm';
import { ActivePending } from './capture/Pending';
import { Sidebar } from './Sidebar';

declare const chrome: {
  runtime: RuntimeLike & { connect(info: { name: string }): PortLike };
  windows: { getCurrent(): Promise<{ id?: number }> };
  commands: { getAll(): Promise<Array<{ name?: string; shortcut?: string }>> };
};

// Live updates: while this port is open the worker holds the server's
// event stream and relays each event's kind here.
const events = createPortFeed({ connect: () => chrome.runtime.connect({ name: EVENT_STREAM_PORT }) });

// The capture form's sends: worker services; the active tab from the browser.
const services: FormServices = {
  // The first clip of a site asks for it here, in the click handler.
  clipAccess: { request: (url) => requestClipAccess(url) },
  capture: captureService.get(),
  inbox: inboxService.get(),
  suggest: suggestService.get(),
  activePage,
  watchActivePage,
  // The ingest preview is held over a port: closing the panel lets go of it.
  preview: createPreviewHolds({ connect: () => chrome.runtime.connect({ name: PREVIEW_PORT }) }),
  settings: settingsService.get(),
  watchSettings: (onChange) => watchSettingsChanged(onChange),
};
// The form's draft lives as long as the panel page: opening a related
// object and coming back keeps it.
const draft = createFormDraft();
// The settings link: Exo's openOptions, the options page in a tab on every browser.
const openSettings = settingsLink(openOptions);
// Automatic "Open ctxt in" needs to know Brave; the worker may lack navigator.brave.
void reportBrave(navigator, (brave) => settingsService.get().noteBrave(brave));

// Routes are handed over per window; with the window unknown, take any.
const windowId = chrome.windows.getCurrent().then(
  (w) => w.id,
  () => undefined,
);

// The switch-profile key as the user has it (they can change or clear it
// in the browser's shortcut settings); none when unknown.
const shortcut = chrome.commands.getAll().then(
  (all) => all.find((c) => c.name === SWITCH_PROFILE)?.shortcut ?? '',
  () => '',
);

// The worker's activeTab.changed broadcasts, for this window: the page
// sections read the page again. Events from anything but an extension page
// (a content script's one-shot message) are dropped.
const bus = createBus<PageEvents>({
  transport: createExtensionTransport({ runtime: chrome.runtime, context: 'sidepanel', allowPeers: 'extension-pages' }),
  context: 'sidepanel',
}) as unknown as MessageBus<PageEvents>;

void Promise.all([windowId, shortcut]).then(([id, keys]) => {
  // Knowledge reads go to the worker over RPC; the page holds no token. Any
  // settings write (the worker's settings:changed) re-reads the session's
  // profile; page reads are about this window's active tab, resolved in the worker.
  const source = createWorkerSource((listener) => watchSettingsChanged(listener), {
    windowId: id,
    tabChanged: watchActiveTab(bus, id),
  });
  createRoot(document.getElementById('root')!).render(
    <Sidebar
      source={source}
      routes={pendingRoute}
      switcher={pendingSwitcher}
      windowId={id}
      shortcut={keys}
      openOptions={openSettings}
      home={
        <>
          <PageSearch />
          {/* Pending captures of the shown page (capture mode) above the form. */}
          <div className="flex min-w-0 flex-col gap-3">
            <ActivePending services={services} />
            <CaptureForm services={services} draft={draft} />
          </div>
          <ThisPageSections />
        </>
      }
      events={events}
    />,
  );
});
