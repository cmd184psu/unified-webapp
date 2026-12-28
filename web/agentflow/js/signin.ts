// signin.ts — signing a home in. AF opens the program's own sign-in and gives the page to open; the owner
// signs in there, and AF notices by itself.

import { copyText, openModal, showToast, type ModalHandle } from '@shared';
import { symbolButton } from './bits.js';
import { h } from './dom.js';
import { actionElement } from './page.js';
import { workApi, type Home, type SignIn } from './workapi.js';

const askEveryMS = 2000;

export class SignInDialog {
  private readonly note = h('p', { class: 'ui-tile-note', text: 'Getting the sign-in page…' });
  private modal: ModalHandle | null = null;
  private timer: ReturnType<typeof setInterval> | undefined;
  private url = '';

  constructor(private readonly home: Home, private readonly done: () => void) {}

  async start(): Promise<void> {
    const who = this.home.account ? h('p', {}, 'Use ', h('b', { text: this.home.account }), '. AF notices by itself when you are done.') : h('p', { text: 'AF notices by itself when you are done.' });
    const body = h('div', {}, who, this.note, h('div', { class: 'ui-modal-actions' },
      symbolButton('remove', 'Cancel', 'close'), symbolButton('copy', 'Copy the address', 'copy'), symbolButton('external', 'Open the sign-in page', 'open', { word: 'Open sign-in page', primary: true })));
    body.addEventListener('click', this);
    this.modal = openModal(body, { title: `Sign in ${this.home.title}`, panelClass: 'af-dialog', onClose: this.stop.bind(this) });
    await this.ask(false);
    this.timer = setInterval(askAgain, askEveryMS, this);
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
    clearInterval(this.timer);
  }

  /** ask starts the sign-in, or finds out how it stands. */
  async ask(poll: boolean): Promise<void> {
    try {
      this.show(await workApi.signIn(this.home.seats[0].callsign, poll, this.home.seats[0].peer ? this.home.node : undefined));
    } catch (err) {
      this.note.textContent = err instanceof Error ? err.message : String(err);
    }
  }

  private show(now: SignIn): void {
    if (now.url) this.url = now.url;
    if (now.state === 'signed_in') {
      this.modal?.close();
      showToast(`${this.home.title} is signed in.`);
      this.done();
      return;
    }
    this.note.textContent = signInNote(now, this.home.account);
    if (now.state === 'waiting') return;
    this.stop();
    this.done();
  }
}

/** signInNote says how a sign-in stands that has not succeeded. */
export function signInNote(now: SignIn, account: string): string {
  if (now.state === 'waiting') return 'Waiting for you to sign in…';
  if (now.state !== 'in_use') return 'The sign-in ended without an account. Close this and try again.';
  const right = account && account !== now.email ? account : 'another account';
  return `${now.email} is already used on ${now.node}. One account on two computers can get it closed, so the seats here stay closed. Close this, and sign in again as ${right}.`;
}

function askAgain(dialog: SignInDialog): void {
  void dialog.ask(true);
}
