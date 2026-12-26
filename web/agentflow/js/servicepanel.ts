// servicepanel.ts — the part of the "All settings" page about the service itself: hold it, restart it,
// clear old work folders away, and see whether the opencode program answers.

import { showToast } from '@shared';
import { api, type OpenCodeStatus, type RestartView, type ServiceHoldView } from './api.js';
import { counted, symbolButton } from './bits.js';
import { h, replace } from './dom.js';

export type ServiceCalls = Pick<typeof api, 'serviceHold' | 'holdService' | 'liftHold' | 'restartStatus' | 'restartService' | 'cancelRestart' | 'pruneStageHomes' | 'opencodeVersion'>;

export class ServicePanel {
  readonly host = h('section', { class: 'ui-card settings-group', attrs: { 'data-role': 'service' } });
  private readonly reason = h('input', { class: 'ui-modal-input', attrs: { placeholder: 'Why nothing should start', 'aria-label': 'Why nothing should start' } }) as HTMLInputElement;
  private readonly stopWork = h('input', { attrs: { type: 'checkbox', id: 'service-stop-work' } }) as HTMLInputElement;
  private hold: ServiceHoldView | null = null;
  private restart: RestartView | null = null;
  private opencode: OpenCodeStatus | null = null;

  constructor(private readonly calls: ServiceCalls = api) {}

  async load(): Promise<void> {
    try {
      this.hold = await this.calls.serviceHold({ quiet: true });
      this.restart = await this.calls.restartStatus({ quiet: true });
      this.opencode = await this.calls.opencodeVersion(false);
    } catch {
      return; // the service does not answer: what is shown stays
    }
    this.draw();
  }

  /** press does what a button of this panel says, and tells whether it was one of them. */
  async press(action: string): Promise<boolean> {
    switch (action) {
      case 'service-hold': await this.calls.holdService(this.reason.value.trim()); break;
      case 'service-lift': await this.calls.liftHold(); break;
      case 'service-restart': await this.calls.restartService(this.stopWork.checked); break;
      case 'service-stay': await this.calls.cancelRestart(); break;
      case 'service-clear': showToast(`${counted((await this.calls.pruneStageHomes()).pruned, 'work folder')} cleared away.`, 'success'); break;
      case 'service-opencode': this.opencode = await this.calls.opencodeVersion(true); this.draw(); return true;
      default: return false;
    }
    await this.load();
    return true;
  }

  private draw(): void {
    replace(this.host, h('h2', { text: 'The service' }), this.holdRow(), this.restartRow(),
      row('Old work folders', 'Clears them away now instead of when their days are over.', symbolButton('trash', 'Clear old work folders', 'service-clear', { word: 'Clear away' })),
      row('The opencode program', opencodeText(this.opencode), symbolButton('retry', 'Ask it again', 'service-opencode')));
  }

  /** holdRow is the hold of the owner. A restart holds the service too, but its own row says so. */
  private holdRow(): HTMLElement | null {
    if (this.restart?.plan?.held) return null;
    if (this.hold?.active) {
      const waiting = `${this.hold.reason ?? ''} Still finishing: ${counted(this.hold.open_stages, 'step')}.`;
      return row('The service is on hold', waiting.trim(), symbolButton('start', 'Lift the hold', 'service-lift', { word: 'Lift the hold' }));
    }
    return row('Hold everything', 'Every project pauses and nothing new starts until you lift the hold.', this.reason, symbolButton('pause', 'Hold everything', 'service-hold', { word: 'Hold' }));
  }

  private restartRow(): HTMLElement {
    if (this.restart?.state === 'draining') {
      return row('The service is about to restart', `It waits for ${counted(this.restart.open_stages, 'running step')} to end. Nothing new starts until it is back.`, symbolButton('remove', 'Do not restart', 'service-stay', { word: 'Do not restart' }));
    }
    const choice = h('label', { attrs: { for: 'service-stop-work' } }, this.stopWork, ' Stop running work');
    return row('Restart', 'Running work finishes first, unless you stop it.', choice, symbolButton('retry', 'Restart the service', 'service-restart', { word: 'Restart' }));
  }
}

function row(label: string, note: string, ...controls: HTMLElement[]): HTMLElement {
  return h('div', { class: 'setting' }, h('div', { class: 'setting-text' }, h('strong', { text: label }), h('p', { class: 'ui-tile-note', text: note })), h('div', { class: 'setting-value' }, ...controls));
}

function opencodeText(oc: OpenCodeStatus | null): string {
  if (!oc) return 'Not asked yet.';
  if (oc.status === 'ok') return `It answers, version ${oc.version ?? 'unknown'}.`;
  return `It does not answer. ${oc.error ?? ''}`.trim();
}
