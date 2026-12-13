/**
 * The toolbar badge cannot read CSS: its colours are constants beside the
 * tokens. They must stay the light-scheme token values they name.
 */
import { BADGE_BACKGROUND, BADGE_TEXT } from './badge-colors';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, e: 'utf8'): string };
const { join } = require('node:path') as { join(...p: string[]): string };

const TOKENS = readFileSync(join(__dirname, 'tokens.css'), 'utf8');

/** The value of `name` in the first (light) block of tokens.css. */
function token(name: string): string {
  const light = TOKENS.slice(0, TOKENS.indexOf('@media'));
  const m = new RegExp(`${name}:\\s*([^;]+);`).exec(light);
  if (!m) throw new Error(`no token ${name}`);
  return m[1].trim();
}

describe('badge colours', () => {
  it('are the primary token pair', () => {
    expect(BADGE_BACKGROUND).toBe(token('--primary'));
    expect(BADGE_TEXT).toBe(token('--primary-foreground'));
  });
});
