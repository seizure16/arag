'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

test('Sidebar groups username, avatar and accessible icon-only disconnect in one row', () => {
  const html = fs.readFileSync(`${__dirname}/assets/index.html`, 'utf8');
  const css = fs.readFileSync(`${__dirname}/assets/style.css`, 'utf8');
  assert.match(html, /class="sidebar-account">.*id="account-avatar".*id="account-username".*id="disconnect".*<\/button><\/div>/);
  assert.match(html, /id="disconnect" type="button" aria-label="Disconnect" title="Disconnect"><svg[^>]*aria-hidden="true"/);
  assert.match(css, /\.sidebar-account\{display:flex;align-items:center/);
  assert.match(css, /#disconnect\{[^}]*flex:none[^}]*border:0/);
});

test('Movies lifecycle, polling, detail routes and folder failure recovery', async () => {
  const nodes = new Map();
  const document = {
    activeElement: null,
    getElementById(id) { if (!nodes.has(id)) nodes.set(id, new Node(id)); return nodes.get(id); },
    createElement() { return new Node(); },
    createElementNS() { return new Node(); },
    querySelectorAll() { return []; },
    addEventListener() {}
  };
  class Node {
    constructor(id = '') { this.id = id; this.children = []; this.dataset = {}; this.value = ''; this.listeners = {}; this.attributes = {}; }
    setAttribute(k, v) { this.attributes[k] = v; }
    removeAttribute(k) { delete this.attributes[k]; }
    append(...children) { this.children.push(...children); }
    replaceChildren(...children) { this.children = children; }
    addEventListener(k, fn) { this.listeners[k] = fn; }
    click() { this.listeners.click?.({ target: this }); }
    focus() { document.activeElement = this; }
    showModal() { this.open = true; }
    close() { this.open = false; }
    querySelectorAll(selector) {
      const descendants = this.children.flatMap(node => [node, ...node.querySelectorAll('*')]);
      return descendants.filter(node => selector === '*' || (selector === 'details[open]' && node.tag === 'details' && node.open) || (selector === '[data-episode]' && node.dataset.episode) || (selector === 'summary, button' && ['summary', 'button'].includes(node.tag)));
    }
    closest(selector) { return selector === '#entries .entry' && this.dataset.id ? this : null; }
  }
  const item = { id: 'movie', name: 'Actual filename.mkv', video: true, directory: false, watched: false, size: 12 };
  const folder = { username: 'élodie', name: 'Root', breadcrumbs: [{ id: '', name: 'Root' }], entries: [] };
  let catalog = { source: 'films/', scanning: false, scanned: 0, error: '', updated: '', entries: [] };
  const calls = [];
  let failBrowse = false;
  let nextTimer = 0;
  const timers = new Map();
  const context = {
    document, URL, AbortController, Intl, console,
    scrollX: 0, scrollY: 0,
    scrollTo(position) { context.scrollX = position.left; context.scrollY = position.top; },
    setTimeout(fn, ms) { const id = ++nextTimer; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    async fetch(url, options) {
      const path = url.slice(5); calls.push(path);
      let data;
      let ok = true;
      if (path === 'session') data = { csrf: 'token', tmdbConfigured: true, connected: true, directory: folder };
      else if (path === 'movies/sync' || path === 'movies/scan') data = catalog = { ...catalog, scanning: true, entries: [item] };
      else if (path === 'movies') data = catalog;
      else if (path === 'movies/search') {
        assert.deepEqual(JSON.parse(options.body), { id: 'movie' });
        assert.equal(options.headers['X-Arag-CSRF'], 'token');
        data = { query: 'Actual filename', year: '2020', results: [{ id: 42, title: 'Identified title', year: '2020', overview: 'Synopsis', posterPath: '/poster.jpg' }] };
      }
      else if (path === 'movies/identify') {
        assert.deepEqual(JSON.parse(options.body), { id: 'movie', tmdbId: 42 });
        data = catalog = { ...catalog, entries: [{ ...item, metadata: { id: 42, title: 'Identified title', year: '2020', overview: 'Synopsis', posterPath: '/poster.jpg' } }] };
      }
      else if (path === 'movies/unidentify') data = catalog = { ...catalog, entries: [item] };
      else if (path === 'movies/play') data = { ok: true };
      else if (path === 'movies/watched') data = catalog = { ...catalog, entries: [{ ...item, watched: JSON.parse(options.body).watched }] };
      else if (path === 'browse') {
        ok = !failBrowse;
        data = ok ? { ...folder, breadcrumbs: [...folder.breadcrumbs, { id: 'child', name: 'Child' }] } : { error: 'Unavailable' };
      } else throw new Error(`Unexpected request ${path}`);
      return { ok, json: async () => data };
    }
  };
  const settle = async () => { for (let i = 0; i < 100; i++) await Promise.resolve(); };
  vm.runInNewContext(fs.readFileSync(`${__dirname}/assets/app.js`, 'utf8'), context);
  await settle();
  const get = (id) => document.getElementById(id);
  assert.deepEqual(calls.slice(0, 3), ['session', 'movies', 'movies/scan']);
  assert.equal(get('folder-title').textContent, 'Movies');
  assert.equal(get('account-username').textContent, 'élodie');
  assert.equal(get('account-username').title, 'élodie');
  assert.equal(get('account-avatar').textContent, 'É');
  assert.equal(get('entries').children[0].children[0].dataset.watched, 'false');
  assert.equal(get('entries').dataset.section, 'movies');
  get('filter').value = 'Actual';
  get('entries').children[0].children[0].focus();
  const poll = [...timers.values()].find((timer) => timer.ms === 1000);
  assert.ok(poll);
  await poll.fn();
  assert.equal(get('filter').value, 'Actual');
  assert.equal(document.activeElement.dataset.id, 'movie');
  context.scrollY = 850;
  get('entries').children[0].children[0].click();
  assert.equal(context.scrollY, 0, 'Details open at the top instead of retaining grid scroll');
  assert.equal(document.activeElement, get('back'));
  get('identify').focus();
  get('identify').click(); await settle();
  assert.equal(get('identify-dialog').open, true);
  assert.equal(get('identify-query').value, 'Actual filename');
  get('identify-results').children[0].click(); await settle();
  assert.equal(get('identify-dialog').open, false);
  assert.equal(document.activeElement, get('identify'));
  assert.equal(get('detail-name').textContent, 'Identified title');
  assert.equal(get('detail-filename').textContent, item.name);
  assert.equal(get('detail-overview').textContent, 'Synopsis');
  get('unidentify').click(); await settle();
  assert.equal(get('detail-name').textContent, item.name);
  get('play').click(); await settle();
  assert.equal(calls.at(-1), 'movies/play');
  get('mark').click(); await settle();
  assert.equal(calls.at(-1), 'movies/watched');
  let card = get('entries').children[0].children[0];
  assert.equal(card.dataset.watched, 'true');
  assert.match(card.attributes['aria-label'], /, watched$/);
  assert.equal(card.children[0].children.some(node => node.className === 'kind'), false);
  assert.equal(card.children[0].children.find(node => node.className === 'badge').textContent, '✓ Watched');
  get('mark').click(); await settle();
  card = get('entries').children[0].children[0];
  assert.equal(card.dataset.watched, 'false');
  assert.match(card.attributes['aria-label'], /, unwatched$/);
  assert.equal(card.children[0].children.find(node => node.className === 'badge').textContent, '');
  get('back').click();
  assert.equal(context.scrollY, 850, 'Returning restores the grid scroll position');
  assert.equal(document.activeElement.dataset.id, 'movie');
  let toggle = get('entries').children[0].children[1];
  assert.equal(toggle.attributes['aria-pressed'], 'false');
  assert.match(toggle.attributes['aria-label'], /Mark as watched/);
  toggle.click(); await settle();
  assert.equal(calls.at(-1), 'movies/watched');
  assert.equal(get('detail').hidden, true, 'Quick marking must not open details');
  toggle = get('entries').children[0].children[1];
  assert.equal(toggle.attributes['aria-pressed'], 'true');
  assert.equal(document.activeElement, toggle);
  toggle.click(); await settle();
  assert.equal(get('entries').children[0].children[1].attributes['aria-pressed'], 'false');
  assert.equal(get('entries').children[0].children[0].dataset.watched, 'false');
  catalog = { ...catalog, scanning: false };
  const progress = [...timers.values()].find(t => t.ms === 1000);
  if (progress) await progress.fn();
  failBrowse = true;
  get('root').click(); await settle();
  assert.equal(get('movies').attributes['aria-current'], 'page');
  get('refresh').click(); await settle();
  assert.equal(calls.at(-1), 'movies/sync');
  failBrowse = false;
  get('root').click(); await settle();
  assert.equal(get('root').attributes['aria-current'], 'page');
  assert.equal(get('entries').dataset.section, 'folders');
  assert.equal(get('parent').hidden, false);
  get('parent').click(); await settle();
  assert.equal(calls.at(-1), 'browse');
});

test('Movie and TV grids share portrait proportions without changing folder or list artwork', () => {
  const css = fs.readFileSync(`${__dirname}/assets/style.css`, 'utf8');
  const rule = css.match(/\.entries\.grid\[data-section="movies"\] \.art,\.entries\.grid\[data-section="tv-shows"\] \.art\{([^}]+)\}/);
  assert.ok(rule, 'Portrait artwork must be shared by Movies and TV grids only');
  assert.match(rule[1], /height:auto(?:;|$)/);
  assert.match(rule[1], /aspect-ratio:2\/3(?:;|$)/);
  assert.match(css, /\.entries\.grid\{[^}]*grid-template-columns:repeat\(4,minmax\(0,1fr\)\)/);
});

test('Movie and TV grids share five and six columns on desktop without changing folder grids', () => {
  const css = fs.readFileSync(`${__dirname}/assets/style.css`, 'utf8');
  for (const [width, columns] of [[1100, 5], [1400, 6]]) {
    assert.ok(css.includes(`@media(min-width:${width}px){.entries.grid[data-section="movies"],.entries.grid[data-section="tv-shows"]{grid-template-columns:repeat(${columns},minmax(0,1fr))}}`));
  }
  assert.match(css, /@media\(max-width:900px\)[\s\S]*?\.entries\.grid\{grid-template-columns:repeat\(3,minmax\(0,1fr\)\)/);
  assert.match(css, /@media\(max-width:600px\)[\s\S]*?\.entries\.grid\{[^}]*grid-template-columns:repeat\(2,minmax\(0,1fr\)\)/);
});

// A small DOM model keeps all requests local and exposes dialog lifecycle events.
test('Movies sorts locally by title, descending year and descending TMDB rating', async () => {
  const h = await identificationHarness();
  const entries = [
    { ...h.item, id: 'z', name: 'Zulu.mkv' },
    { ...h.item, id: 'b', name: 'B.mkv', metadata: { title: 'Bravo', year: '2020', genres: ['Drama', 'Action'], voteAverage: 9, voteCount: 0 } },
    { ...h.item, id: 'a', name: 'A.mkv', watched: true, metadata: { title: 'Alpha', year: '2020', genres: ['Drama'], voteAverage: 8, voteCount: 10 } },
    { ...h.item, id: 'c', name: 'C.mkv', metadata: { title: 'Charlie', year: '2024', genres: ['Action'], voteAverage: 6, voteCount: 20 } },
    { ...h.item, id: 'd', name: 'D.mkv', metadata: { title: 'Delta', year: '', genres: [], voteAverage: 0, voteCount: 1 } }
  ];
  h.setCatalog({ entries }); await h.poll();
  h.get('back').click();
  const ids = () => Array.from(h.get('entries').children, card => card.children[0].dataset.id);
  const sort = value => { h.get('movie-sort').value = value; h.get('movie-sort').emit('change'); };
  assert.equal(h.get('movie-sort-control').hidden, false);
  assert.deepEqual(ids(), ['a', 'b', 'c', 'd', 'z']);
  const requests = h.calls.length;
  sort('year'); assert.deepEqual(ids(), ['c', 'a', 'b', 'd', 'z']);
  sort('rating'); assert.deepEqual(ids(), ['a', 'c', 'd', 'b', 'z']);
  assert.equal(h.calls.length, requests, 'sorting does not make requests');
  h.get('filter').value = 'Bravo'; h.get('filter').emit('input');
  assert.deepEqual(ids(), ['b']);
  h.get('filter').value = ''; h.get('filter').emit('input');
  h.setCatalog({ entries }); await h.poll();
  assert.equal(h.get('movie-sort').value, 'rating');
  assert.deepEqual(ids(), ['a', 'c', 'd', 'b', 'z']);
  assert.deepEqual(entries.map(entry => entry.id), ['z', 'b', 'a', 'c', 'd'], 'source order is not mutated');
});

test('Movie grid highlights show valid ratings and compact runtimes between title and file metadata', async () => {
  const h = await identificationHarness();
  const cases = [
    [{ voteAverage: 7.6, voteCount: 20, runtime: 162 }, ['★ 7.6', ' · ', '2h 42m']],
    [{ runtime: 120 }, ['2h']],
    [{ runtime: 45, voteAverage: 8, voteCount: 0 }, ['45m']],
    [{ voteAverage: 0, voteCount: 1 }, ['★ 0']],
    [{ runtime: -1, voteAverage: 11, voteCount: 1 }, []],
    [{ runtime: '120', voteAverage: 7, voteCount: Infinity }, []],
    [undefined, []]
  ];
  for (const [metadata, expected] of cases) {
    h.setCatalog({ entries: [{ ...h.item, metadata: metadata ? { ...h.movie, ...metadata } : undefined }] });
    await h.poll();
    const card = h.get('entries').children[0].children[0];
    const highlights = card.children.find(node => node.className === 'movie-highlights');
    assert.deepEqual(highlights ? Array.from(highlights.children, node => node.textContent) : [], expected);
    assert.equal(card.children[1].className, 'entry-name');
    assert.equal(card.children.at(-1).className, 'entry-meta');
    if (metadata?.runtime === 162) assert.match(card.attributes['aria-label'], /TMDB rating: 7.6 out of 10, Runtime: 162 minutes/);
  }
});

async function identificationHarness(configured = true) {
  const nodes = new Map(), all = [], calls = [], timers = new Map(), handlers = {};
  let timerID = 0;
  const document = {
    activeElement: null,
    getElementById(id) { if (!nodes.has(id)) nodes.set(id, new Node('button', id)); return nodes.get(id); },
    createElement(tag) { return new Node(tag); },
    createElementNS(namespace, tag) { return new Node(tag); },
    querySelectorAll(selector) { return selector === 'button' ? all.filter(n => n.tag === 'button') : []; },
    addEventListener(type, fn) { handlers[type] = fn; }
  };
  class Node {
    constructor(tag, id = '') { this.tag = tag; this.id = id; this.children = []; this.dataset = {}; this.value = ''; this.attributes = {}; this.listeners = {}; all.push(this); }
    setAttribute(k, v) { this.attributes[k] = v; }
    removeAttribute(k) { delete this.attributes[k]; }
    append(...nodes) { this.children.push(...nodes); }
    replaceChildren(...nodes) { this.children = nodes; }
    addEventListener(type, fn) { this.listeners[type] = fn; }
    emit(type) { return this.listeners[type]?.({ target: this, preventDefault() {} }); }
    click() { if (!this.disabled) return this.emit('click'); }
    focus() { document.activeElement = this; }
    showModal() { this.open = true; }
    close() { this.open = false; }
    querySelectorAll(selector) {
      const descendants = this.children.flatMap(node => [node, ...node.querySelectorAll('*')]);
      return descendants.filter(node => selector === '*' || (selector === 'details[open]' && node.tag === 'details' && node.open) || (selector === '[data-episode]' && node.dataset.episode) || (selector === 'summary, button' && ['summary', 'button'].includes(node.tag)));
    }
    closest(selector) { return selector === '#entries .entry' && this.dataset.id ? this : null; }
  }
  const item = { id: 'file', name: 'Original.Release.mkv', video: true, directory: false, watched: false, size: 100 };
  const movie = { id: 7, title: 'Different title', year: '1999', overview: 'A synopsis.', posterPath: '/a b.jpg' };
  let catalog = { source: 'films', scanning: true, scanned: 1, error: '', updated: 'now', tmdbConfigured: configured, entries: [item] };
  let tvCatalog = null;
  const queue = [];
  const response = (data, ok = true) => ({ ok, json: async () => data });
  const context = { document, URL, AbortController, Intl, console,
    scrollTo() {},
    setTimeout(fn, ms) { timers.set(++timerID, { fn, ms }); return timerID; },
    clearTimeout(id) { timers.delete(id); },
    async fetch(url, options) {
      assert.ok(url.startsWith('/api/'), 'only local backend requests');
      const path = url.slice(5), body = options.body && JSON.parse(options.body);
      calls.push({ path, body, options });
      if (body) assert.equal(options.headers['X-Arag-CSRF'], 'csrf');
      if (path === 'session') return response({ csrf: 'csrf', connected: true, tmdbConfigured: configured, directory: { name: 'Root', breadcrumbs: [{ id: '', name: 'Root' }], entries: [] } });
      if (path === 'tv-shows') return response(tvCatalog);
      if (path === 'tv-shows/play') return response({ ok: true });
      if (path === 'tv-shows/season-watched') {
        if (queue.length) return queue.shift()(options);
        for (const show of tvCatalog.shows) for (const season of show.seasons) if (show.id === body.id && season.number === body.season) for (const episode of season.episodes) episode.watched = body.watched;
        return response(tvCatalog);
      }
      if (path === 'tv-shows/watched') {
        for (const show of tvCatalog.shows) for (const season of show.seasons) for (const episode of season.episodes) if (episode.id === body.id) episode.watched = body.watched;
        return response(tvCatalog);
      }
      if (path === 'movies') return response(catalog);
      if (path === 'movies/sync' || path === 'movies/sync-stop') {
        assert.deepEqual(body, {});
        const stop = path.endsWith('sync-stop');
        catalog = { ...catalog, scanning: !stop, sync: { id: stop ? catalog.sync.id : (catalog.sync?.id || 0) + 1, running: !stop, phase: stop ? 'stopped' : 'scanning', error: '' }, identification: { running: false } };
        return response(catalog);
      }
      if (path === 'movies/metadata/refresh' || path === 'movies/identify-stop') {
        assert.deepEqual(body, {});
        assert.equal(options.method, 'POST');
        catalog = { ...catalog, identification: { refreshing: true, running: path.endsWith('/refresh'), stopped: path.endsWith('identify-stop'), processed: 0, total: 1, identified: 0 } };
        return response(catalog);
      }
      if (path === 'movies/search') return queue.length ? queue.shift()(options) : response({ query: 'Server guess', year: '2001', results: [movie] });
      if (path === 'movies/identify' || path === 'movies/unidentify') {
        if (queue.length) return queue.shift()(options);
        catalog = { ...catalog, entries: [{ ...item, ...(path.endsWith('/identify') ? { metadata: movie } : {}) }] };
        return response(catalog);
      }
      throw new Error(`Unexpected request: ${path}`);
    }
  };
  const settle = async () => { for (let i = 0; i < 100; i++) await Promise.resolve(); };
  vm.runInNewContext(fs.readFileSync(`${__dirname}/assets/app.js`, 'utf8'), context);
  await settle();
  const get = id => document.getElementById(id);
  get('entries').children[0].children[0].click();
  return { get, calls, timers, handlers, queue, response, settle, document, movie, item, context,
    setTV(value) { tvCatalog = value; },
    setCatalog(value) { catalog = { ...catalog, ...value }; },
    async poll() { const entry = [...timers].find(([, t]) => t.ms === 1000); assert.ok(entry); timers.delete(entry[0]); await entry[1].fn(); await settle(); }
  };
}

test('compact sync chains scan and identify, keeps detail progress and notifies once', async () => {
  const h = await identificationHarness(); const { get } = h;
  h.setCatalog({ scanning: false }); await h.poll();
  get('refresh').click(); await h.settle();
  assert.equal(h.calls.at(-1).path, 'movies/sync');
  assert.equal(get('refresh').disabled, true);
  assert.match(get('sync-message').textContent, /Scanning/);
  assert.equal(get('sync-stop').hidden, false);
  h.setCatalog({ scanning: false, sync: { id: 1, running: true, phase: 'identifying' }, identification: { running: true, processed: 1, total: 2 } }); await h.poll();
  assert.match(get('sync-message').textContent, /1 \/ 2/);
  h.setCatalog({ sync: { id: 1, running: false, phase: 'completed' }, identification: { running: false }, entries: [{ ...h.item, metadata: h.movie }] }); await h.poll();
  assert.equal(get('detail-name').textContent, h.movie.title);
  assert.match(get('toast').textContent, /completed/);
  assert.match(get('toast').textContent, /1 movies/);
  assert.equal(get('sync-status').hidden, true);
  assert.equal([...h.timers.values()].some(t => t.ms === 1000), false);
  const timer = [...h.timers.values()].find(t => t.ms === 4500); timer.fn();
  get('movies').click(); await h.settle();
  assert.equal(get('toast').hidden, true);
});

test('stop in either phase, persistent dismissible errors and tokenless sync', async () => {
  const h = await identificationHarness(false), { get } = h;
  h.setCatalog({ scanning: false }); await h.poll();
  assert.equal(get('refresh').disabled, false);
  for (const phase of ['scanning', 'identifying']) {
    get('refresh').click(); await h.settle();
    if (phase === 'identifying') {
      h.setCatalog({ scanning: false, sync: { id: 2, running: true, phase }, identification: { running: true } }); await h.poll();
    }
    get('sync-stop').click(); await h.settle();
    assert.equal(h.calls.at(-1).path, 'movies/sync-stop');
    assert.match(get('toast').textContent, /stopped/);
    assert.equal(get('sync-status').hidden, true);
  }
  get('refresh').click(); await h.settle();
  h.setCatalog({ scanning: false, sync: { id: 3, running: false, phase: 'error', error: 'Sanitized failure' } }); await h.poll();
  assert.match(get('sync-message').textContent, /Sanitized failure/);
  assert.equal(get('sync-status').hidden, false);
  get('sync-dismiss').click();
  assert.equal(get('sync-status').hidden, true);
  get('movies').click(); await h.settle();
  assert.equal(get('sync-status').hidden, true);
  get('refresh').click(); await h.settle();
  assert.equal(get('sync-status').hidden, false);
});

test('Detail actions have separate accessible playback, watched and identification groups', () => {
  const html = fs.readFileSync(`${__dirname}/assets/index.html`, 'utf8');
  assert.match(html, /class="detail-playback" role="group" aria-label="Playback"/);
  assert.match(html, /class="detail-watch" role="group" aria-label="Watch status"/);
  assert.match(html, /class="detail-identification" role="group" aria-label="Movie identification"/);
  assert.match(html, /class="detail-secondary-actions"><button id="identify"/);
  for (const id of ['play', 'mark', 'identify', 'unidentify']) {
    assert.equal(html.split(`id="${id}"`).length - 1, 1);
  }
});

test('sync help is native, collapsed, and separate from the shared status row', () => {
  const html = fs.readFileSync(`${__dirname}/assets/index.html`, 'utf8');
  assert.match(html, /<details id="sync-help" hidden><summary>About library sync<\/summary>/);
  assert.match(html, /Without a TMDB token, sync only scans/);
  assert.ok(html.indexOf('id="sync-status"') < html.indexOf('id="browser"'));
  assert.doesNotMatch(html, /Identify missing movies|bulk-identification/);
});

test('identification workflow: guesses, edits, metadata, posters, filters, removal and polling', async () => {
  const h = await identificationHarness();
  const { get, settle } = h;
  get('identify').focus(); get('identify').click(); await settle();
  assert.deepEqual(h.calls.at(-1).body, { id: 'file' });
  assert.equal(get('identify-query').value, 'Server guess');
  assert.equal(get('identify-year').value, '2001');
  assert.equal([...h.timers.values()].some(t => t.ms === 1000), false);
  get('identify-query').value = 'Edited title'; get('identify-query').emit('input');
  get('identify-year').value = '1999'; get('identify-year').emit('input');
  assert.equal(get('identify-results').children.length, 0);
  get('identify-form').emit('submit'); await settle();
  assert.deepEqual(h.calls.at(-1).body, { id: 'file', query: 'Edited title', year: '1999' });
  const result = get('identify-results').children[0];
  assert.match(result.children[1].textContent, /Different title.*1999/);
  assert.equal(result.children[0].children[0].src, '/api/poster?path=%2Fa%20b.jpg');
  result.click(); await settle();
  assert.deepEqual(h.calls.at(-1).body, { id: 'file', tmdbId: 7 });
  assert.equal(get('identify-dialog').open, false);
  assert.equal(h.document.activeElement, get('identify'));
  assert.equal(get('detail-name').textContent, h.movie.title);
  assert.equal(get('detail-year').textContent, '1999');
  assert.equal(get('detail-overview').textContent, h.movie.overview);
  assert.equal(get('detail-filename').textContent, h.item.name);
  assert.equal(get('identify').textContent, 'Reidentify movie');
  const image = get('detail-art').children.at(-1);
  image.emit('error'); assert.equal(image.hidden, true);
  for (const query of ['Different', 'Original.Release']) {
    get('filter').value = query; get('filter').emit('input');
    assert.equal(get('entries').children.length, 1);
    assert.equal(get('entries').children[0].children[0].children[1].textContent, h.movie.title);
  }
  const poll = [...h.timers.values()].find(t => t.ms === 1000);
  assert.ok(poll); await poll.fn();
  assert.equal(get('detail-name').textContent, h.movie.title);
  get('unidentify').click(); await settle();
  assert.deepEqual(h.calls.at(-1).body, { id: 'file' });
  assert.equal(get('detail-name').textContent, h.item.name);
  assert.equal(get('detail-overview').textContent, '');
  assert.equal(get('unidentify').hidden, true);
});

test('identification unavailable gives environment guidance without requesting provider', async () => {
  const { get, calls, settle } = await identificationHarness(false);
  assert.match(get('tmdb-note').textContent, /ARAG_TMDB_TOKEN.*restart/);
  get('identify').click(); await settle();
  assert.equal(calls.some(c => c.path === 'movies/search'), false);
  assert.notEqual(get('identify-dialog').open, true);
});

test('search errors, empty results, retries and stale responses across edit and reopen', async () => {
  const h = await identificationHarness(); const { get, settle, queue, response } = h;
  queue.push(() => response({ error: 'Provider unavailable' }, false));
  get('identify').click(); await settle();
  assert.match(get('identify-status').textContent, /Provider unavailable/);
  assert.equal(get('identify-results').children.length, 0);
  queue.push(() => response({ query: '', year: '', results: [] }));
  get('identify-form').emit('submit'); await settle();
  assert.match(get('identify-status').textContent, /No movies found/);
  let finish;
  queue.push(() => new Promise(resolve => { finish = resolve; }));
  get('identify-form').emit('submit'); await settle();
  const pending = h.calls.at(-1);
  assert.match(get('identify-status').textContent, /Searching/);
  get('identify-query').value = 'New'; get('identify-query').emit('input');
  assert.equal(pending.options.signal.aborted, true);
  finish(response({ query: 'Stale', year: '', results: [h.movie] })); await settle();
  assert.equal(get('identify-results').children.length, 0);
  queue.push(() => new Promise(resolve => { finish = resolve; }));
  get('identify-form').emit('submit'); await settle();
  const oldSearch = h.calls.at(-1);
  get('identify-close').click();
  assert.equal(oldSearch.options.signal.aborted, true);
  get('identify').click(); await settle();
  finish(response({ query: 'Wrong old guess', year: '1900', results: [] })); await settle();
  assert.equal(get('identify-query').value, 'Server guess');
  assert.equal(get('identify-results').children.length, 1);
  let prevented = false;
  h.handlers.keydown({ key: 'h', target: get('identify-close'), preventDefault() { prevented = true; } });
  assert.equal(prevented, false);
  assert.equal(get('detail-name').textContent, h.item.name);
});

test('mutation locks dialog dismissal, reports failure in dialog and allows retry', async () => {
  const h = await identificationHarness(); const { get, settle, queue, response } = h;
  get('identify').click(); await settle();
  let finish;
  queue.push(() => new Promise(resolve => { finish = resolve; }));
  get('identify-results').children[0].click(); await settle();
  assert.equal(get('identify-close').disabled, true);
  get('identify-close').click();
  get('identify-dialog').emit('cancel');
  assert.equal(get('identify-dialog').open, true);
  finish(response({ error: 'Association failed' }, false)); await settle();
  assert.equal(get('identify-close').disabled, false);
  assert.match(get('identify-status').textContent, /Association failed/);
  assert.equal(get('detail-name').textContent, h.item.name);
  get('identify-results').children[0].click(); await settle();
  assert.equal(get('identify-dialog').open, false);
  assert.equal(get('detail-name').textContent, h.movie.title);
});

test('Rich details render safe metadata, compact summary and optional credits without fetching details', async () => {
  const h = await identificationHarness(), { get } = h;
  const unsafe = '<img src=x onerror=alert(1)>';
  const update = async metadata => {
    h.setCatalog({ entries: [{ ...h.item, metadata }] });
    const before = h.calls.length;
    await h.poll();
    assert.deepEqual(h.calls.slice(before).map(call => call.path), ['movies']);
  };
  await update({ ...h.movie, runtime: 134, genres: ['Drama', 'Adventure'], voteAverage: 7.8, voteCount: 1234, directors: ['Jane Doe'], cast: ['One', 'Two', 'Three', 'Four', 'Five'] });
  assert.equal(get('detail-tmdb').hidden, false);
  assert.equal(get('detail-tmdb').attributes.href, `https://www.themoviedb.org/movie/${h.movie.id}`);
  for (const id of [undefined, 0, -1, 1.5, '42', 'javascript:alert(1)', Number.MAX_SAFE_INTEGER + 1]) {
    await update({ ...h.movie, id });
    assert.equal(get('detail-tmdb').hidden, true);
    assert.equal(get('detail-tmdb').attributes.href, undefined);
  }
  await update({ ...h.movie, runtime: 134, genres: ['Drama', 'Adventure'], voteAverage: 7.8, voteCount: 1234, directors: ['Jane Doe'], cast: ['One', 'Two', 'Three', 'Four', 'Five'] });
  assert.equal(get('detail-year').textContent, '1999 · 2 h 14 min · Drama, Adventure');
  assert.equal(get('detail-tmdb').textContent, 'TMDB 7.8 / 10 · 1,234 votes');
  assert.equal(get('detail-director-label').textContent, 'Director');
  assert.equal(get('detail-directors').textContent, 'Jane Doe');
  assert.equal(get('detail-cast').textContent, 'One, Two, Three, Four');
  assert.equal(get('detail-credits').hidden, false);
  await update({ ...h.movie });
  assert.equal(get('detail-year').textContent, '1999');
  assert.equal(get('detail-tmdb').textContent, 'TMDB');
  assert.equal(get('detail-rating').hidden, false);
  for (const id of ['detail-credits', 'detail-director-row', 'detail-cast-row']) assert.equal(get(id).hidden, true);
  for (const runtime of [0, -1, 1.5, Infinity, NaN, '134']) {
    await update({ runtime, genres: [{ name: 'Drama' }, null, 1], directors: [{}], cast: 'Actor', voteAverage: 8, voteCount: 0 });
    assert.equal(get('detail-year').hidden, true);
    assert.equal(get('detail-rating').hidden, true);
    assert.equal(get('detail-credits').hidden, true);
  }
  for (const voteAverage of [-1, 11, NaN, Infinity, '7.8', undefined]) {
    await update({ voteAverage, voteCount: 1234 });
    assert.equal(get('detail-rating').hidden, true);
  }
  await update({ title: unsafe, overview: unsafe, genres: [unsafe, {}], directors: [unsafe, 'Other'], cast: [unsafe], runtime: 60 });
  assert.equal(get('detail-name').textContent, unsafe);
  assert.equal(get('detail-overview').textContent, unsafe);
  assert.equal(get('detail-year').textContent, `1 h · ${unsafe}`);
  assert.equal(get('detail-director-label').textContent, 'Directors');
  assert.equal(get('detail-directors').textContent, `${unsafe}, Other`);
  assert.equal(get('detail-cast').textContent, unsafe);
  for (const id of ['detail-name', 'detail-overview', 'detail-directors', 'detail-cast']) assert.equal(get(id).children.length, 0);
});

test('Detail reading order keeps primary actions near the title and identification after file information', () => {
  const html = fs.readFileSync(`${__dirname}/assets/index.html`, 'utf8');
  const ids = ['detail-name', 'detail-year', 'detail-rating', 'play', 'mark', 'detail-overview', 'detail-credits', 'detail-file-heading', 'detail-filename', 'identification'];
  for (let i = 1; i < ids.length; i++) assert.ok(html.indexOf(`id="${ids[i - 1]}"`) < html.indexOf(`id="${ids[i]}"`));
  const js = fs.readFileSync(`${__dirname}/assets/app.js`, 'utf8');
  assert.doesNotMatch(js, /innerHTML/);
});


test('metadata refresh is a secondary action in collapsed library options', () => {
  const html = fs.readFileSync(`${__dirname}/assets/index.html`, 'utf8');
  const options = html.match(/<details id="library-options" hidden>([\s\S]*?)<\/details>/);
  assert.ok(options);
  assert.match(options[1], /<summary>Library options<\/summary>/);
  assert.match(options[1], /id="refresh-metadata"/);
  assert.match(options[1], /without changing matches or watched status/);
  assert.equal(html.split('id="refresh-metadata"').length - 1, 1);
  assert.doesNotMatch(html.match(/<div class="toolbar">([\s\S]*?)<div id="entries"/)[1], /id="refresh-metadata"/);
});

test('metadata refresh uses existing polling and identification stop, preserving watched entries', async () => {
  const h = await identificationHarness(), { get } = h;
  assert.equal(get('refresh-metadata').disabled, true);
  h.setCatalog({ scanning: false, entries: [{ ...h.item, watched: true, metadata: h.movie }] });
  await h.poll();
  assert.equal(get('refresh-metadata').disabled, false);
  get('refresh-metadata').click(); await h.settle();
  assert.equal(h.calls.at(-1).path, 'movies/metadata/refresh');
  assert.equal(get('refresh-metadata').disabled, true);
  assert.match(get('sync-message').textContent, /Refreshing movie metadata/);
  get('sync-stop').click(); await h.settle();
  assert.equal(h.calls.at(-1).path, 'movies/identify-stop');
  assert.match(get('toast').textContent, /metadata refresh stopped/);
  get('refresh-metadata').click(); await h.settle();
  h.setCatalog({ identification: { refreshing: true, running: false, identified: 1, processed: 1, total: 1 } });
  await h.poll();
  assert.match(get('toast').textContent, /metadata refresh completed.*1 refreshed/);
  assert.equal(get('mark').textContent, 'Mark as unwatched');
});

test('metadata refresh cannot start without TMDB configuration', async () => {
  const h = await identificationHarness(false);
  h.setCatalog({ scanning: false }); await h.poll();
  assert.equal(h.get('refresh-metadata').disabled, true);
  const before = h.calls.length;
  h.get('refresh-metadata').click(); await h.settle();
  assert.equal(h.calls.length, before);
});


test('Letter keys do not navigate grids or close movie details', async () => {
  const h = await identificationHarness();
  const key = value => h.handlers.keydown({ key: value, target: h.document.activeElement, preventDefault() { throw new Error('Letter key must not be handled'); } });
  h.get('play').focus();
  for (const letter of ['h', 'j', 'k', 'l']) {
    key(letter);
    assert.equal(h.get('detail').hidden, false);
    assert.equal(h.document.activeElement, h.get('play'));
  }
  h.get('back').click();
  const card = h.get('entries').children[0].children[0];
  card.focus();
  for (const letter of ['h', 'j', 'k', 'l']) {
    key(letter);
    assert.equal(h.document.activeElement, card);
  }
});

test('TV navigation opens seasons, supports episode keyboard controls, watched and playback, and unknown videos', async () => {
  const h = await identificationHarness();
  const episode = { ...h.item, id: 'episode', name: 'Example.S01E02.mkv', season: 1, episode: 2 };
  const unknown = { ...h.item, id: 'unknown', name: 'Unparsed video.mkv' };
  h.setTV({ source: 'series', scanning: false, scanned: 1, updated: 'now', error: '', tmdbConfigured: true, entries: [episode, unknown], shows: [{ id: 'show', name: 'Example', total: 1, watched: 0, seasons: [{ number: 1, episodes: [episode] }] }], unrecognized: [unknown] });
  h.get('tv-shows').click(); await h.settle();
  assert.equal(h.calls.at(-1).path, 'tv-shows');
  assert.equal(h.get('folder-title').textContent, 'TV Shows');
  const cards = h.get('entries').children;
  assert.equal(cards.length, 2);
  assert.match(cards[0].children[0].children.at(-1).textContent, /0 \/ 1 present episodes watched/);
  cards[0].children[0].click();
  const container = h.get('tv-episodes');
  assert.equal(container.hidden, false);
  const controls = container.querySelectorAll('summary, button');
  assert.match(controls[0].textContent, /Season 1/);
  const key = value => h.handlers.keydown({ key: value, target: h.document.activeElement, preventDefault() {} });
  controls[0].focus(); key('ArrowDown');
  assert.equal(h.document.activeElement, controls[1]);
  for (const letter of ['h', 'j', 'k', 'l']) {
    key(letter); assert.equal(h.document.activeElement, controls[1], 'Letter keys must not navigate episode controls');
  }
  key('ArrowRight'); assert.equal(h.document.activeElement, controls[2]);
  key('ArrowLeft'); assert.equal(h.document.activeElement, controls[1]);
  key('ArrowUp'); assert.equal(h.document.activeElement, controls[0]);
  controls[2].click(); await h.settle();
  assert.equal(h.calls.at(-1).path, 'tv-shows/play');
  assert.deepEqual(h.calls.at(-1).body, { id: 'episode' });
  controls[3].click(); await h.settle();
  assert.equal(h.calls.at(-1).path, 'tv-shows/watched');
  assert.deepEqual(h.calls.at(-1).body, { id: 'episode', watched: true });
  assert.match(container.children[1].textContent, /1 \/ 1 present episodes watched/);
  h.get('back').click();
  const unknownCard = h.get('entries').children.find(card => card.children[0].dataset.id === 'unknown');
  assert.match(unknownCard.children[0].children.at(-1).textContent, /Unrecognized/);
  unknownCard.children[0].click();
  assert.equal(container.hidden, true);
  assert.equal(h.get('detail-name').textContent, unknown.name);
  assert.equal(h.get('identification').hidden, true);
  h.get('play').click(); await h.settle();
  assert.deepEqual(h.calls.at(-1).body, { id: 'unknown' });
  assert.equal(h.calls.at(-1).path, 'tv-shows/play');
});

test('season watched toggles present episodes, preserves expansion and focus, and reports failure', async () => {
  const h = await identificationHarness();
  const episodes = [ { ...h.item, id: 'one', watched: true }, { ...h.item, id: 'two', watched: false } ];
  h.setTV({ source: 'series', scanning: false, scanned: 1, updated: 'now', error: '', shows: [{ id: 'show', name: 'Example', seasons: [{ number: 1, episodes }, { number: 2, episodes: [] }] }], unrecognized: [] });
  h.get('tv-shows').click(); await h.settle();
  h.get('entries').children[0].children[0].click();
  const container = h.get('tv-episodes');
  const group = () => container.children[2];
  const toggle = () => group().children.find(node => node.className === 'tv-season-watched');
  group().open = true;
  assert.equal(toggle().textContent, 'Mark season as watched');
  assert.equal(group().children[1].tag, 'progress');
  assert.equal(group().children[1].value, 1);
  assert.equal(group().children[1].max, 2);
  assert.match(group().children[1].attributes['aria-valuetext'], /1 \/ 2/);
  assert.equal(container.children[3].children.filter(node => node.tag === 'button').length, 0, 'empty seasons have no action');
  for (const watched of [true, false]) {
    toggle().focus(); toggle().click(); await h.settle();
    assert.deepEqual(h.calls.at(-1).body, { id: 'show', season: 1, watched });
    assert.equal(h.calls.at(-1).options.method, 'POST');
    assert.equal(h.calls.at(-1).path, 'tv-shows/season-watched');
    assert.ok(episodes.every(episode => episode.watched === watched));
    assert.equal(group().children[1].value, watched ? 2 : 0);
    assert.equal(toggle().attributes['aria-pressed'], String(watched));
    assert.equal(h.document.activeElement, toggle());
    assert.equal(group().open, true);
    assert.match(h.get('toast').textContent, /Season marked/);
  }
  let finish;
  h.queue.push(() => new Promise(resolve => { finish = resolve; }));
  toggle().focus(); toggle().click(); await h.settle();
  const count = h.calls.length;
  toggle().click(); await h.settle();
  assert.equal(h.calls.length, count, 'busy actions cannot submit twice');
  finish(h.response({ error: 'Season update failed' }, false)); await h.settle();
  assert.equal(h.get('error').hidden, false);
  assert.equal(h.get('error-text').textContent, 'Season update failed');
  assert.equal(toggle().textContent, 'Mark season as watched');
  assert.equal(toggle().disabled, false);
  assert.equal(h.document.activeElement, toggle());
  assert.equal(group().open, true);
});

test('detail entrance runs on opening only and respects reduced motion', async () => {
  const h = await identificationHarness();
  let entrances = 0;
  h.get('detail').animate = () => { entrances++; };
  h.get('back').click();
  h.get('entries').children[0].children[0].click();
  assert.equal(entrances, 1);
  await h.poll();
  assert.equal(entrances, 1, 'polling must not restart the entrance');
  h.context.matchMedia = () => ({ matches: true });
  h.get('back').click();
  h.get('entries').children[0].children[0].click();
  assert.equal(entrances, 1, 'reduced motion disables the entrance');
});

test('poster reveal happens after load and is not replayed for an already loaded poster', async () => {
  const h = await identificationHarness();
  h.setCatalog({ entries: [{ ...h.item, metadata: h.movie }] });
  await h.poll();
  const poster = h.get('detail-art').children.find(node => node.tag === 'img');
  assert.equal(poster.dataset.revealed, 'false');
  poster.emit('load');
  assert.equal(poster.dataset.revealed, 'true');
  await h.poll();
  assert.equal(h.get('detail-art').children.find(node => node.tag === 'img').dataset.revealed, 'true');
});
