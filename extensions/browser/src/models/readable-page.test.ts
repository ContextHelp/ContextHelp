import { MAX_MARKDOWN_BYTES, TRUNCATION_MARKER, capMarkdown, htmlToMarkdown } from './markdown';
import { countWords, readablePage, readableReport } from './readable-page';

declare const require: (id: string) => unknown;
declare const __dirname: string;
const { readFileSync } = require('node:fs') as { readFileSync(p: string, enc: 'utf8'): string };
const { join } = require('node:path') as { join(...parts: string[]): string };

function fixture(name: string): Document {
  const html = readFileSync(join(__dirname, '../../tests/fixtures', name), 'utf8');
  return new DOMParser().parseFromString(html, 'text/html');
}

const bytes = (s: string) => new Blob([s]).size;

describe('readablePage on fixtures', () => {
  it.each([
    ['article.html', 'Tide pools reward the patient observer more than any aquarium ever could.', 'selector'],
    ['github-repo.html', 'Splitbrain is a tiny command-line tool for splitting large log files by time window.', 'selector'],
    ['docs-page.html', 'The retry budget resets whenever a request completes without a transport error.', 'selector'],
    ['table.html', 'Quarterly rainfall totals were recorded at three upland stations.', 'readability'],
  ])('%s yields markdown with a known sentence', (name, sentence, via) => {
    const r = readablePage(fixture(name));
    expect(r.markdown.trim().length).toBeGreaterThan(0);
    expect(r.markdown.replace(/\s+/g, ' ')).toContain(sentence);
    expect(r.via).toBe(via);
    expect(r.truncated).toBe(false);
  });

  it('article: the content container wins over page chrome', () => {
    const r = readablePage(fixture('article.html'));
    expect(r.region?.tagName).toBe('ARTICLE');
    expect(r.markdown).toContain('# What tide pools teach about patience');
    expect(r.markdown).toContain('## Reading the tide table');
    expect(r.markdown).not.toContain('Subscribe to the newsletter');
    expect(r.markdown).not.toContain('All rights reserved');
    expect(r.markdown).not.toContain('Kelp forests at night');
  });

  it('github repo: the readme article, not the file list', () => {
    const r = readablePage(fixture('github-repo.html'));
    expect(r.region?.classList.contains('markdown-body')).toBe(true);
    expect(r.markdown).toContain('splitbrain --window 1h');
    expect(r.markdown).not.toContain('Pull requests');
  });

  it('docs page: role=main region, sidebar left out', () => {
    const r = readablePage(fixture('docs-page.html'));
    expect(r.region?.getAttribute('role')).toBe('main');
    expect(r.markdown).toContain('```');
    expect(r.markdown).not.toContain('Installation');
  });

  it('table page: no container, readability finds the content and keeps the table', () => {
    const r = readablePage(fixture('table.html'));
    expect(r.markdown).toContain('| Station | Q1 | Q2 | Q3 | Q4 |');
    expect(r.markdown).toContain('| Crag End | 451 | 214 | 263 | 702 |');
    expect(r.markdown).not.toContain('Older reports');
  });

  it('readability does not mutate the live document', () => {
    const doc = fixture('table.html');
    const before = doc.body.innerHTML;
    readablePage(doc);
    expect(doc.body.innerHTML).toBe(before);
  });

  it('falls back to the density heuristic when readability finds nothing', () => {
    const prose = 'Plain prose long enough to be the densest block on the page. '.repeat(3);
    const doc = new DOMParser().parseFromString(
      `<html><body><div class="menu"><a href="/a">one</a> <a href="/b">two</a></div>
       <div class="txt">${prose}</div></body></html>`,
      'text/html',
    );
    const r = readablePage(doc);
    expect(r.via).toBe('density');
    expect(r.region?.className).toBe('txt');
    expect(r.markdown).toContain('Plain prose long enough');
    expect(r.markdown).not.toContain('one');
  });

  it('a page with no text yields empty markdown', () => {
    const doc = new DOMParser().parseFromString('<html><body></body></html>', 'text/html');
    expect(readablePage(doc).markdown).toBe('');
  });

  it('caps oversized pages with the truncation marker', () => {
    const para = `<p>${'word '.repeat(2000)}</p>`;
    const doc = new DOMParser().parseFromString(`<html><body><article>${para.repeat(60)}</article></body></html>`, 'text/html');
    const r = readablePage(doc);
    expect(r.truncated).toBe(true);
    expect(r.markdown.endsWith(TRUNCATION_MARKER)).toBe(true);
    expect(bytes(r.markdown)).toBeLessThanOrEqual(MAX_MARKDOWN_BYTES);
  });
});

describe('readableReport: kept root and dropped blocks', () => {
  const dropped = (doc: Document) =>
    readableReport(doc).dropped.map((d) => [d.reason, d.element.localName, d.element.className]);

  it('article: the kept root is the posted region; nav and related are dropped with reasons', () => {
    const doc = fixture('article.html');
    const r = readableReport(doc);
    expect(r.region?.tagName).toBe('ARTICLE');
    expect(r.markdown).toBe(readablePage(doc).markdown);
    expect(dropped(doc)).toEqual([
      ['nav', 'nav', 'site-nav'],
      ['related', 'aside', 'related'],
      ['nav', 'nav', ''],
    ]);
  });

  it('related, ad and signup blocks outside the kept root are dropped, in page order', () => {
    expect(dropped(fixture('article-chrome.html'))).toEqual([
      ['nav', 'nav', 'primary-nav'],
      ['aside', 'aside', 'pull-quote'],
      ['related', 'aside', 'related-posts'],
      ['ad', 'div', 'ad-slot'],
      ['signup', 'form', 'newsletter-signup'],
      ['nav', 'nav', 'footer-nav'],
    ]);
  });

  it('inside the kept root only what the markdown leaves out is dropped', () => {
    const r = readableReport(fixture('article-chrome.html'));
    // The aside inside the article is not converted; the inline related div is.
    expect(r.markdown).not.toContain('registered with the harbour authority');
    expect(r.markdown).toContain('Read next: the keepers who stayed.');
    expect(r.dropped.some((d) => d.element.className === 'related-inline')).toBe(false);
  });

  it('every dropped block is left out of the posted markdown', () => {
    for (const name of ['article.html', 'article-chrome.html', 'docs-page.html', 'github-repo.html']) {
      const r = readableReport(fixture(name));
      for (const d of r.dropped) {
        const text = (d.element.textContent ?? '').replace(/\s+/g, ' ').trim();
        expect(r.markdown.replace(/\s+/g, ' ')).not.toContain(text);
      }
    }
  });

  it('never drops the kept root or a block holding it', () => {
    const doc = new DOMParser().parseFromString(
      `<html><body><div class="related-wrap"><article><p>${'Kept prose. '.repeat(20)}</p></article></div></body></html>`,
      'text/html',
    );
    const r = readableReport(doc);
    expect(r.region?.tagName).toBe('ARTICLE');
    expect(r.dropped).toEqual([]);
  });

  it('readability rebuilt the region: no kept root to outline and nothing reported dropped', () => {
    const r = readableReport(fixture('table.html'));
    expect(r.via).toBe('readability');
    expect(r.region).toBeNull();
    expect(r.dropped).toEqual([]);
  });

  it('words counts the posted markdown', () => {
    const doc = fixture('article.html');
    const r = readableReport(doc);
    expect(r.words).toBe(countWords(r.markdown));
    expect(r.words).toBeGreaterThan(200);
  });
});

describe('include anyway: included blocks join the body', () => {
  it('an included block is appended to the markdown and no longer reported dropped', () => {
    const doc = fixture('article-chrome.html');
    const before = readableReport(doc);
    const after = readableReport(doc, { include: ['div.ad-slot', 'aside.related-posts'] });
    expect(before.markdown).not.toContain('waterproof jackets');
    expect(after.markdown.startsWith(before.markdown)).toBe(true);
    expect(after.markdown).toContain('Sponsored: waterproof jackets at half price this week.');
    expect(after.markdown).toContain('How fog signals were tuned by ear');
    expect(after.markdown.indexOf('fog signals')).toBeLessThan(after.markdown.indexOf('waterproof'));
    expect(after.dropped.map((d) => d.reason)).toEqual(['nav', 'aside', 'signup', 'nav']);
    expect(after.words).toBeGreaterThan(before.words);
    expect(readablePage(doc, { include: ['div.ad-slot'] }).markdown).toContain('waterproof jackets');
  });

  it('a dropped tag included from inside the kept root is converted by its content', () => {
    const r = readablePage(fixture('article-chrome.html'), { include: ['aside.pull-quote'] });
    expect(r.markdown).toContain('Every stripe pattern on the coast is registered with the harbour authority.');
  });

  it('selectors that match nothing, more than one element, or do not parse add nothing', () => {
    const doc = fixture('article-chrome.html');
    const plain = readablePage(doc).markdown;
    expect(readablePage(doc, { include: ['div.gone', 'p', '::nope('] }).markdown).toBe(plain);
  });

  it('the cap applies to the whole body', () => {
    const big = `<p>${'word '.repeat(2000)}</p>`.repeat(60);
    const doc = new DOMParser().parseFromString(
      `<html><body><article><p>short</p></article><aside class="related">${big}</aside></body></html>`,
      'text/html',
    );
    const r = readablePage(doc, { include: ['aside.related'] });
    expect(r.truncated).toBe(true);
    expect(bytes(r.markdown)).toBeLessThanOrEqual(MAX_MARKDOWN_BYTES);
  });
});

describe('countWords', () => {
  it('counts tokens holding a letter or digit; markdown markers are not words', () => {
    expect(countWords('# Title\n\n-   one two\n\n> 3 — ok')).toBe(5);
    expect(countWords('')).toBe(0);
  });
});

describe('capMarkdown', () => {
  it('cap is 512 KiB and the marker is exact', () => {
    expect(MAX_MARKDOWN_BYTES).toBe(512 * 1024);
    expect(TRUNCATION_MARKER).toBe('\n\n[truncated by ctxt-browser]');
  });

  it('leaves text at the limit untouched', () => {
    const s = 'a'.repeat(100);
    expect(capMarkdown(s, 100)).toEqual({ markdown: s, truncated: false });
  });

  it('cuts by UTF-8 bytes and never splits a character', () => {
    const s = 'é'.repeat(100) + '😀'.repeat(50);
    for (const limit of [60, 61, 150, 151, 152, 153]) {
      const { markdown, truncated } = capMarkdown(s, limit);
      expect(truncated).toBe(true);
      expect(bytes(markdown)).toBeLessThanOrEqual(limit);
      expect(markdown.endsWith(TRUNCATION_MARKER)).toBe(true);
      expect(markdown).not.toContain('�');
      const body = markdown.slice(0, -TRUNCATION_MARKER.length);
      expect(s.startsWith(body)).toBe(true);
    }
  });
});

describe('htmlToMarkdown', () => {
  it('atx headings, fenced code, dash bullets', () => {
    const md = htmlToMarkdown('<h2>Title</h2><ul><li>one</li></ul><pre><code>x = 1\n</code></pre>');
    expect(md).toContain('## Title');
    expect(md).toContain('-   one');
    expect(md).toContain('```\nx = 1\n```');
  });

  it('tables become pipe tables; pipes and newlines in cells are escaped', () => {
    const md = htmlToMarkdown(
      '<table><tr><th>a</th><th>b</th></tr><tr><td>x | y</td><td>line<br>two</td></tr></table>',
    );
    expect(md).toContain('| a | b |\n| --- | --- |\n| x \\| y | line two |');
  });

  it('drops scripts, styles, forms and page chrome tags', () => {
    const md = htmlToMarkdown(
      '<div><script>evil()</script><style>p{}</style><nav>menu</nav><p>keep</p><footer>foot</footer></div>',
    );
    expect(md.trim()).toBe('keep');
  });
});
