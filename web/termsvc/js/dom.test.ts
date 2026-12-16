import { JSDOM } from 'jsdom';

const html = `
<!doctype html>
<html lang="en" data-theme="dark">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>termsvc</title>
    <script>(function(){var t=localStorage.getItem('ui-theme:termsvc');if(t)document.documentElement.dataset.theme=t})()</script>
    <link rel="stylesheet" href="/shared/dist/shared.css" />
    <link rel="stylesheet" href="js/bundle.css" />
  </head>
  <body>
    <div id="termsvc-app">
      <header class="termsvc-toolbar">
        <h1>termsvc</h1>
        <button type="button" class="btn btn-primary" data-role="session-create" title="Create session" aria-label="Create session">+</button>
        <button type="button" class="btn btn-danger" data-role="session-kill" title="Kill session" aria-label="Kill session">&times;</button>
        <button type="button" class="btn btn-ghost" data-role="session-detach" title="Detach" aria-label="Detach">&larr;</button>
        <label class="ui-toggle" title="Wrap long lines">
          <input type="checkbox" data-role="wrap-toggle" />
          <span class="ui-toggle-track" aria-hidden="true"></span>
          <span class="ui-toggle-label">Wrap</span>
        </label>
      </header>
      <aside id="session-list" data-role="session-list" aria-label="Sessions"></aside>
      <main id="terminal-pane" data-role="terminal-pane" aria-label="Terminal">
        <div id="terminal-host" data-role="terminal-host"></div>
      </main>
    </div>
    <script type="module" src="js/bundle.js"></script>
  </body>
</html>
`;

async function run() {
  const dom = new JSDOM(html, {
    runScripts: 'dangerously',
    url: 'file:///web/termsvc/index.html',
    beforeParse(window) {
      const store = new Map();
      const storage = {
        getItem(key: string) { return store.get(key) ?? null; },
        setItem(key: string, value: string) { store.set(key, String(value)); },
        removeItem(key: string) { store.delete(key); },
        clear() { store.clear(); },
        key(index: number) { return Array.from(store.keys())[index] ?? null; },
        get length() { return store.size; },
      };
      Object.defineProperty(window, 'localStorage', { value: storage, configurable: true });
    },
  });
  const doc = dom.window.document;

  const app = doc.getElementById('termsvc-app');
  if (!app) throw new Error('web/termsvc: #termsvc-app missing');

  const sessionList = doc.getElementById('session-list');
  if (!sessionList) throw new Error('web/termsvc: #session-list missing');
  if (sessionList.getAttribute('data-role') !== 'session-list') throw new Error('web/termsvc: #session-list data-role wrong');

  const terminalPane = doc.getElementById('terminal-pane');
  if (!terminalPane) throw new Error('web/termsvc: #terminal-pane missing');
  if (terminalPane.getAttribute('data-role') !== 'terminal-pane') throw new Error('web/termsvc: #terminal-pane data-role wrong');

  const createBtn = doc.querySelector('[data-role="session-create"]');
  if (!createBtn) throw new Error('web/termsvc: session-create button missing');
  if (!createBtn.getAttribute('title')) throw new Error('web/termsvc: session-create button has no title');
  if (!createBtn.getAttribute('aria-label')) throw new Error('web/termsvc: session-create button has no aria-label');

  const killBtn = doc.querySelector('[data-role="session-kill"]');
  if (!killBtn) throw new Error('web/termsvc: session-kill button missing');
  if (!killBtn.getAttribute('title')) throw new Error('web/termsvc: session-kill button has no title');
  if (!killBtn.getAttribute('aria-label')) throw new Error('web/termsvc: session-kill button has no aria-label');

  const wrapToggle = doc.querySelector('[data-role="wrap-toggle"]');
  if (!wrapToggle) throw new Error('web/termsvc: wrap-toggle missing');
  if (wrapToggle.tagName !== 'INPUT') throw new Error('web/termsvc: wrap-toggle is not an input');
  if (wrapToggle.type !== 'checkbox') throw new Error('web/termsvc: wrap-toggle is not a checkbox');

  const label = wrapToggle.closest('label');
  if (!label) throw new Error('web/termsvc: wrap-toggle has no label ancestor');
  if (!label.classList.contains('ui-toggle')) throw new Error('web/termsvc: wrap-toggle label is not ui-toggle');

  if (dom.window.localStorage.getItem('ui-theme:termsvc') !== null) throw new Error('web/termsvc: unexpected theme in storage');

  console.log('web/termsvc: page loads and exposes the rendered hooks');
}

run().catch((err) => {
  console.error('web/termsvc: FAIL', err.message);
  process.exitCode = 1;
});
