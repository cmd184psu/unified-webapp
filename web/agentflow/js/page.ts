// page.ts — what every AgentFlow page shares. A page loads its data and draws it. Anything it draws with a
// data-do attribute calls press() with that word when it is pressed. A field with a data-keep attribute
// keeps what was typed in it when the page is drawn again.

import { subscribe, type AgentflowEvent } from './events.js';
import { tickAges } from './bits.js';

/** How long the page waits before it asks again without having been told of a change. */
export const refreshEvery = { ms: 10_000 };

export abstract class Page {
  protected host: HTMLElement | null = null;
  private typed = new Map<string, string>();
  private busy = false;
  private again = false;
  private drawn = '';
  private refreshTimer: ReturnType<typeof setInterval> | undefined;
  private ageTimer: ReturnType<typeof setInterval> | undefined;
  private unsubscribe: (() => void) | null = null;

  /** load fetches what the page shows and returns it; the page is drawn again only when it changed. */
  protected abstract load(): Promise<unknown>;
  protected abstract draw(host: HTMLElement): void;
  protected abstract press(action: string, el: HTMLElement): void | Promise<void>;

  /** concerns says whether an event from the server is about this page. */
  protected concerns(_ev: AgentflowEvent): boolean {
    return true;
  }

  mount(host: HTMLElement): void {
    this.host = host;
    host.addEventListener('click', this);
    host.addEventListener('input', this);
    this.unsubscribe = subscribe(this.onServerEvent.bind(this));
    this.refreshTimer = setInterval(refreshPage, refreshEvery.ms, this);
    this.ageTimer = setInterval(tickAges, 1000, host);
    void this.refresh();
  }

  dispose(): void {
    clearInterval(this.refreshTimer);
    clearInterval(this.ageTimer);
    this.unsubscribe?.();
    this.host?.removeEventListener('click', this);
    this.host?.removeEventListener('input', this);
    this.host = null;
  }

  /** handleEvent is where the browser delivers clicks and typing. */
  handleEvent(ev: Event): void {
    const target = ev.target as HTMLElement;
    if (ev.type === 'input') {
      this.remember(target);
      return;
    }
    const el = actionElement(target);
    if (el && !el.hasAttribute('disabled')) void this.press(el.getAttribute('data-do') ?? '', el);
  }

  private onServerEvent(ev: AgentflowEvent): void {
    if (this.concerns(ev)) void this.refresh();
  }

  /** refresh loads and draws. Calls while it is loading become one more load after it. */
  async refresh(): Promise<void> {
    if (this.busy) {
      this.again = true;
      return;
    }
    this.busy = true;
    try {
      do {
        this.again = false;
        const now = JSON.stringify(await this.load());
        if (now !== this.drawn) {
          this.drawn = now;
          this.redraw();
        }
      } while (this.again && this.host);
    } catch {
      // The request has shown its own message; the page keeps what it shows and asks again later.
    } finally {
      this.busy = false;
    }
  }

  /** redraw draws what is loaded, and puts the cursor back in the field it was in. */
  protected redraw(): void {
    if (!this.host) return;
    const active = document.activeElement?.getAttribute('data-keep') ?? '';
    this.draw(this.host);
    if (active) fieldNamed(this.host, active)?.focus();
  }

  private remember(el: HTMLElement): void {
    const key = el.getAttribute('data-keep');
    if (key) this.typed.set(key, (el as HTMLInputElement).value);
  }

  /** typedIn is what the owner typed in a field so far. */
  protected typedIn(key: string): string {
    return this.typed.get(key) ?? '';
  }

  protected forget(key: string): void {
    this.typed.delete(key);
  }
}

function refreshPage(page: Page): void {
  void page.refresh();
}

/** actionElement is the pressed element or the nearest one around it that carries data-do. */
export function actionElement(from: HTMLElement | null): HTMLElement | null {
  let el = from;
  while (el && !(el.hasAttribute && el.hasAttribute('data-do'))) el = el.parentNode as HTMLElement | null;
  return el;
}

function fieldNamed(host: HTMLElement, key: string): HTMLElement | null {
  return host.querySelector(`[data-keep="${key}"]`);
}
