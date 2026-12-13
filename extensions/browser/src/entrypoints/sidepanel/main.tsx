import { createRoot } from 'react-dom/client';
import '../../ui/styles.css';
import { createWorkerSource } from '../../data/rpc-source';
import { activePage, watchActivePage } from '../../page';
import { pendingRoute } from '../../routes/pending';
import { captureService } from '../../services/contracts';
import { inboxService } from '../../services/inbox';
import { CaptureForm, type FormServices } from './capture/CaptureForm';
import { Sidebar } from './Sidebar';

declare const chrome: {
  runtime: { openOptionsPage(): Promise<void> };
  windows: { getCurrent(): Promise<{ id?: number }> };
};

// Knowledge reads go to the worker over RPC; the page holds no token.
const source = createWorkerSource();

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
    <Sidebar source={source} routes={pendingRoute} windowId={id} home={<CaptureForm services={services} />} />,
  ),
);
