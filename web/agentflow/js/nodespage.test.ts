import { test, run, eq } from './testkit';
import { homeAt, hostText, isPrivate, nameIn, nodesHeadline } from './nodespage';
import type { NodeHome, NodesView, NodeView } from './workapi';

function node(over: Partial<NodeView>): NodeView {
  return { name: 'mac', here: false, leads: false, rank: 0, silent: false, heard: Date.now(), draining: false, homes: [], ...over };
}

function view(nodes: NodeView[], homes: NodeHome[] = [], lost = false): NodesView {
  return { on: nodes.length > 1, lost, nodes, homes };
}

const mac = node({ name: 'mac', here: true, leads: true });

test('the page says how the nodes stand', () => {
  eq(nodesHeadline(view([mac])).head, 'AF runs on this computer only.');
  eq(nodesHeadline(view([mac, node({ name: 'box' })])).head, '2 nodes work together. mac leads.');
  eq(nodesHeadline(view([mac, node({ name: 'box' })])).kind, 'fine');
});

test('a silent node waits, a refused one needs the owner', () => {
  eq(nodesHeadline(view([mac, node({ name: 'box', silent: true })])).head, 'box does not answer.');
  eq(nodesHeadline(view([mac, node({ name: 'box', silent: true })])).kind, 'waits');
  const refused = node({ name: 'box', issue: 'mac and box each have a home called home-1; rename it on one of them' });
  eq(nodesHeadline(view([mac, refused])), { kind: 'needs', head: 'box cannot join.', text: 'mac and box each have a home called home-1; rename it on one of them' });
  eq(nodesHeadline(view([mac, node({ name: 'box' })], [], true)).kind, 'needs');
});

test('a node is first called what its address says', () => {
  eq(nameIn('http://agentflow.box.example.net:8787/'), 'box');
  eq(nameIn('http://box:8787'), 'box');
});

test('both addresses must be encrypted', () => {
  eq(isPrivate('https://box', 'https://mac'), true);
  eq(isPrivate('https://box', 'http://mac:8787'), false);
  eq(isPrivate('box:8787', 'https://mac'), false);
});

test('a home says where it is on its way to', () => {
  const nodes = [mac, node({ name: 'box' }), node({ name: 'rocky', silent: true })];
  const home = (over: Partial<NodeHome>): NodeHome => ({ name: 'home-1', title: 'Home 1', node: 'mac', holder: 'mac', moving: false, ...over });
  eq(homeAt(home({}), nodes), 'In use here');
  eq(homeAt(home({ node: 'box', holder: 'mac', moving: true }), nodes), 'Comes from mac when its last jobs are done');
  eq(homeAt(home({ holder: 'rocky', moving: true }), nodes), 'rocky does not answer and may still use it');
  eq(homeAt(home({ holder: '', moving: true }), nodes), 'Opens in a moment');
});

test('a node says how busy it is', () => {
  eq(hostText(node({})), '');
  eq(hostText(node({ host: { cores: 8, processors_busy: 25.2, executing_stages: 3, memory_free_bytes: 64 * 2 ** 30, memory_total_bytes: 121 * 2 ** 30 } })), '3 jobs, processors 25% busy, 64 of 121 GB memory free');
});

void run('nodespage');
