'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');

test('Movies lifecycle, polling, detail routes and folder failure recovery', async () => {
  const nodes = new Map();
  const document = {
    activeElement: null,
    getElementById(id) { if (!nodes.has(id)) nodes.set(id, new Node(id)); return nodes.get(id); },
    createElement() { return new Node(); },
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
    closest(selector) { return selector === '#entries .entry' && this.dataset.id ? this : null; }
  }
  const item = { id: 'movie', name: 'Actual filename.mkv', video: true, directory: false, watched: false, size: 12 };
  const folder = { name: 'Root', breadcrumbs: [{ id: '', name: 'Root' }], entries: [] };
  let catalog = { source: 'films/', scanning: false, scanned: 0, error: '', updated: '', entries: [] };
  const calls = [];
  let failBrowse = false;
  let nextTimer = 0;
  const timers = new Map();
  const context = {
    document, URL, AbortController, Intl, console,
    setTimeout(fn, ms) { const id = ++nextTimer; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    async fetch(url, options) {
      const path = url.slice(5); calls.push(path);
      let data;
      let ok = true;
      if (path === 'session') data = { csrf: 'token', tmdbConfigured: true, connected: true, directory: folder };
      else if (path === 'movies/scan') data = catalog = { ...catalog, scanning: true, entries: [item] };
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
      else if (path === 'movies/watched') data = catalog = { ...catalog, entries: [{ ...item, watched: true }] };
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
  assert.equal(get('entries').dataset.section, 'movies');
  get('filter').value = 'Actual';
  get('entries').children[0].focus();
  const poll = [...timers.values()].find((timer) => timer.ms === 1000);
  assert.ok(poll);
  await poll.fn();
  assert.equal(get('filter').value, 'Actual');
  assert.equal(document.activeElement.dataset.id, 'movie');
  get('entries').children[0].click();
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
  get('back').click();
  assert.equal(document.activeElement.dataset.id, 'movie');
  failBrowse = true;
  get('root').click(); await settle();
  assert.equal(get('movies').attributes['aria-current'], 'page');
  get('refresh').click(); await settle();
  assert.equal(calls.at(-1), 'movies/scan');
  failBrowse = false;
  get('root').click(); await settle();
  assert.equal(get('root').attributes['aria-current'], 'page');
  assert.equal(get('entries').dataset.section, 'folders');
  assert.equal(get('parent').hidden, false);
  get('parent').click(); await settle();
  assert.equal(calls.at(-1), 'browse');
});

test('Movie grid artwork uses responsive portrait proportions without changing folder or list artwork', () => {
  const css = fs.readFileSync(`${__dirname}/assets/style.css`, 'utf8');
  const rule = css.match(/\.entries\.grid\[data-section="movies"\] \.art\{([^}]+)\}/);
  assert.ok(rule, 'Portrait artwork must be scoped to the Movies grid');
  assert.match(rule[1], /height:auto(?:;|$)/);
  assert.match(rule[1], /aspect-ratio:2\/3(?:;|$)/);
  assert.match(css, /\.entries\.grid\{[^}]*grid-template-columns:repeat\(4,minmax\(0,1fr\)\)/);
});

test('Movie grid adds five and six columns on desktop without changing folder grids', () => {
  const css = fs.readFileSync(`${__dirname}/assets/style.css`, 'utf8');
  for (const [width, columns] of [[1100, 5], [1400, 6]]) {
    assert.ok(css.includes(`@media(min-width:${width}px){.entries.grid[data-section="movies"]{grid-template-columns:repeat(${columns},minmax(0,1fr))}}`));
  }
  assert.match(css, /@media\(max-width:900px\)[\s\S]*?\.entries\.grid\{grid-template-columns:repeat\(3,minmax\(0,1fr\)\)/);
  assert.match(css, /@media\(max-width:600px\)[\s\S]*?\.entries\.grid\{[^}]*grid-template-columns:repeat\(2,minmax\(0,1fr\)\)/);
});

// A small DOM model keeps all requests local and exposes dialog lifecycle events.
async function identificationHarness(configured = true) {
  const nodes = new Map(), all = [], calls = [], timers = new Map(), handlers = {};
  let timerID = 0;
  const document = {
    activeElement: null,
    getElementById(id) { if (!nodes.has(id)) nodes.set(id, new Node('button', id)); return nodes.get(id); },
    createElement(tag) { return new Node(tag); },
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
    closest(selector) { return selector === '#entries .entry' && this.dataset.id ? this : null; }
  }
  const item = { id: 'file', name: 'Original.Release.mkv', video: true, directory: false, watched: false, size: 100 };
  const movie = { id: 7, title: 'Different title', year: '1999', overview: 'A synopsis.', posterPath: '/a b.jpg' };
  let catalog = { source: 'films', scanning: true, scanned: 1, error: '', updated: 'now', tmdbConfigured: configured, entries: [item] };
  const queue = [];
  const response = (data, ok = true) => ({ ok, json: async () => data });
  const context = { document, URL, AbortController, Intl, console,
    setTimeout(fn, ms) { timers.set(++timerID, { fn, ms }); return timerID; },
    clearTimeout(id) { timers.delete(id); },
    async fetch(url, options) {
      assert.ok(url.startsWith('/api/'), 'only local backend requests');
      const path = url.slice(5), body = options.body && JSON.parse(options.body);
      calls.push({ path, body, options });
      if (body) assert.equal(options.headers['X-Arag-CSRF'], 'csrf');
      if (path === 'session') return response({ csrf: 'csrf', connected: true, tmdbConfigured: configured, directory: { name: 'Root', breadcrumbs: [{ id: '', name: 'Root' }], entries: [] } });
      if (path === 'movies') return response(catalog);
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
  get('entries').children[0].click();
  return { get, calls, timers, handlers, queue, response, settle, document, movie, item };
}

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
    assert.equal(get('entries').children[0].children[1].textContent, h.movie.title);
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
