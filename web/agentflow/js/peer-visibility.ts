// peer-visibility.ts — a separate read-only region on Overview and Board.
import { api, ApiError, type PeerBoardNode, type PeerBoardView } from './api.js';
import { h, replace } from './dom.js';
import { startPoll, subscribe } from './events.js';

const blockerText: Record<string, string> = {
  draft: 'Prepare the FRD on the execution host.',
  plan_ready: 'Review and approve the plan on the execution host.',
  queue_draft: 'Review and approve the queue on the execution host.',
  paused: 'Resume the effort on the execution host when ready.',
  stuck: 'Repeated failure. Review the task on its execution host.',
  exhausted: 'Attempts exhausted. Review the task on its execution host.',
  needs_input: 'Supply the missing input on the execution host.',
  needs_attention: 'Check the task on its execution host.',
  waiting: 'Check task admission on the execution host.',
  awaiting_peer_result: 'Waiting for the peer result to be verified and integrated.',
  missing_evidence: 'Supply the missing result evidence, then retry integration on the owning host.',
  integration_conflict: 'Resolve the integration conflict on the owning host, then retry integration.',
  verification_rejected: 'Review the failed result verification on the owning host before retrying.',
  project_policy: 'Review the project policy gate on the owning host.',
};

const resultText: Record<string, string> = {
  waiting: 'Waiting for peer result',
  finished: 'Peer work finished',
  reviewed: 'Peer result reviewed',
  received: 'Peer result received',
  integrated: 'Peer result integrated',
  blocked: 'Peer result blocked',
};

function headroom(free: number | null, total: number | null): string {
  if (free == null) return 'unknown';
  const gib = (bytes: number) => (bytes / 2 ** 30).toFixed(1);
  return `${gib(free)} GiB available${total == null ? '' : ` of ${gib(total)} GiB`}`;
}

function hostCapacity(node: PeerBoardNode): HTMLElement {
  const sample = node.visibility?.host;
  if (!sample || !sample.sampled_at) {
    return h('p', { class: 'field-hint', text: 'Host capacity unknown', attrs: { 'data-role': 'host-capacity' } });
  }
  const load = sample.load_1m;
  const cpu = sample.cores > 0 ? `${sample.cores} logical cores` : 'core count unknown';
  const relative = load != null && sample.cores > 0 ? ` (${Math.round(load / sample.cores * 100)}% of core count)` : '';
  return h('div', { attrs: { 'data-role': 'host-capacity' } },
    h('p', { class: 'field-hint', text: `Capacity sampled ${new Date(sample.sampled_at).toLocaleString()}${node.stale ? ' · stale' : ''}` }),
    h('p', { text: `1-minute load ${load == null ? 'unknown' : load.toFixed(2)} · ${cpu}${relative}` }),
    h('p', { text: `Memory ${headroom(sample.memory_free_bytes, sample.memory_total_bytes)}${sample.memory_method ? ` · ${sample.memory_method}` : ''}` }),
    h('p', { text: `Data disk ${headroom(sample.disk_free_bytes, sample.disk_total_bytes)}` }),
    h('p', { text: `Executing stages ${sample.executing_stages ?? 'unknown'}` }));
}

function renderNode(node: PeerBoardNode, project?: string): HTMLElement {
  const local = !node.peer;
  const v = node.visibility;
  const title = h('h4', { class: 'pane-title', text: local ? `${node.name} · this host` : node.name });
  const state = h('p', {
    class: node.stale ? 'field-error' : 'field-hint',
    text: node.stale ? `Stale · ${node.issue || 'Connection interrupted'}` : (local ? 'Local execution host' : 'Peer connected'),
    attrs: { 'data-role': 'peer-node-state' },
  });
  const contact = node.last_ok
    ? h('p', { class: 'field-hint', text: `Last contact ${new Date(node.last_ok * 1000).toLocaleString()}` })
    : null;
  const capabilities = v ? h('p', {
    class: 'field-hint',
    text: [`${v.platform}/${v.architecture}`, ...v.capabilities].join(' · '),
  }) : null;
  const capacity = !v ? null : h('p', {
    text: v.capacity.map((b) => `${b.name} ${b.running ?? 'unknown'}/${b.slots} slots`).join(' · ') || 'No execution backends',
  });
  const projects = v?.projects.filter((p) => !project || p.slug === project) ?? [];
  const projectRows = projects.map((p) => h('div', { attrs: { 'data-peer-project': p.slug } },
    h('strong', { text: p.slug }),
    p.efforts.length
      ? h('ul', {}, ...p.efforts.map((e) => {
        const done = (e.progress.passed ?? 0) + (e.progress.overridden ?? 0);
        const progress = e.progress.total
          ? `${done}/${e.progress.total} tasks done · ${e.progress.running ?? 0} running`
          : 'No task queue';
        const running = e.status === e.run_state ? e.status : `${e.status} · ${e.run_state}`;
        const result = resultText[e.result_state ?? ''];
        return h('li', { attrs: { 'data-peer-effort': e.id } },
          h('span', { text: `#${e.id} ${e.title} · ${running} · ${progress}` }),
          result ? h('div', { class: 'field-hint', text: result, attrs: { 'data-role': 'peer-result' } }) : null,
          ...e.blockers.map((b) => h('div', {
            class: b.kind === 'awaiting_peer_result' ? 'field-hint' : 'field-error',
            text: [b.task, blockerText[b.kind] || 'Review this effort on its execution host.'].filter(Boolean).join(' · '),
          })));
      }))
      : h('p', { class: 'field-hint', text: 'No efforts' })));
  return h('div', { class: 'peer-node', attrs: { 'data-peer-node': node.peer || 'local' } },
    title, state, contact, capabilities, hostCapacity(node), capacity,
    v?.blocker ? h('p', { class: 'field-error', text: v.blocker }) : null,
    ...projectRows,
    !local && v && !projects.length ? h('p', { class: 'field-hint', text: project ? 'This project is not shared by the peer.' : 'No shared projects.' }) : null);
}

export function mountPeerVisibility(
  host: HTMLElement,
  project?: string,
  load: () => Promise<PeerBoardView> = () => api.peerBoard({ quiet: true }),
): () => void {
  let active = true;
  let enabled = true;
  let pending = false;
  let again = false;
  let previous = '';
  async function refresh(): Promise<void> {
    if (!active) return;
    if (pending) {
      again = true;
      return;
    }
    pending = true;
    try {
      do {
        again = false;
        try {
          const view = await load();
          if (!active) return;
          enabled = true;
          const key = JSON.stringify(view);
          if (key !== previous) {
            previous = key;
            host.removeAttribute('hidden');
            replace(host,
              h('h3', { class: 'pane-title', text: 'Execution hosts' }),
              h('div', { class: 'peer-node-list' }, renderNode(view.local), ...view.peers.map((p) => renderNode(p, project))));
          }
        } catch (err) {
          if (!active) return;
          if (err instanceof ApiError && err.status === 404) {
            previous = '';
            enabled = false;
            host.setAttribute('hidden', '');
            replace(host);
          }
        }
      } while (active && again);
    } finally {
      pending = false;
    }
  }
  const off = subscribe((ev) => {
    if (ev.type === 'peer_visibility.update' || ev.type === 'settings.update') void refresh();
  });
  const stop = startPoll(() => enabled, refresh);
  void refresh();
  return () => {
    active = false;
    off();
    stop();
  };
}

export function withPeerVisibility(host: HTMLElement, mount: (local: HTMLElement) => () => void, project?: string): () => void {
  const local = h('div');
  const remote = h('section', { class: 'peer-visibility', attrs: { hidden: '', 'aria-label': 'Execution hosts', 'data-role': 'peer-visibility' } });
  replace(host, local, remote);
  const dispose = mount(local);
  const disposePeer = mountPeerVisibility(remote, project);
  return () => {
    disposePeer();
    dispose();
  };
}
