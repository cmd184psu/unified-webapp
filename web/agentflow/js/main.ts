// main.ts — starts AgentFlow's pages.

import { startEvents } from './events.js';
import { Shell } from './shell.js';

const nav = document.querySelector<HTMLElement>('#nav .nav-right');
const menu = document.getElementById('hamburger-trigger');
const view = document.getElementById('panel-view');
if (nav && menu && view) {
  startEvents();
  new Shell(nav, menu, view).start();
}
