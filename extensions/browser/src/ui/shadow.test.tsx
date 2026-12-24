import { act, within } from '@testing-library/react';
import { Popover, PopoverContent, PopoverTrigger } from './primitives/popover';
import { HoverCard, HoverCardContent, HoverCardTrigger } from './primitives/hover-card';
import { shadowSafeCss } from '@ideacrafters/page-tools';
import { mountInShadow } from './shadow';
import { classesIn, installDomShims } from './testing/dom';
import { buildCss, classSelector } from './testing/tailwind';

installDomShims();

function styleText(root: ShadowRoot): string {
  return Array.from(root.querySelectorAll('style'))
    .map((s) => s.textContent ?? '')
    .join('\n');
}

describe('mountInShadow', () => {
  let css: string;
  beforeAll(async () => {
    // What a content script would inline: the shipped stylesheet built for
    // the popover's own classes.
    css = await buildCss(['bg-popover', 'text-popover-foreground', 'rounded-md', 'border', 'shadow-md', 'p-4']);
  });

  afterEach(() => document.body.replaceChildren());

  function mount(ui: React.ReactNode) {
    const host = document.createElement('div');
    document.body.append(host);
    const m = mountInShadow(host, { css });
    act(() => m.render(ui));
    return { host, m };
  }

  it('attaches a closed root the page cannot reach', () => {
    const { host, m } = mount(<p>hi</p>);
    expect(host.shadowRoot).toBeNull();
    expect(m.root.mode).toBe('closed');
    expect(within(m.root as unknown as HTMLElement).getByText('hi')).toBeTruthy();
  });

  it('renders a Popover inside the root, under the root stylesheet', () => {
    const { m } = mount(
      <Popover open>
        <PopoverTrigger>open</PopoverTrigger>
        <PopoverContent>card body</PopoverContent>
      </Popover>,
    );
    const body = within(m.root as unknown as HTMLElement).getByText('card body');
    expect(body.getRootNode()).toBe(m.root);
    expect(document.body.textContent).not.toContain('card body');

    // Styled: every utility the content uses that the build emits is in the
    // root's own sheet, together with the tokens it reads.
    const sheet = styleText(m.root);
    for (const c of ['bg-popover', 'text-popover-foreground', 'rounded-md', 'shadow-md']) {
      expect(classesIn(body.parentElement!)).toContain(c);
      expect(sheet).toContain(`${classSelector(c)} {`);
    }
    expect(sheet).toMatch(/--popover:\s*#fbfaf6/);
  });

  it('renders a HoverCard inside the root', () => {
    const { m } = mount(
      <HoverCard open>
        <HoverCardTrigger>hover</HoverCardTrigger>
        <HoverCardContent>hover body</HoverCardContent>
      </HoverCard>,
    );
    expect(within(m.root as unknown as HTMLElement).getByText('hover body').getRootNode()).toBe(m.root);
  });

  it('unmount empties the root', () => {
    const { m } = mount(<p>bye</p>);
    act(() => m.unmount());
    expect(m.root.childNodes).toHaveLength(0);
  });
});

describe('shadowSafeCss', () => {
  it('gives registered properties their initial value inside the root', () => {
    const out = shadowSafeCss(
      '@property --tw-shadow { syntax: "*"; inherits: false; initial-value: 0 0 #0000; }\n' +
        '@property --tw-ring-inset { syntax: "*"; inherits: false; }',
    );
    expect(out).toContain(':host,*,::before,::after,::backdrop{--tw-shadow:0 0 #0000;--tw-ring-inset:initial}');
  });

  it('leaves a sheet without registrations alone', () => {
    expect(shadowSafeCss('.a{color:red}')).toBe('.a{color:red}');
  });

  it('covers what the Tailwind build registers', async () => {
    const built = await buildCss(['shadow-md']);
    expect(built).toContain('@property --tw-shadow');
    expect(shadowSafeCss(built)).toMatch(/--tw-shadow:0 0 #0000/);
  });
});
