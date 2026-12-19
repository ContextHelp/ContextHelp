import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { LOOKUPS_DENIED, LOOKUPS_NOT_SAVED, LookupsOff, TURNING_ON, whyText } from './LookupsOff';

describe('why lookups are off', () => {
  it('says what a lookup sends, and where the page was found on this device', () => {
    expect(whyText(null)).toBe(
      'A lookup sends this page URL to your ctxt server to find earlier captures. With lookups off, nothing is sent until you capture.',
    );
    expect(whyText('9 months ago')).toBe(
      'A lookup sends this page URL to your ctxt server to find earlier captures. With lookups off, nothing is sent until you capture. You captured this page 9 months ago (found in Recent on this device).',
    );
  });
});

describe('Page lookups are off banner', () => {
  it('a region with the reason, Why? closed, and both actions', () => {
    render(<LookupsOff capturedHere={null} turnOn={async () => true} openSettings={() => undefined} />);
    const banner = screen.getByRole('region', { name: 'Page lookups are off' });
    expect(banner.textContent).toContain('Turn on lookups to see what you saved from this page.');
    const why = within(banner).getByRole('button', { name: 'Why?' });
    expect(why.getAttribute('aria-expanded')).toBe('false');
    expect(banner.textContent).not.toContain('A lookup sends');
    expect(within(banner).getByRole('button', { name: 'Open in settings' })).toBeTruthy();
    expect(within(banner).getByRole('button', { name: 'Turn on lookups' })).toBeTruthy();
  });

  it('Why? opens the explanation with the hint from Recent, and closes it', () => {
    render(<LookupsOff capturedHere="9 months ago" turnOn={async () => true} openSettings={() => undefined} />);
    const why = screen.getByRole('button', { name: 'Why?' });
    fireEvent.click(why);
    expect(why.getAttribute('aria-expanded')).toBe('true');
    const panel = document.getElementById(why.getAttribute('aria-controls')!)!;
    expect(panel.textContent).toBe(whyText('9 months ago'));
    fireEvent.click(why);
    expect(screen.queryByText(/A lookup sends/)).toBeNull();
  });

  it("Why? as the design draws it: flush (no side padding beside its chevron), 24 tall, 4 gap; chevron 14px at stroke 2.2, down then up", () => {
    render(<LookupsOff capturedHere={null} turnOn={async () => true} openSettings={() => undefined} />);
    const why = screen.getByRole('button', { name: 'Why?' });
    const classes = why.className.split(/\s+/);
    // The small button pads 10px when it holds an icon: undone, so the text starts at the banner's edge.
    expect(classes).toEqual(expect.arrayContaining(['h-6', 'gap-1', 'px-0', 'has-[>svg]:px-0']));
    const chevron = () => why.querySelector('svg')!;
    expect(chevron().getAttribute('class')).toMatch(/\blucide-chevron-down\b/);
    expect(chevron().getAttribute('class')).toMatch(/\bsize-3\.5\b/);
    expect(chevron().getAttribute('stroke-width')).toBe('2.2');
    fireEvent.click(why);
    expect(chevron().getAttribute('class')).toMatch(/\blucide-chevron-up\b/);
    expect(chevron().getAttribute('stroke-width')).toBe('2.2');
  });

  it('Open in settings as drawn: plain 13/16 500 ink text, no padding, a text › glyph (not read out)', () => {
    render(<LookupsOff capturedHere={null} turnOn={async () => true} openSettings={() => undefined} />);
    const open = screen.getByRole('button', { name: 'Open in settings' });
    const classes = open.className.split(/\s+/);
    expect(classes).toEqual(expect.arrayContaining(['text-small/4', 'font-medium', 'text-foreground', 'p-0']));
    expect(classes.filter((c) => /^(px|py|h|bg|hover:bg)-/.test(c))).toEqual([]);
    expect(open.getAttribute('data-variant')).toBeNull();
    expect(open.querySelector('svg')).toBeNull();
    expect(open.textContent).toBe('Open in settings ›');
    expect(open.querySelector('[aria-hidden="true"]')?.textContent).toBe(' ›');
  });

  it('Turn on lookups as drawn: the accent fill, radius 8, 8 by 14 padding, 13/16 600', () => {
    render(<LookupsOff capturedHere={null} turnOn={async () => true} openSettings={() => undefined} />);
    const turnOn = screen.getByRole('button', { name: 'Turn on lookups' });
    expect(turnOn.getAttribute('data-variant')).toBe('default');
    const classes = turnOn.className.split(/\s+/);
    expect(classes).toEqual(expect.arrayContaining(['h-auto', 'rounded-md', 'px-3.5', 'py-2', 'text-small/4', 'font-semibold']));
    expect(classes).not.toContain('h-8');
    expect(classes).not.toContain('px-3');
  });

  it('Open in settings opens them on Privacy, where lookups are', () => {
    const openSettings = jest.fn();
    render(<LookupsOff capturedHere={null} turnOn={async () => true} openSettings={openSettings} />);
    fireEvent.click(screen.getByRole('button', { name: 'Open in settings' }));
    expect(openSettings).toHaveBeenCalledTimes(1);
    expect(openSettings).toHaveBeenCalledWith('privacy');
  });

  it('no way to open settings here: no such button', () => {
    render(<LookupsOff capturedHere={null} turnOn={async () => true} />);
    expect(screen.queryByRole('button', { name: 'Open in settings' })).toBeNull();
  });

  it('Turn on lookups calls turnOn once, busy meanwhile', async () => {
    let finish!: (v: boolean) => void;
    const turnOn = jest.fn(() => new Promise<boolean>((r) => (finish = r)));
    render(<LookupsOff capturedHere={null} turnOn={turnOn} />);
    const button = screen.getByRole('button', { name: 'Turn on lookups' });
    fireEvent.click(button);
    fireEvent.click(button);
    expect(turnOn).toHaveBeenCalledTimes(1);
    expect(button.getAttribute('aria-busy')).toBe('true');
    expect(button.textContent).toBe(TURNING_ON);
    await act(async () => finish(true));
    expect(button.getAttribute('aria-busy')).toBeNull();
    expect(button.textContent).toBe('Turn on lookups');
    expect(screen.queryByText(LOOKUPS_DENIED)).toBeNull();
  });

  it('the browser refused the tabs grant: says so in a status mounted beforehand, cleared on the next try', async () => {
    let answer!: (v: boolean) => void;
    render(<LookupsOff capturedHere={null} turnOn={() => new Promise<boolean>((r) => (answer = r))} />);
    const status = screen.getByRole('status');
    expect(status.textContent).toBe('');
    const button = screen.getByRole('button', { name: 'Turn on lookups' });
    fireEvent.click(button);
    await act(async () => answer(false));
    expect(screen.getByRole('status')).toBe(status);
    expect(status.textContent).toBe(LOOKUPS_DENIED);
    fireEvent.click(button);
    expect(status.textContent).toBe('');
    await act(async () => answer(false));
    expect(status.textContent).toBe(LOOKUPS_DENIED);
  });

  it('a failed save says lookups stay off, and why', async () => {
    render(<LookupsOff capturedHere={null} turnOn={() => Promise.reject(new Error('settings: write failed'))} />);
    await act(async () => fireEvent.click(screen.getByRole('button', { name: 'Turn on lookups' })));
    expect(screen.getByRole('status').textContent).toBe(LOOKUPS_NOT_SAVED);
  });
});
