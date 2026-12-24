// @ts-nocheck
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import ts from 'typescript';

// Exercise the actual row and retry functions without starting the application.
function client(responses) {
  const source = readFileSync(new URL('./main.ts', import.meta.url), 'utf8');
  const actions = source.slice(source.indexOf('function jobActions('), source.indexOf('async function onJobAction('));
  const rows = source.slice(source.indexOf('const historyRetried ='), source.indexOf('const jobsAdapter:'));
  const calls = [];
  class Element {
    children = [];
    listeners = {};
    className = '';
    textContent = '';
    disabled = false;
    append(...items) { this.children.push(...items); }
    appendChild(item) { this.children.push(item); return item; }
    setAttribute() {}
    querySelector(selector) { return this.children.find(child => '.' + child.className === selector); }
    remove() { this.removed = true; }
    addEventListener(event, callback) { this.listeners[event] = callback; }
  }
  const context = {
    document: { createElement: () => new Element() },
    fetch: async (url, options) => { calls.push({ url, options }); return responses.shift(); },
    encodeURIComponent,
  };
  const code = ts.transpileModule(actions + rows + '\nthis.api = { jobActions, decorateJobRow, retryHistory };', {
    compilerOptions: { target: ts.ScriptTarget.ES2022 },
  }).outputText;
  runInNewContext(code, context);
  return { ...context.api, Element, calls };
}

const job = (url) => ({ id: 'job /1', status: 'failed', url, output_file: 'Show/episode 1.mp4', history_retry: true, error: 'disk full' });

describe('history persistence retry', () => {
  for (const url of ['https://example.test/video', 'test://simulate/123']) {
    it(`presents the completed media and retries only history for ${url}`, async () => {
      const app = client([{ ok: true }]);
      const item = job(url);
      const row = new app.Element();
      app.decorateJobRow(row, item);
      const links = row.children.find(child => child.className === 'utuber-links');
      const history = row.children.find(child => child.className === 'utuber-history');
      assert.equal(links.children[1].href, '/downloads/Show%2Fepisode%201.mp4');
      assert.match(history.children[0].textContent, /Could not save history.*Show\/episode 1\.mp4/);
      assert.deepEqual(Array.from(app.jobActions(item)), ['remove']);
      await history.children[1].listeners.click();
      assert.equal(app.calls.length, 1);
      assert.equal(app.calls[0].url, '/jobs/history-retry?id=job%20%2F1');
      assert.equal(app.calls[0].options.method, 'POST');
      assert.match(history.children[0].textContent, /History saved/);
      const refreshed = new app.Element();
      app.decorateJobRow(refreshed, item);
      assert.equal(refreshed.children.find(child => child.className === 'utuber-history').children.length, 1);
    });
  }

  it('keeps retry available after a failed persistence response', async () => {
    const app = client([{ ok: false }, { ok: true }]);
    const item = job('test://simulate/123');
    const row = new app.Element();
    app.decorateJobRow(row, item);
    const history = row.children.find(child => child.className === 'utuber-history');
    const [message, button] = history.children;
    await app.retryHistory(item, button, message);
    assert.equal(button.disabled, false);
    assert.match(message.textContent, /Could not save history/);
    await app.retryHistory(item, button, message);
    assert.equal(app.calls.length, 2);
    assert.ok(app.calls.every(call => call.url === '/jobs/history-retry?id=job%20%2F1'));
    assert.match(message.textContent, /History saved/);
  });
});
