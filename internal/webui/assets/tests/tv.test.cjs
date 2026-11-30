'use strict';
const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(require('node:path').join(__dirname, '../app.js'), 'utf8');
const start = source.indexOf('  function tvCatalog(');
const end = source.indexOf('  async function enterTV', start);
const context = { listing: value => value };
vm.createContext(context);
vm.runInContext(source.slice(start, end), context);
test('TV catalog counts only present episodes and keeps unrecognized videos accessible', () => {
  const episodes = [{ id: 'one', watched: true }, { id: 'two', watched: false }];
  const value = context.tvCatalog({ shows: [{ id: 'show', name: 'Example', total: 99, seasons: [{ number: 1, episodes }] }], unrecognized: [{ id: 'unknown' }] });
  assert.equal(value.entries[0].total, 2);
  assert.equal(value.entries[0].progressWatched, 1);
  assert.equal(value.entries[0].watched, false);
  assert.equal(value.entries[1].id, 'unknown');
});
test('empty shows are not marked watched; invalid catalogs are rejected', () => {
  assert.equal(context.tvCatalog({ shows: [{ id: 's', name: 'Show', seasons: [] }], unrecognized: [] }).entries[0].watched, false);
  assert.throws(() => context.tvCatalog({ shows: [], unrecognized: null }), /invalid TV catalog/);
});
