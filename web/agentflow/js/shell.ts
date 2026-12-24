// shell.ts — the frame around every page: the three page buttons with their marks, the menu, the save mark
// and the page that the address names.

import { HamburgerMenu, ThemeManager, confirmDialog, showToast, type MenuItem } from '@shared';
import { api, type ServiceHoldView } from './api.js';
import { mountSaveMark } from './autosave.js';
import { BackendsPage } from './backendspage.js';
import { BuildPage } from './buildpage.js';
import { h, replace } from './dom.js';
import { startPoll, subscribe } from './events.js';
import { SeatsPage } from './homespage.js';
import { icon, type IconName } from './icons.js';
import { actionElement, type Page } from './page.js';
import { ProjectsPage } from './projectspage.js';
import { mountProjectTab } from './projecttab.js';
import { RequirementsPage } from './requirementspage.js';
import { mountReviewsPage } from './reviewpage.js';
import { go, parseRoute, routeTo, type PageName, type Route } from './route.js';
import { SettingsView, defaultSettingsDeps } from './settings.js';
import { mountStats } from './stats.js';
import { workApi, type Need } from './workapi.js';

const PAGE_BUTTONS: Array<[PageName, IconName, string]> = [['projects', 'board', 'Projects'], ['seats', 'terminal', 'Seats'], ['backends', 'server', 'Backends']];
/** Which page button stands for a page that has none of its own. */
const BUTTON_OF: Partial<Record<PageName, PageName>> = { requirements: 'projects', build: 'projects', tasks: 'projects' };

function openPage(page: Page, host: HTMLElement): () => void {
  page.mount(host);
  return page.dispose.bind(page);
}

/** mountPage shows the page an address names and returns what takes it down again. */
function mountPage(route: Route, host: HTMLElement): void | (() => void) {
  switch (route.page) {
    case 'projects': return openPage(new ProjectsPage(), host);
    case 'requirements': return openPage(new RequirementsPage(route.project, route.effort), host);
    case 'build': return openPage(new BuildPage(route.project, route.effort), host);
    case 'seats': return openPage(new SeatsPage(), host);
    case 'backends': return openPage(new BackendsPage(), host);
    case 'settings': return mountSettings(host);
    case 'stats': return mountStats(host);
    case 'reviews': return mountReviewsPage(host);
    case 'tasks': return mountProjectTab(host, route.project);
  }
}

function mountSettings(host: HTMLElement): () => void {
  const list = h('div', {});
  const search = h('input', { class: 'ui-modal-input settings-search', attrs: { type: 'search', placeholder: 'Find a setting', 'aria-label': 'Find a setting' } }) as HTMLInputElement;
  search.addEventListener('input', filterSettings.bind(null, search, list));
  replace(host, h('div', { class: 'page-head' }, h('h1', { text: 'All settings' })), search, list);
  return new SettingsView(list, defaultSettingsDeps()).mount();
}

/** filterSettings leaves the settings whose name or explanation holds the words that were typed. */
function filterSettings(search: HTMLInputElement, list: HTMLElement): void {
  const words = search.value.trim().toLowerCase();
  for (const row of list.querySelectorAll<HTMLElement>('.wizard-field')) {
    row.hidden = words !== '' && !(row.textContent ?? '').toLowerCase().includes(words);
  }
}

export class Shell {
  private readonly pages = h('div', { class: 'page-buttons' });
  private readonly holdMark = h('span', { class: 'nav-hold', attrs: { role: 'status', hidden: true } });
  private dispose: (() => void) | undefined;
  private needs: Need[] = [];
  private page: PageName = 'projects';

  constructor(private readonly nav: HTMLElement, private readonly menuButton: HTMLElement, private readonly view: HTMLElement) {}

  start(): void {
    const themes = new ThemeManager({ module: 'agentflow', default: 'dark' });
    themes.apply();
    const saveMark = h('span', { class: 'autosave-holder' });
    this.nav.prepend(this.holdMark, saveMark, this.pages);
    mountSaveMark(saveMark);
    this.pages.addEventListener('click', this);
    new HamburgerMenu({ title: 'AgentFlow', items: this.menuItems(), themePicker: true, themes, side: 'right', mountTrigger: this.menuButton });
    window.addEventListener('hashchange', this);
    subscribe(this.refresh.bind(this));
    startPoll(always, this.refresh.bind(this));
    this.show();
    void this.refresh();
  }

  handleEvent(ev: Event): void {
    if (ev.type === 'hashchange') this.show();
    else go((actionElement(ev.target as HTMLElement)?.getAttribute('data-do') ?? 'projects') as PageName);
  }

  /** show takes down the page that is open and opens the one the address names. */
  private show(): void {
    this.dispose?.();
    const route = parseRoute(window.location.hash);
    this.page = route.page;
    const host = h('div', { class: 'page' });
    replace(this.view, host);
    this.dispose = mountPage(route, host) ?? undefined;
    this.drawButtons();
  }

  private drawButtons(): void {
    const current = BUTTON_OF[this.page] ?? this.page;
    replace(this.pages);
    for (const [page, symbol, word] of PAGE_BUTTONS) {
      const mark = this.marked(page) ? h('span', { class: 'need-mark', attrs: { title: 'Something here needs you' } }) : null;
      this.pages.appendChild(h('button', { class: 'ui-modal-btn ui-symbol-btn', attrs: { type: 'button', 'data-do': page, 'aria-current': page === current ? 'page' : undefined } }, icon(symbol), word, mark));
    }
  }

  /** marked says whether something on a page needs the owner. */
  private marked(page: PageName): boolean {
    for (const need of this.needs) {
      if (page === 'seats' ? need.kind === 'seat' : page === 'backends' ? need.kind === 'backend' : true) return true;
    }
    return false;
  }

  private async refresh(): Promise<void> {
    try {
      const [board, hold] = await Promise.all([workApi.work(), api.serviceHold({ quiet: true })]);
      this.needs = board.needs;
      this.showHold(hold);
    } catch {
      return; // the server is away for a moment; the next round asks again
    }
    document.title = this.needs.length > 0 ? `(${this.needs.length}) AgentFlow` : 'AgentFlow';
    this.drawButtons();
  }

  private showHold(hold: ServiceHoldView): void {
    this.holdMark.textContent = hold.active ? `On hold: ${hold.reason ?? ''}` : '';
    this.holdMark.hidden = !hold.active;
  }

  private menuItems(): MenuItem[] {
    return [
      { section: 'Service' },
      { id: 'hold', label: 'Hold everything', icon: 'pause', onSelect: holdService },
      { id: 'restart', label: 'Restart', icon: 'refresh', onSelect: restartService },
      { section: 'More' },
      { id: 'settings', label: 'All settings', href: routeTo('settings') },
      { id: 'stats', label: 'Numbers', href: routeTo('stats') },
      { id: 'reviews', label: 'Reviews', href: routeTo('reviews') },
      { id: 'tasks', label: 'Tasks and history', href: routeTo('tasks') },
    ];
  }
}

function always(): boolean {
  return true;
}

/** holdService holds the whole service, or lifts the hold that is on. */
async function holdService(): Promise<void> {
  const hold = await api.serviceHold();
  if (hold.active) {
    if (!(await confirmDialog(`The service is on hold: ${hold.reason ?? ''}`, { title: 'Lift the hold?', confirmLabel: 'Lift it' }))) return;
    await api.liftHold();
    showToast('Work goes on.', 'success');
    return;
  }
  if (!(await confirmDialog('Every project pauses and nothing new starts until you lift the hold.', { title: 'Hold everything?', confirmLabel: 'Hold' }))) return;
  await api.holdService('held from the menu');
  showToast('Nothing new starts.', 'success');
}

async function restartService(): Promise<void> {
  if (!(await confirmDialog('Running work finishes first. Nothing new starts until the service is back.', { title: 'Restart the service?', confirmLabel: 'Restart' }))) return;
  await api.restartService(false);
  showToast('The service restarts when the running work ends.', 'success');
}
