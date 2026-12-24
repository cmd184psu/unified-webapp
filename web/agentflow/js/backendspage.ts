// backendspage.ts — the Backends page: which models do which job, first choice first, and whether they can
// work now (R2, U1, U7). A job is given to models and to the seat pool, never to a single seat or key.

import { mountBackends } from './backends.js';
import { pageHead, statusCard } from './bits.js';
import { h, replace } from './dom.js';
import { Page } from './page.js';
import { canWork, RoleList, rolesHeadline, sourceName, sourceNote } from './rolelist.js';
import { workApi, type RoleSource, type RolesView } from './workapi.js';

export class BackendsPage extends Page {
  private view: RolesView = { roles: [], models: [] };
  private readonly jobs = new RoleList('', this.changed.bind(this));
  private readonly top = h('div', {});
  private readonly providers = h('div', {});
  private readonly settings = h('details', { class: 'all-providers' }, h('summary', { text: 'All providers and their settings' }), this.providers);
  private closeProviders: (() => void) | null = null;

  mount(host: HTMLElement): void {
    super.mount(host);
    this.settings.addEventListener('toggle', this);
  }

  dispose(): void {
    this.closeProviders?.();
    super.dispose();
  }

  handleEvent(ev: Event): void {
    if (ev.type === 'toggle') this.showProviders();
    else super.handleEvent(ev);
  }

  /** showProviders loads the provider settings the first time they are opened. */
  private showProviders(): void {
    if (!this.closeProviders) this.closeProviders = mountBackends(this.providers);
  }

  protected async load(): Promise<unknown> {
    this.view = await workApi.roles();
    return this.view;
  }

  private changed(view: RolesView): void {
    this.view = view;
    this.redraw();
  }

  protected draw(host: HTMLElement): void {
    const { kind, head, text } = rolesHeadline(this.view);
    this.jobs.show(this.view);
    const models = h('ul', { class: 'ui-queue-list' });
    for (const source of this.view.models) models.appendChild(modelRow(source));
    replace(this.top, pageHead('Backends'), statusCard(kind, head, [text]),
      h('h2', { class: 'section-title' }, 'Who does what ', h('small', { text: '(first choice first)' })), this.jobs.host,
      h('h2', { class: 'section-title', text: 'Where the models come from' }), models);
    if (this.settings.parentNode !== host) replace(host, this.top, this.settings);
  }

  /** The jobs hear their own buttons. */
  protected press(): void {}
}

function modelRow(source: RoleSource): HTMLElement {
  const state = canWork(source) ? ['success', 'Ready'] : ['suspended', 'Waits'];
  return h('li', { class: 'ui-queue-row model-row' },
    h('span', { class: 'ui-queue-name' }, h('b', { text: sourceName(source) }), h('small', { text: source.pool ? sourceNote(source) : source.backends.join(', ') })),
    h('span', { class: `ui-queue-badge ui-queue-badge-${state[0]}`, text: state[1] }));
}
