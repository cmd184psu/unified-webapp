// peerspanel.ts — other computers that run AF (AF-24): pairing with one, and moving a project or a build
// to it. It is the last part of the "All settings" page.

import { api, type PeersView } from './api.js';
import { h, replace } from './dom.js';
import { badge, button, selectInput, textInput } from './forms.js';

export type PeerCalls = Pick<typeof api, 'peers' | 'invitePeer' | 'acceptPeer' | 'revokePeer' | 'moveWork'>;

export class PeersPanel {
  readonly host = h('div', { class: 'wizard-list', attrs: { 'data-role': 'peers' } });

  constructor(private readonly deps: PeerCalls = api) {}

  private moveForm(peer: string): HTMLElement {
    const project = textInput('transfer_project', '', { placeholder: 'Project slug' });
    const direction = selectInput('transfer_direction', [['send', `Move to ${peer}`], ['pull', `Move from ${peer} to this node`]], 'send');
    const effort = textInput('transfer_effort', '', { placeholder: 'Effort ID (blank for project)' });
    const status = h('span', { attrs: { role: 'status' } });
    const recovery = h('div');
    let approved = '', id = '', busy = false;
    const action = button('Check move', () => { void submit(); }, { field: 'peer-transfer' });
    const submit = async (keep?: number): Promise<void> => {
      const move = this.deps.moveWork;
      if (busy || !move) return;
      const slug = project.value.trim(), num = effort.value.trim();
      if (!slug || (num && (!/^\d+$/.test(num) || !Number.isSafeInteger(Number(num)) || Number(num) < 1))) {
        status.textContent = 'Enter a project and an optional positive effort ID.';
        return;
      }
      const pull = direction.value === 'pull';
      const target = pull ? 'this node' : peer;
      const scope = JSON.stringify([slug, num, pull]);
      const preview = approved !== scope;
      if (preview) {
        id = Array.from(crypto.getRandomValues(new Uint8Array(16)), v => v.toString(16).padStart(2, '0')).join('');
      }
      busy = true;
      action.setAttribute('disabled','');
      try {
        const result = await move(peer, { project: slug, effort: keep ?? (num ? Number(num) : undefined),
          request_id: id, preview, pull, keep_local: keep ? true : undefined });
        if (Array.isArray(result)) {
          status.textContent = result.map(r => `Effort ${r.effort}: ${r.blocker || r.status}`).join(' · ') || 'Future placement recorded.';
          action.textContent = 'Refresh move';
          replace(recovery, ...result.filter(r => r.status === 'draining' && r.effort)
            .map(r => button(`Keep effort ${r.effort} at its source`, () => { void submit(r.effort); })));
        } else if (result.compatible) {
          approved = scope;
          action.textContent = 'Confirm move';
          status.textContent = num ? `Move effort ${num} to ${target}.` : `Move open and future efforts to ${target}.`;
        }
      } catch (error) {
        status.textContent = error instanceof Error ? error.message : 'Move unavailable';
      } finally {
        busy = false;
        action.removeAttribute('disabled');
      }
    };
    for (const input of [project, effort, direction]) input.addEventListener('input', () => {
      approved = '';
      action.textContent = 'Check move';
      status.textContent = '';
      replace(recovery);
    });
    return h('div', { class: 'inline-row' }, direction, project, effort, action, status, recovery);
  }

  async load(): Promise<void> {
    const d = this.deps;
    if (!d.peers) return;
    let view: PeersView;
    try {
      view = await d.peers({ quiet: true });
    } catch {
      return;
    }
    const reload = (): void => { void this.load(); };
    const rows = view.peers.map((p) => h('div', { class: 'inline-row', attrs: { 'data-peer': p.name } },
      h('code', { text: `${p.name} -> ${p.base_url}` }),
      badge(p.enabled ? 'enabled' : 'off', p.enabled ? 'ok' : 'warn'),
      h('span', { class: 'field-hint', text: p.last_error || (p.last_ok ? `last ok ${new Date(p.last_ok * 1000).toLocaleString()}` : 'never reached') }),
      this.moveForm(p.name),
 button('Revoke', () => { void (async () => {
        try { await d.revokePeer?.(p.name); } catch { return; }
        reload();
      })(); }, { field: 'peer-revoke', icon: 'remove' })));
    const inviteName = textInput('peer_invite_name', '', { placeholder: 'builder' });
    const inviteOut = h('div', { class: 'field-hint', attrs: { 'data-role': 'peer-invite-code' } });
    const aURL = textInput('peer_a_url', '', { placeholder: 'http://a:8788' });
    const code = textInput('peer_code', '', { placeholder: 'pairing code' });
    const name = textInput('peer_name', '', { placeholder: 'name for that node' });
    const bURL = textInput('peer_b_url', '', { placeholder: 'http://b:8788' });
    replace(this.host,
      h('h2', { text: 'Other computers that run AF' }),
      ...rows,
      h('div', { class: 'inline-row' }, inviteName,
        button('Create pairing code', () => { void (async () => {
          try {
            const r = await d.invitePeer?.(inviteName.value.trim());
            if (r) replace(inviteOut, h('p', { text: `Code: ${r.code}` }), h('p', { text: `On the other node use a_url ${r.a_url}` }));
          } catch { return; }
        })(); }, { field: 'peer-invite', icon: 'add' })),
      inviteOut,
      h('div', { class: 'inline-row' }, aURL, code, name, bURL,
        button('Accept invitation', () => { void (async () => {
          try {
            await d.acceptPeer?.({ a_url: aURL.value.trim(), code: code.value.trim(), name: name.value.trim(), b_url: bURL.value.trim() });
          } catch { return; }
          reload();
        })(); }, { field: 'peer-accept', icon: 'add' })));
  }
}
