import { openPanelOnActionClick, registerPanelBehavior } from './panel';

type Listener = () => void;

// Minimal fake of the chrome.runtime events and chrome.sidePanel calls the
// worker uses.
function fakeChrome() {
  const installed: Listener[] = [];
  const startup: Listener[] = [];
  const setPanelBehavior = jest.fn<Promise<void>, [{ openPanelOnActionClick?: boolean }]>();
  setPanelBehavior.mockResolvedValue(undefined);
  return {
    installed,
    startup,
    setPanelBehavior,
    chrome: {
      sidePanel: { setPanelBehavior },
      runtime: {
        onInstalled: { addListener: (cb: Listener) => installed.push(cb) },
        onStartup: { addListener: (cb: Listener) => startup.push(cb) },
      },
    },
  };
}

let fake: ReturnType<typeof fakeChrome>;

beforeEach(() => {
  fake = fakeChrome();
  (globalThis as { chrome?: unknown }).chrome = fake.chrome;
});

afterAll(() => {
  delete (globalThis as { chrome?: unknown }).chrome;
});

describe('panel behaviour', () => {
  it('makes the toolbar click open the side panel', async () => {
    await openPanelOnActionClick();
    expect(fake.setPanelBehavior).toHaveBeenCalledWith({ openPanelOnActionClick: true });
  });

  it('applies it on install and on browser startup', () => {
    registerPanelBehavior();
    expect(fake.installed).toHaveLength(1);
    expect(fake.startup).toHaveLength(1);
    expect(fake.setPanelBehavior).not.toHaveBeenCalled();

    fake.installed[0]();
    expect(fake.setPanelBehavior).toHaveBeenCalledTimes(1);
    fake.startup[0]();
    expect(fake.setPanelBehavior).toHaveBeenCalledTimes(2);
    expect(fake.setPanelBehavior).toHaveBeenLastCalledWith({ openPanelOnActionClick: true });
  });

  it('reports a failure instead of throwing from the listener', async () => {
    const error = jest.spyOn(console, 'error').mockImplementation(() => {});
    fake.setPanelBehavior.mockRejectedValueOnce(new Error('boom'));
    registerPanelBehavior();
    expect(() => fake.installed[0]()).not.toThrow();
    await new Promise((r) => setTimeout(r, 0));
    expect(error).toHaveBeenCalledWith('side panel: set action-click behaviour:', expect.any(Error));
    error.mockRestore();
  });
});
