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
      if (path === 'session') data = { csrf: 'token', connected: true, directory: folder };
      else if (path === 'movies/scan') data = catalog = { ...catalog, scanning: true, entries: [item] };
      else if (path === 'movies') data = catalog;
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
  get('filter').value = 'Actual';
  get('entries').children[0].focus();
  const poll = [...timers.values()].find((timer) => timer.ms === 1000);
  assert.ok(poll);
  await poll.fn();
  assert.equal(get('filter').value, 'Actual');
  assert.equal(document.activeElement.dataset.id, 'movie');
  get('entries').children[0].click();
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
  assert.equal(get('parent').hidden, false);
  get('parent').click(); await settle();
  assert.equal(calls.at(-1), 'browse');
});
