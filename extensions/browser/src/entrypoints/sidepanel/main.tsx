import type { PortLike } from '@exo/messaging';
import { createRoot } from 'react-dom/client';
import '../../ui/styles.css';
import { createPortFeed } from '../../data/events';
import { createPreviewHolds } from '../../data/preview-holds';
import { createWorkerSource } from '../../data/rpc-source';
import { activePage, watchActivePage } from '../../page';
import { EVENT_STREAM_PORT } from '../../services/events';
import { pendingRoute, pendingSwitcher } from '../../routes/pending';
import { captureService } from '../../services/contracts';
import { inboxService } from '../../services/inbox';
import { suggestService } from '../../assist/suggest';
import { SWITCH_PROFILE } from '../../commands';
import { PREVIEW_PORT } from '../../services/preview';
import { defaultProfile, serverUrl } from '../../settings';
import { CaptureForm, type FormServices } from './capture/CaptureForm';
import { ActivePending } from './capture/Pending';
import { Sidebar } from './Sidebar';

declare const chrome: {
  runtime: { openOptionsPage(): Promise<void>; connect(info: { name: string }): PortLike };
  windows: { getCurrent(): Promise<{ id?: number }> };
  commands: { getAll(): Promise<Array<{ name?: string; shortcut?: string }>> };
};

// Knowledge reads go to the worker over RPC; the page holds no token. A
// server or default changed in options re-reads the session's profile.
const source = createWorkerSource([serverUrl, defaultProfile]);
// Live updates: while this port is open the worker holds the server's
// event stream and relays each event's kind here.
const events = createPortFeed({ connect: () => chrome.runtime.connect({ name: EVENT_STREAM_PORT }) });

// The capture form's sends: worker services; the active tab from the browser.
const services: FormServices = {
  capture: captureService.get(),
  inbox: inboxService.get(),
  suggest: suggestService.get(),
  activePage,
  watchActivePage,
  // The ingest preview is held over a port: closing the panel lets go of it.
  preview: createPreviewHolds({ connect: () => chrome.runtime.connect({ name: PREVIEW_PORT }) }),
};
const openOptions = () => void chrome.runtime.openOptionsPage();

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

void Promise.all([windowId, shortcut]).then(([id, keys]) =>
  createRoot(document.getElementById('root')!).render(
    <Sidebar
      source={source}
      routes={pendingRoute}
      switcher={pendingSwitcher}
      windowId={id}
      shortcut={keys}
      openOptions={openOptions}
      home={
        // Pending captures of the shown page (capture mode) above the form.
        <div className="flex min-w-0 flex-col gap-3">
          <ActivePending services={services} />
          <CaptureForm services={services} />
        </div>
      }
      events={events}
    />,
  ),
);
