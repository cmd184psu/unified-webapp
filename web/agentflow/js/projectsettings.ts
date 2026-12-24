// projectsettings.ts — a project's settings in a window of the build page.

import type { ProjectView } from './api.js';
import { Dialog } from './dialogs.js';
import { h } from './dom.js';
import { showProjectForm } from './projects.js';
import { go } from './route.js';

export class ProjectSettings {
  private readonly window: Dialog;

  constructor(project: ProjectView) {
    const form = h('div', {});
    this.window = new Dialog(`Settings of ${project.slug}`, form);
    showProjectForm(form, { project }, this.done.bind(this));
  }

  /** done closes the window. Without a name the project is no longer known, so its page has nothing to show. */
  private done(slug: string): void {
    this.window.close();
    if (!slug) go('projects');
  }
}
