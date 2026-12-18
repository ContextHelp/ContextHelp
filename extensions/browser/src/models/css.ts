/** CSS identifiers in selectors: escape one, or rewrite each in a selector. */

/** CSS identifier escape (CSSOM `serialize an identifier`). */
export function cssEscape(value: string): string {
  let out = '';
  for (let i = 0; i < value.length; i++) {
    const ch = value[i];
    const code = value.charCodeAt(i);
    if (code === 0) out += '�';
    else if (
      (code >= 0x1 && code <= 0x1f) ||
      code === 0x7f ||
      (i === 0 && code >= 0x30 && code <= 0x39) ||
      (i === 1 && code >= 0x30 && code <= 0x39 && value.charCodeAt(0) === 0x2d)
    ) {
      out += `\\${code.toString(16)} `;
    } else if (i === 0 && value.length === 1 && code === 0x2d) out += `\\${ch}`;
    else if (code >= 0x80 || ch === '-' || ch === '_' || /[0-9A-Za-z]/.test(ch)) out += ch;
    else out += `\\${ch}`;
  }
  return out;
}

const isIdentChar = (code: number) =>
  code >= 0x80 || code === 0x2d || code === 0x5f || (code >= 0x30 && code <= 0x39) || (code >= 0x41 && code <= 0x5a) || (code >= 0x61 && code <= 0x7a);
const isHex = (code: number) => (code >= 0x30 && code <= 0x39) || (code >= 0x41 && code <= 0x46) || (code >= 0x61 && code <= 0x66);
const isSpace = (code: number) => code === 0x20 || code === 0x09 || code === 0x0a || code === 0x0c || code === 0x0d;

/**
 * `selector` with each identifier run (tag, id, class, pseudo-class name,
 * number) handed to `f` with its escapes undone. An identifier `f` returns
 * unchanged keeps its text as written; a changed one is escaped again.
 * Everything between identifiers (`#`, `.`, `>`, spaces, brackets) stays.
 */
export function mapIdentifiers(selector: string, f: (ident: string) => string): string {
  let out = '';
  let i = 0;
  while (i < selector.length) {
    const start = i;
    let value = '';
    for (;;) {
      const code = selector.charCodeAt(i);
      if (i < selector.length && isIdentChar(code)) {
        value += selector[i++];
      } else if (code === 0x5c && i + 1 < selector.length) {
        i++;
        let hex = '';
        while (hex.length < 6 && i < selector.length && isHex(selector.charCodeAt(i))) hex += selector[i++];
        if (hex === '') {
          value += selector[i++];
        } else {
          if (i < selector.length && isSpace(selector.charCodeAt(i))) i++;
          const cp = parseInt(hex, 16);
          value += cp === 0 || cp > 0x10ffff || (cp >= 0xd800 && cp <= 0xdfff) ? '�' : String.fromCodePoint(cp);
        }
      } else break;
    }
    if (i === start) {
      out += selector[i++];
      continue;
    }
    const next = f(value);
    out += next === value ? selector.slice(start, i) : cssEscape(next);
  }
  return out;
}
