/**
 * tokens.css carries the approved design's tokens: each design token (and
 * each colour the dark design draws without a token) under the name the
 * extension uses for it, in the light and the dark theme. Where a design
 * value misses the contrast floor the contrast tests hold, the token keeps
 * the design's hue one step darker; DESIGN names both. Every token is used
 * somewhere in src/ (a class or a var()), so none outlives its last use.
 */
import { schemeVars } from './testing/tailwind';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync, readdirSync, statSync } = require('node:fs') as {
  readFileSync(p: string, e: 'utf8'): string;
  readdirSync(p: string): string[];
  statSync(p: string): { isDirectory(): boolean };
};
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');

/**
 * token -> [light, dark]. Comments: the design token (light) / the dark
 * token or where on the dark artboards the value is drawn.
 */
const DESIGN: Record<string, [string, string]> = {
  '--background': ['#fbfaf6', '#14181f'], // --c-bg / --d-bg
  '--foreground': ['#1b2430', '#e8ecf1'], // --c-ink / --d-ink
  '--card': ['#f2f1ec', '#1e242d'], // --c-surface / --d-surface (also every field's fill)
  '--card-foreground': ['#1b2430', '#e8ecf1'],
  '--popover': ['#fbfaf6', '#1e242d'],
  '--popover-foreground': ['#1b2430', '#e8ecf1'],
  '--raised': ['#ffffff', '#2a323e'], // selected kind tab: white / dark selected kind tab
  '--secondary': ['#ffffff', '#1e242d'], // secondary button fill: white / dark "Test connection"
  '--secondary-foreground': ['#1b2430', '#e8ecf1'],
  '--muted': ['#f2f1ec', '#1e242d'],
  '--muted-foreground': ['#5b6470', '#9aa4b1'], // --c-ink2 / --d-ink2
  '--accent': ['#e9e7df', '#2a323e'], // --c-surface-hover / dark raised fill
  '--accent-foreground': ['#1b2430', '#e8ecf1'],
  '--accent-pressed': ['#e6e4db', '#3b4552'], // --c-surface-pressed / dark secondary button border
  '--primary': ['#00c8e8', '#00c8e8'], // --c-accent; dark artboards draw it unchanged
  '--primary-foreground': ['#00323b', '#00323b'], // --c-accent-ink
  '--primary-hover': ['#00b8d6', '#00b8d6'], // --c-accent-hover
  '--primary-pressed': ['#00a3be', '#00a3be'], // --c-accent-pressed
  '--primary-strong': ['#006f83', '#00c8e8'], // --c-accent-strong #00839a, darker: link text at 4.5:1 on every fill
  '--ring': ['#00839a', '#00c8e8'], // --c-focus-ring / dark accent
  '--destructive': ['#b42318', '#f0786b'], // --c-err / --d-err
  '--destructive-foreground': ['#ffffff', '#14181f'],
  '--destructive-bg': ['#fbe7e4', '#33262a'], // --c-err-bg / --d-err @14% over --d-bg
  '--destructive-border': ['#f0c4be', '#774341'], // destroy button border / --d-err @45% over --d-bg
  '--success': ['#1b7c4a', '#4cc98a'], // --c-ok #1f8f55, one step darker for text / --d-ok
  '--success-bg': ['#e3f3ea', '#1c312e'], // --c-ok-bg / dark "Captured before" banner: --d-ok @14% over --d-bg
  '--warning': ['#9a5b00', '#e6b34d'], // --c-warn / --d-warn
  '--warning-bg': ['#fbefd5', '#322e25'], // --c-warn-bg / --d-warn @14% over --d-bg
  '--info-bg': ['#e0f6fb', '#122d37'], // --c-info-bg / dark selected text box: accent @12% over --d-bg
  '--border': ['#dedcd3', '#2e3642'], // --c-line / --d-line
  '--input': ['#dedcd3', '#2e3642'],
  '--border-strong': ['#c9c6b9', '#3b4552'], // --c-line-strong / dark secondary button border
  '--border-stronger': ['#a8a69b', '#5a6574'], // suggested chip's dashed border, light and dark
  '--disabled': ['#e6e4db', '#2a323e'], // --c-disabled-bg / dark disabled Save
  '--disabled-foreground': ['#8a8779', '#6b7684'], // --c-disabled-fg / dark disabled Save
  '--stance-agree': ['#2b9656', '#5bd38a'], // --c-stance-agree #2fa35e, one step darker / dark face icon
  '--stance-lean-agree': ['#1d9298', '#4fd1d6'], // --c-stance-lean-agree #1e9aa0, one step darker
  '--stance-neutral': ['#3c6fd8', '#7fa2f0'],
  '--stance-lean-disagree': ['#7b4fc4', '#b393e8'],
  '--stance-disagree': ['#d6403a', '#f07a74'],
  '--stance-none': ['#8a8779', '#6b7684'], // the disabled foregrounds: an unset stance
  '--stance-foreground': ['#ffffff', '#14181f'],
  '--stance-tint': ['14%', '20%'], // picked stance tile: its colour at 14% / dark 20%
};

const SCHEMES = ['light', 'dark'] as const;

/** Every file under `dir` with one of `exts`, tests left out. */
function sources(dir: string, exts: RegExp): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    if (statSync(p).isDirectory()) return sources(p, exts);
    return exts.test(f) && !/\.test\./.test(f) ? [p] : [];
  });
}

describe('design tokens', () => {
  it.each(SCHEMES.map((s, i) => [s, i] as const))('%s theme carries every design value', (scheme, i) => {
    const vars = schemeVars(TOKENS, scheme);
    const got = Object.fromEntries(Object.keys(DESIGN).map((k) => [k, vars.get(k)?.toLowerCase()]));
    const want = Object.fromEntries(Object.entries(DESIGN).map(([k, v]) => [k, v[i]]));
    expect(got).toEqual(want);
  });

  it('declares no colour token the design does not name', () => {
    const declared = [...schemeVars(TOKENS, 'light').keys()].filter((k) => !k.startsWith('--exo-'));
    const extra = declared.filter((k) => !(k in DESIGN));
    // Kept with no design counterpart: the radius base and the ingest
    // preview outline (still drawn by the content script).
    expect(extra.sort()).toEqual(['--ingest', '--radius']);
  });

  it('declares nothing in dark the light theme leaves out', () => {
    const light = new Set(schemeVars(TOKENS, 'light').keys());
    const dark = [...schemeVars(TOKENS, 'dark').keys()];
    expect(dark.filter((k) => !light.has(k))).toEqual([]);
  });

  it('every token is used somewhere in src/', () => {
    // The two theme files only declare and map tokens: a use is elsewhere.
    const theme = [join('ui', 'tokens.css'), join('ui', 'theme.css')];
    const text = sources(join(__dirname, '..'), /\.(tsx?|css)$/)
      .filter((p) => !theme.some((t) => p.endsWith(t)))
      .map((p) => readFileSync(p, 'utf8'))
      .join('\n');
    // The rounded-* scale (theme.css) is built on --radius; the shared
    // rating control's stylesheet reads --exo-rating-*.
    const indirect = (k: string) => k === '--radius' || k.startsWith('--exo-');
    const unused = [...schemeVars(TOKENS, 'light').keys()].filter((k) => {
      if (indirect(k)) return false;
      // A var() reference, or a utility naming it (bg-, text-, border-, ring-, outline-, fill- ...).
      return !text.includes(`var(${k})`) && !new RegExp(`\\b[a-z]+-${k.slice(2)}(?![\\w-])`).test(text);
    });
    expect(unused).toEqual([]);
  });
});
