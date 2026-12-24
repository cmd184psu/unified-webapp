// route.ts — which page is open, kept in the address after the #, so a page can be reloaded, bookmarked and
// left with the browser's back button.

export type PageName = 'projects' | 'requirements' | 'build' | 'seats' | 'backends' | 'nodes' | 'settings' | 'stats' | 'reviews' | 'tasks';

export interface Route {
  page: PageName;
  project: string;
  effort: number;
}

const PAGES: PageName[] = ['projects', 'requirements', 'build', 'seats', 'backends', 'nodes', 'settings', 'stats', 'reviews', 'tasks'];

/** parseRoute reads "#build/tool-shelf/150"; anything it does not know is the Projects page. */
export function parseRoute(hash: string): Route {
  const [page = '', project = '', effort = ''] = hash.replace(/^#/, '').split('/');
  const known = PAGES.includes(page as PageName);
  return {
    page: known ? (page as PageName) : 'projects',
    project: known ? decodeURIComponent(project) : '',
    effort: known ? Number(effort) || 0 : 0,
  };
}

/** routeTo is the address of a page. */
export function routeTo(page: PageName, project = '', effort = 0): string {
  let hash = `#${page}`;
  if (project) hash += `/${encodeURIComponent(project)}`;
  if (project && effort) hash += `/${effort}`;
  return hash;
}

/** go opens a page. */
export function go(page: PageName, project = '', effort = 0): void {
  window.location.hash = routeTo(page, project, effort);
}
