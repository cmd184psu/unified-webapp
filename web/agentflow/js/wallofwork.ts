// wallofwork.ts — the Wall of work: one closed card for every running job of every provider and computer.

import { Page } from './page.js';
import type { HomesView } from './workapi.js';

/** WallCard is one running job as the Wall of work shows it. */
export interface WallCard {
  /** What the job does, such as "Writing a.go". */
  what: string;
  /** The seat that does the job; the provider's name for a job without a seat. */
  seat: string;
  /** The home or provider that the job works for. */
  provider: string;
  /** The computer that runs the job, "local" for this one. */
  computer: string;
  project: string;
  /** Unix ms when the job last wrote. */
  last_output: number;
  /** How pressing the card opens its live output. */
  action: 'watch' | 'output';
  /** The stage whose live output or terminal opens. */
  stage: number;
  /** The paired node that has the job, empty for this computer. */
  peer: string;
  /** The task the job belongs to, empty when it has none. */
  task: string;
}

/** wallCards lists one card for every running job in the homes view, of every home and provider. */
export function wallCards(_view: HomesView): WallCard[] {
  return [];
}

/** WallOfWork shows every running job as a closed card; pressing one opens its live output. */
export class WallOfWork extends Page {
  protected async load(): Promise<unknown> {
    return null;
  }

  protected draw(_host: HTMLElement): void {}

  protected press(_action: string, _el: HTMLElement): void {}
}

/** openWallOfWork opens the Wall of work. */
export function openWallOfWork(): void {}
