// watch.ts — looking over a worker's shoulder: a seat's terminal, or the output of a worker without one (U4).

import { openModal, openOutputModal, type ModalHandle } from '@shared';
import { peerSeatTerminalURL, seatTerminalURL, stageStreamURL } from './api.js';
import { SeatTerminalWorkspace, type SeatTerminalTab } from './seatsterminals.js';
import { createSeatTerminal } from './seatterminal.js';

const HERE = 'local';

class SeatWindow {
  private readonly workspace = new SeatTerminalWorkspace({ factory: createSeatTerminal, url: terminalAddress });
  private readonly modal: ModalHandle;

  constructor(seat: string, node: string) {
    this.modal = openModal(this.workspace.el, {
      panelClass: 'seat-terminal-lightbox', closeOnEscape: false, trapFocus: false, onClose: this.closed.bind(this),
    });
    this.modal.panel.setAttribute('aria-label', `Terminal of ${seat}`);
    this.workspace.setCloser(this.modal.close);
    this.workspace.open({ key: `${node}:${seat}`, node, callsign: seat, kind: 'managed', provider: '', terminal: true });
  }

  private closed(): void {
    this.workspace.setCloser(null);
    this.workspace.detach();
  }
}

function terminalAddress(tab: SeatTerminalTab): string {
  return tab.node === HERE ? seatTerminalURL(tab.callsign) : peerSeatTerminalURL(tab.node, tab.callsign);
}

/** watchSeat opens the terminal of a seat, here or on another node, in a window over the page. */
export function watchSeat(seat: string, node = ''): void {
  new SeatWindow(seat, node || HERE);
}

/** openWorker opens what a button of a worker points at: its terminal, or its output when it has none. */
export function openWorker(el: HTMLElement): void {
  const seat = el.getAttribute('data-seat') ?? '';
  if (el.getAttribute('data-do') === 'watch') {
    watchSeat(seat, el.getAttribute('data-peer') ?? '');
    return;
  }
  const task = el.getAttribute('data-task');
  watchOutput(Number(el.getAttribute('data-stage')), task ? `${task}: ${seat}` : seat);
}

/** watchOutput shows what a worker without a terminal has produced so far, and goes on as more comes. */
export function watchOutput(stage: number, title: string): void {
  openOutputModal(new EventSource(stageStreamURL(stage)), title);
}
