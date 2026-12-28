// providersignin.ts — signing a Grok or Codex account in on one computer. AF starts the program's own sign-in there and
// gives the page to open; the owner signs in, and AF notices by itself.

import { copyText, openModal, showToast, type ModalHandle } from '@shared';
import { symbolButton } from './bits.js';
import { h } from './dom.js';
import { actionElement } from './page.js';
import { workApi, type ProviderLogin, type ProviderProgram } from './workapi.js';

const askEveryMS = 2000;

export class ProviderSignIn {
  private readonly note = h('p', { class: 'ui-tile-note', text: 'Getting the sign-in page…' });
  private readonly code = h('p', { attrs: { 'data-role': 'code', hidden: '' } });
  private modal: ModalHandle | null = null;
  private timer: ReturnType<typeof setInterval> | undefined;
  private url = '';
  private over = false;

  constructor(private readonly program: ProviderProgram, private readonly home: string, private readonly node: string, private readonly done: () => void) {}

  async start(): Promise<void> {
    const body = h('div', {}, h('p', { text: 'AF notices by itself when you are done.' }), this.code, this.note, h('div', { class: 'ui-modal-actions' },
      symbolButton('remove', 'Cancel', 'close'), symbolButton('copy', 'Copy the address', 'copy'), symbolButton('external', 'Open the sign-in page', 'open', { word: 'Open sign-in page', primary: true })));
    body.addEventListener('click', this);
    this.modal = openModal(body, { title: `Sign in on ${this.node}`, panelClass: 'af-dialog', onClose: this.stop.bind(this) });
    await this.ask(false);
    if (!this.over) this.timer = setInterval(askAgain, askEveryMS, this);
  }

  handleEvent(ev: Event): void {
    const action = actionElement(ev.target as HTMLElement)?.getAttribute('data-do');
    if (action === 'close') this.modal?.close();
    else if (action === 'open' && this.url) window.open(this.url, '_blank', 'noopener');
    else if (action === 'copy' && this.url) void this.copy();
  }

  private async copy(): Promise<void> {
    showToast((await copyText(this.url)) ? 'Address copied.' : 'The address could not be copied.');
  }

  private stop(): void {
    this.over = true;
    clearInterval(this.timer);
  }

  /** ask starts the sign-in, or finds out how it stands. */
  async ask(poll: boolean): Promise<void> {
    try {
      this.show(await (poll ? workApi.providerPoll(this.program, this.home, this.node) : workApi.providerStart(this.program, this.home, this.node)));
    } catch (err) {
      this.note.textContent = err instanceof Error ? err.message : String(err);
    }
  }

  private show(now: ProviderLogin): void {
    if (this.over) return;
    if (now.url) this.url = now.url;
    if (now.code) {
      this.code.textContent = `Enter this code there: ${now.code}`;
      this.code.removeAttribute('hidden');
    }
    this.note.textContent = providerSignInNote(now, this.node);
    if (now.state !== 'signed_in') {
      if (now.state === 'failed') this.stop();
      return;
    }
    this.modal?.close();
    showToast(`Signed in as ${now.email ?? 'the account'} on ${this.node}.`);
    this.done();
  }
}

/** providerSignInNote says how a sign-in stands that has not succeeded. */
export function providerSignInNote(now: ProviderLogin, node: string): string {
  if (now.state === 'not_answering') return `${node} does not answer. AF keeps asking.`;
  if (now.state === 'failed') return `The sign-in failed: ${now.reason || 'no reason was given'}. Close this and try again.`;
  return 'Waiting for you to sign in…';
}

function askAgain(dialog: ProviderSignIn): void {
  void dialog.ask(true);
}
