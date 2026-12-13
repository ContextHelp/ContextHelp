import { createPanel, type PanelSeam } from '@exo/cli/panel';
import { registerPanelBehavior } from './panel';

type Listener = (...args: unknown[]) => void;

// Chrome-shaped seam: chrome.sidePanel only.
function chromeSeam() {
  const setPanelBehavior = jest.fn<Promise<void>, [{ openPanelOnActionClick?: boolean }]>().mockResolvedValue(undefined);
  const open = jest.fn<Promise<void>, [object]>().mockResolvedValue(undefined);
  const seam: PanelSeam = { sidePanel: { open, setPanelBehavior } };
  return { seam, setPanelBehavior };
}

// Firefox-shaped seam: browser.sidebarAction and the toolbar action, no sidePanel.
function firefoxSeam() {
  const clicked: Listener[] = [];
  const toggle = jest.fn<Promise<void>, []>().mockResolvedValue(undefined);
  const seam: PanelSeam = {
    sidebarAction: { open: jest.fn(), close: jest.fn(), toggle },
    action: {
      onClicked: {
        addListener: (cb: Listener) => clicked.push(cb),
        removeListener: (cb: Listener) => clicked.splice(clicked.indexOf(cb), 1),
      },
    },
  };
  return { seam, clicked, toggle };
}

describe('panel behaviour', () => {
  it('chrome: makes the toolbar click open the side panel', () => {
    const c = chromeSeam();
    registerPanelBehavior(createPanel(c.seam));
    expect(c.setPanelBehavior).toHaveBeenCalledWith({ openPanelOnActionClick: true });
  });

  it('firefox: a toolbar click toggles the sidebar, synchronously inside the click', () => {
    const f = firefoxSeam();
    registerPanelBehavior(createPanel(f.seam));
    expect(f.clicked).toHaveLength(1);
    f.clicked[0]();
    expect(f.toggle).toHaveBeenCalledTimes(1);
  });

  it('applies the behaviour at once, on every worker start, with no install or startup listener', () => {
    const c = chromeSeam();
    registerPanelBehavior(createPanel(c.seam));
    registerPanelBehavior(createPanel(c.seam));
    expect(c.setPanelBehavior).toHaveBeenCalledTimes(2);
  });

  it('reports a failure instead of throwing', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    const c = chromeSeam();
    c.setPanelBehavior.mockRejectedValueOnce(new Error('boom'));
    expect(() => registerPanelBehavior(createPanel(c.seam))).not.toThrow();
    await new Promise((r) => setTimeout(r, 0));
    expect(error).toHaveBeenCalledWith('panel: set action-click behaviour:', expect.any(Error));
    error.mockRestore();
  });

  it('reports a browser with no panel surface instead of throwing', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    expect(() => registerPanelBehavior(createPanel({}))).not.toThrow();
    await new Promise((r) => setTimeout(r, 0));
    expect(error).toHaveBeenCalledWith('panel: set action-click behaviour:', expect.objectContaining({ name: 'PanelUnsupportedError' }));
    error.mockRestore();
  });
});
