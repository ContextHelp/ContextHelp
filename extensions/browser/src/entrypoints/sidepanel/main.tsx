import { createRoot } from 'react-dom/client';
import './sidepanel.css';
import { createWorkerSource } from '../../data/rpc-source';
import { pendingRoute } from '../../routes/pending';
import { App } from './App';
import { Sidebar } from './Sidebar';

declare const chrome: { windows: { getCurrent(): Promise<{ id?: number }> } };

// Knowledge reads go to the worker over RPC; the page holds no token.
const source = createWorkerSource();

// Routes are handed over per window; with the window unknown, take any.
const windowId = chrome.windows.getCurrent().then(
  (w) => w.id,
  () => undefined,
);

void windowId.then((id) =>
  createRoot(document.getElementById('root')!).render(
    <Sidebar source={source} routes={pendingRoute} windowId={id} home={<App />} />,
  ),
);
