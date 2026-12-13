import type { PortLike } from '@exo/messaging';
import { createRoot } from 'react-dom/client';
import '../../ui/styles.css';
import { createPortFeed } from '../../data/events';
import { createWorkerSource } from '../../data/rpc-source';
import { activePage, watchActivePage } from '../../page';
import { EVENT_STREAM_PORT } from '../../services/events';
import { pendingRoute } from '../../routes/pending';
import { captureService } from '../../services/contracts';
import { inboxService } from '../../services/inbox';
import { CaptureForm, type FormServices } from './capture/CaptureForm';
import { Sidebar } from './Sidebar';

declare const chrome: {
  runtime: { openOptionsPage(): Promise<void>; connect(info: { name: string }): PortLike };
  windows: { getCurrent(): Promise<{ id?: number }> };
};

// Knowledge reads go to the worker over RPC; the page holds no token.
const source = createWorkerSource();
// Live updates: while this port is open the worker holds the server's
// event stream and relays each event's kind here.
const events = createPortFeed({ connect: () => chrome.runtime.connect({ name: EVENT_STREAM_PORT }) });

// The capture form's sends: worker services; the active tab from the browser.
const services: FormServices = {
  capture: captureService.get(),
  inbox: inboxService.get(),
  activePage,
  watchActivePage,
  openOptions: () => void chrome.runtime.openOptionsPage(),
};

// Routes are handed over per window; with the window unknown, take any.
const windowId = chrome.windows.getCurrent().then(
  (w) => w.id,
  () => undefined,
);

void windowId.then((id) =>
  createRoot(document.getElementById('root')!).render(
    <Sidebar source={source} routes={pendingRoute} windowId={id} home={<CaptureForm services={services} />} events={events} />,
  ),
);
