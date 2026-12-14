/**
 * Item picker fixtures (FR-24): a search-results list, a CSS grid, a list
 * whose items hold lists of their own, and an irregular list (a featured
 * item, an ad between results, a result missing fields). Test-only.
 */

export const SEARCH_LIST = `
<header><nav><a href="/">Home</a><a href="/about">About</a></nav></header>
<main>
  <h1>Results for otters</h1>
  <ol class="results">
    <li class="result"><h3><a href="https://papers.example.com/p/1?utm_source=x">Tool use in sea otters</a></h3>
      <span class="byline">A. Lutra</span> <time datetime="2026-03-01">1 Mar 2026</time>
      <p class="snippet">Sea otters crack shellfish on rocks.</p></li>
    <li class="result"><h3><a href="/p/2">Otter dens</a></h3>
      <span class="byline">B. Enhydra</span> <time datetime="2025-11-12">12 Nov 2025</time>
      <p class="snippet">Where otters rest.</p></li>
    <li class="result"><h3><a href="/p/3">River otters in winter</a></h3>
      <span class="byline">C. Lontra</span> <time datetime="2024-01-30">30 Jan 2024</time>
      <p class="snippet">Cold water, warm fur.</p></li>
    <li class="result"><h3><a href="/p/4">Otter diets</a></h3>
      <span class="byline">D. Pteronura</span> <time datetime="2023-06-02">2 Jun 2023</time>
      <p class="snippet">Fish, crabs and more.</p></li>
  </ol>
</main>`;

export const GRID = `
<section class="catalog" style="display:grid;grid-template-columns:repeat(3,1fr)">
  <div class="card"><img src="/a.png" alt=""><h2 class="card-title"><a href="/item/a">Alpha</a></h2><p class="desc">First.</p></div>
  <div class="card"><img src="/b.png" alt=""><h2 class="card-title"><a href="/item/b">Beta</a></h2><p class="desc">Second.</p></div>
  <div class="card"><img src="/c.png" alt=""><h2 class="card-title"><a href="/item/c">Gamma</a></h2><p class="desc">Third.</p></div>
  <div class="card"><img src="/d.png" alt=""><h2 class="card-title"><a href="/item/d">Delta</a></h2><p class="desc">Fourth.</p></div>
  <div class="card"><img src="/e.png" alt=""><h2 class="card-title"><a href="/item/e">Epsilon</a></h2><p class="desc">Fifth.</p></div>
</section>`;

export const NESTED = `
<div class="feed">
  <article class="post"><h2><a href="/posts/1">First post</a></h2><p class="summary">One.</p>
    <ul class="tags"><li class="tag">a</li><li class="tag">b</li><li class="tag">c</li></ul></article>
  <article class="post"><h2><a href="/posts/2">Second post</a></h2><p class="summary">Two.</p>
    <ul class="tags"><li class="tag">d</li><li class="tag">e</li><li class="tag">f</li><li class="tag">g</li></ul></article>
  <article class="post"><h2><a href="/posts/3">Third post</a></h2><p class="summary">Three.</p>
    <ul class="tags"><li class="tag">h</li><li class="tag">i</li><li class="tag">j</li></ul></article>
</div>`;

export const IRREGULAR = `
<div id="list">
  <div class="item"><h3><a href="/r/1">One</a></h3><span class="author">Ann</span><p class="abstract">First abstract.</p></div>
  <div class="item featured"><h3><a href="/r/2">Two</a></h3><span class="author">Bo</span><p class="abstract">Second abstract.</p></div>
  <div class="ad"><iframe title="ad"></iframe><p>Buy now</p></div>
  <div class="item"><h3><a href="/r/3">Three</a></h3><p class="abstract">No author here.</p></div>
  <div class="item"><h3><a href="/r/4">Four</a></h3><span class="author">Di</span><p class="abstract">Fourth abstract.</p></div>
</div>`;

/** Fewer than three alike siblings anywhere: no list. */
export const NO_LIST = `<article><h1>A post</h1><p id="only">Just one paragraph.</p><aside><p>Note.</p></aside></article>`;

/** A search-results list of `n` results, each with a title link and a snippet. */
export function longList(n: number): string {
  const items = Array.from(
    { length: n },
    (_, i) => `<li class="result"><h3><a href="/p/${i + 1}">Paper ${i + 1}</a></h3><p class="snippet">About paper ${i + 1}.</p></li>`,
  );
  return `<main><ol class="results">${items.join('')}</ol></main>`;
}
