// nodespage.ts — the Nodes page: the computers that run AF together, and which homes each of them uses (M8).
// A home is moved by dragging it to another node, or with its button.

import { confirmDialog, promptDialog, showToast } from '@shared';
import { api } from './api.js';
import { agoText, counted, pageHead, statusCard, symbolButton, type StatusKind } from './bits.js';
import { Dialog, dialogButtons } from './dialogs.js';
import { DRAG_EVENTS, h, replace } from './dom.js';
import { fieldRow, textInput } from './forms.js';
import { Page } from './page.js';
import { workApi, type NodeHome, type NodesView, type NodeView } from './workapi.js';

export class NodesPage extends Page {
  protected override readonly hears: string[] = ['click', 'input', ...DRAG_EVENTS];
  private view: NodesView = { on: false, lost: false, nodes: [], homes: [] };
  private dragged = '';

  protected async load(): Promise<unknown> {
    this.view = await workApi.nodes();
    return this.view;
  }

  protected draw(host: HTMLElement): void {
    const { kind, head, text } = nodesHeadline(this.view);
    const columns = h('div', { class: 'ui-columns homes' });
    for (const node of this.view.nodes) columns.appendChild(this.nodeCard(node));
    replace(host, pageHead('Nodes', symbolButton('add', 'Add another computer', 'add', { word: 'Add a node' }), symbolButton('signin', 'Join the nodes of another computer', 'join', { word: 'Join with a code' })),
      statusCard(kind, head, [text]), columns);
  }

  override handleEvent(ev: Event): void {
    if (DRAG_EVENTS.includes(ev.type)) this.drag(ev as DragEvent);
    else super.handleEvent(ev);
  }

  protected press(action: string, el: HTMLElement): void | Promise<void> {
    const node = el.getAttribute('data-node') ?? '';
    if (action === 'add') return addNode();
    if (action === 'join') return void new JoinDialog(this.refresh.bind(this));
    if (action === 'move') return this.offerNodes(el.getAttribute('data-home') ?? '');
    if (action === 'lead') return this.show(workApi.changeNode(node, { rank: highestRank(this.view.nodes) + 1 }));
    if (action === 'work') return this.show(workApi.changeNode(node, { draining: false }));
    if (action === 'drain') return this.drain(node);
    if (action === 'remove') return this.remove(node);
  }

  private nodeCard(node: NodeView): HTMLElement {
    const data = { node: node.name };
    const card = h('section', { class: 'ui-card home-card', attrs: { 'data-node-card': node.name } },
      h('div', { class: 'home-head' }, h('h3', { text: node.name }), h('small', { class: 'node-mark', text: nodeMark(node) })));
    const note = nodeNote(node);
    if (note) card.appendChild(h('p', { class: 'ui-tile-note', text: note }));
    for (const home of this.view.homes) if (home.node === node.name) card.appendChild(this.homeTile(home));
    if (!this.view.on) return card;
    card.appendChild(h('div', { class: 'button-row' },
      node.leads ? null : symbolButton('up', 'Let this node lead', 'lead', { data, disabled: node.silent }),
      node.draining ? symbolButton('start', 'Let it work again', 'work', { word: 'Work again', data, disabled: node.silent })
        : symbolButton('pause', 'Finish what runs and start nothing new', 'drain', { word: 'Drain', data, disabled: node.silent }),
      node.here ? null : symbolButton('trash', 'Remove this node', 'remove', { data })));
    return card;
  }

  private homeTile(home: NodeHome): HTMLElement {
    const move = this.view.nodes.length > 1 ? symbolButton('next', `Move ${home.title} to another node`, 'move', { data: { home: home.name } }) : null;
    return h('div', { class: 'ui-tile seat-tile', attrs: { 'data-home-tile': home.name, draggable: String(this.view.nodes.length > 1) } },
      h('span', {}, home.title, h('br', {}), h('small', { text: homeAt(home, this.view.nodes) })), move);
  }

  private offerNodes(home: string): void {
    const list = h('div', { class: 'choice-list' });
    for (const node of this.view.nodes) {
      if (node.name === this.homeNamed(home)?.node) continue;
      list.appendChild(symbolButton('next', `Move it to ${node.name}`, 'choose', { word: node.silent ? `${node.name}: does not answer` : node.name, disabled: node.silent, data: { node: node.name } }));
    }
    new Dialog(`Move ${this.homeNamed(home)?.title ?? home}`, h('div', {}, list, dialogButtons()), this.chosen.bind(this, home));
  }

  private chosen(home: string, _action: string, el: HTMLElement): void {
    this.askHow(home, el.getAttribute('data-node') ?? '');
  }

  /** askHow asks what to do with the work that still runs in the home. */
  private askHow(name: string, to: string): void {
    const home = this.homeNamed(name);
    if (!home || home.node === to) return;
    const silent = nodeNamed(this.view.nodes, home.holder)?.silent === true;
    const text = silent
      ? `${home.holder} does not answer. AF waits until it must have closed ${home.title}. If you take it now and ${home.holder} still runs, both use the account at once, and Freebuff may refuse it.`
      : 'Its running jobs can finish first, or stop now and be done again.';
    const other = silent ? symbolButton('warn', 'Do not wait', 'force', { word: 'Take it now' }) : symbolButton('stop', 'Stop its jobs', 'now', { word: 'Stop them now' });
    new Dialog(`Move ${home.title} to ${to}`, h('div', {}, h('p', { text }),
      dialogButtons(symbolButton('next', 'Wait, then move it', 'wait', { word: silent ? 'Wait' : 'Let them finish', primary: true }), other)), this.moveNow.bind(this, home, to));
  }

  private async moveNow(home: NodeHome, to: string, how: string): Promise<void> {
    await this.show(workApi.moveHome(home.name, to, { now: how === 'now', force: how === 'force' }));
    showToast(`${home.title} moves to ${to}. If it was never there, sign in there once.`);
  }

  private async drain(node: string): Promise<void> {
    if (!await confirmDialog('Its running jobs finish, and it starts nothing new until you let it.', { title: `Drain ${node}?`, confirmLabel: 'Drain' })) return;
    await this.show(workApi.changeNode(node, { draining: true }));
  }

  private async remove(node: string): Promise<void> {
    if (!await confirmDialog(`${node} goes on by itself, and no longer takes part here.`, { title: `Remove ${node}?`, confirmLabel: 'Remove' })) return;
    await this.show(workApi.removeNode(node));
    showToast(`${node} is removed.`);
  }

  private homeNamed(name: string): NodeHome | undefined {
    for (const home of this.view.homes) if (home.name === name) return home;
    return undefined;
  }

  private drag(ev: DragEvent): void {
    const target = ev.target as HTMLElement;
    if (ev.type === 'dragstart') {
      this.dragged = target.closest('[data-home-tile]')?.getAttribute('data-home-tile') ?? '';
      ev.dataTransfer?.setData('text/plain', this.dragged);
      return;
    }
    const to = target.closest('[data-node-card]')?.getAttribute('data-node-card');
    if (!this.dragged || !to) return;
    ev.preventDefault();
    if (ev.type !== 'drop') return;
    this.askHow(this.dragged, to);
    this.dragged = '';
  }

  /** show draws what a change came back with. */
  private async show(change: Promise<NodesView>): Promise<void> {
    this.view = await change;
    this.redraw();
  }
}

function nodeNamed(nodes: NodeView[], name: string): NodeView | undefined {
  for (const node of nodes) if (node.name === name) return node;
  return undefined;
}

function highestRank(nodes: NodeView[]): number {
  let highest = 0;
  for (const node of nodes) highest = Math.max(highest, node.rank);
  return highest;
}

function nodeMark(node: NodeView): string {
  const marks: string[] = [];
  if (node.here) marks.push('this one');
  if (node.leads) marks.push('leads');
  return marks.join(', ');
}

/** nodeNote is how a node stands: what is wrong with it, or how busy it is. */
function nodeNote(node: NodeView): string {
  if (node.issue) return node.issue;
  if (node.silent) return `Last heard ${agoText(node.heard)}.`;
  const host = hostText(node);
  if (!node.draining) return host;
  return host ? `Starts nothing new. ${host}` : 'Starts nothing new.';
}

export function hostText(node: NodeView): string {
  const host = node.host;
  if (!host) return '';
  const parts: string[] = [];
  if (typeof host.executing_stages === 'number') parts.push(counted(host.executing_stages, 'job'));
  if (typeof host.load_1m === 'number' && host.cores > 0) parts.push(`${Math.round((host.load_1m / host.cores) * 100)}% busy`);
  if (host.memory_free_bytes && host.memory_total_bytes) parts.push(`${gigabytes(host.memory_free_bytes)} of ${gigabytes(host.memory_total_bytes)} GB memory free`);
  return parts.join(', ');
}

function gigabytes(bytes: number): number {
  return Math.round(bytes / 2 ** 30);
}

/** homeAt says whether a home is used where it belongs, and otherwise what it waits for. */
export function homeAt(home: NodeHome, nodes: NodeView[]): string {
  if (!home.moving) return 'In use here';
  if (home.holder === '' || home.holder === home.node) return 'Opens in a moment';
  if (nodeNamed(nodes, home.holder)?.silent) return `${home.holder} does not answer and may still use it`;
  return `Comes from ${home.holder} when its last jobs are done`;
}

/** nodesHeadline says how the nodes stand and whether the owner has something to do. */
export function nodesHeadline(view: NodesView): { kind: StatusKind; head: string; text: string } {
  if (!view.on) return { kind: 'fine', head: 'AF runs on this computer only.', text: 'Add another one to share your accounts and the work.' };
  for (const node of view.nodes) if (node.issue && !node.silent) return { kind: 'needs', head: node.here ? 'This node cannot keep up with the others.' : `${node.name} cannot join.`, text: node.issue };
  if (view.lost) return { kind: 'needs', head: 'This node has lost the others.', text: 'It has closed its homes, because another node may be using them by now. They open again when it reaches the others.' };
  for (const node of view.nodes) if (node.silent) return { kind: 'waits', head: `${node.name} does not answer.`, text: 'The others go on. Its homes can be moved here if it stays away.' };
  let leader = '';
  for (const node of view.nodes) if (node.leads) leader = node.name;
  return { kind: 'fine', head: `${counted(view.nodes.length, 'node')} work together. ${leader} leads.`, text: 'Nothing needs you.' };
}

/** nameIn is what a node is called at first, by its address. */
export function nameIn(address: string): string {
  return new URL(address).hostname.replace(/^agentflow\./, '').split('.')[0];
}

/** addNode gets a code from this node, to be typed in on the other one. */
async function addNode(): Promise<void> {
  const name = await promptDialog('What is the other computer called?', { title: 'Add a node', confirmLabel: 'Get a code' });
  if (!name) return;
  await workApi.useNodes();
  const { code } = await api.invitePeer(name.trim());
  new Dialog(`Add ${name}`, h('div', {},
    h('p', { text: `Start AF on ${name}, open its Nodes page and press "Join with a code". Then type in:` }),
    h('p', {}, 'Address: ', h('code', { text: window.location.origin })), h('p', {}, 'Code: ', h('code', { text: code })), dialogButtons()));
}

/** isPrivate says whether what two nodes tell each other cannot be read on the way. */
export function isPrivate(...addresses: string[]): boolean {
  for (const address of addresses) {
    if (!address.startsWith('https://')) return false;
  }
  return true;
}

function joinInTheOpen(): Promise<boolean> {
  return confirmDialog('One of the two addresses does not start with https. The keys of your providers would cross the network readable for others on it.',
    { title: 'Join without encryption?', confirmLabel: 'Join anyway', cancelLabel: 'Do not join' });
}

/** JoinDialog asks for the address and the code that another node gave out. */
class JoinDialog {
  private readonly address = textInput('address', '', { placeholder: 'https://…' });
  private readonly code = textInput('code', '');

  constructor(private readonly joined: () => Promise<void>) {
    new Dialog('Join with a code', h('div', {},
      h('p', { text: 'This computer takes over the settings of the others. Providers that only it has are added for all.' }), fieldRow('Address of the other node', this.address).el, fieldRow('Its code', this.code).el,
      dialogButtons(symbolButton('approve', 'Join', 'join', { word: 'Join', primary: true }))), this.join.bind(this));
  }

  private async join(): Promise<void> {
    const address = this.address.value.trim();
    if (!isPrivate(address, window.location.origin) && !(await joinInTheOpen())) return;
    await workApi.useNodes();
    await api.acceptPeer({ a_url: address, code: this.code.value.trim(), name: nameIn(address), b_url: window.location.origin });
    showToast('This node has joined. The settings and providers of the others now count here too.', 'success');
    await this.joined();
  }
}
