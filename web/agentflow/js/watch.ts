// watch.ts — looking over a worker's shoulder: a seat's terminal, or the output of a worker without one (U4).

import { openModal, openOutputModal, type ModalHandle } from '@shared';
import { seatTerminalURL, stageStreamURL } from './api.js';
import { SeatTerminalWorkspace, type SeatTerminalTab } from './seatsterminals.js';
import { createSeatTerminal } from './seatterminal.js';

class SeatWindow {
  private readonly workspace = new SeatTerminalWorkspace({ factory: createSeatTerminal, url: terminalAddress });
  private readonly modal: ModalHandle;

  constructor(seat: string) {
    this.modal = openModal(this.workspace.el, {
      panelClass: 'seat-terminal-lightbox', closeOnEscape: false, trapFocus: false, onClose: this.closed.bind(this),
    });
    this.modal.panel.setAttribute('aria-label', `Terminal of ${seat}`);
    this.workspace.setCloser(this.modal.close);
    this.workspace.open({ key: `local:${seat}`, node: 'local', callsign: seat, kind: 'managed', provider: '', terminal: true });
  }

  private closed(): void {
    this.workspace.setCloser(null);
    this.workspace.detach();
  }
}

function terminalAddress(tab: SeatTerminalTab): string {
  return seatTerminalURL(tab.callsign);
}

/** watchSeat opens a seat's terminal in a window over the page. */
export function watchSeat(seat: string): void {
  new SeatWindow(seat);
}

/** watchOutput shows what a worker without a terminal has produced so far, and goes on as more comes. */
export function watchOutput(stage: number, title: string): void {
  openOutputModal(new EventSource(stageStreamURL(stage)), title);
}
