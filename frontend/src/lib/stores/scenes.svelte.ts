/*
 * 网络场景自动切换状态（Scenes.Status / scene:status 事件）。
 */

import { untrack } from 'svelte';
import {
  CAP_SCENES_AUTO,
  EVENT_SCENE_STATUS,
  parseSceneStatus,
  type Backend,
  type SceneStatus,
  type Unsubscribe,
} from '../api';
import { tr } from '../i18n/index.svelte';
import { failure, failureMessage, SUCCESS, type ActionResult } from '../result';
import { caps } from './caps.svelte';

class ScenesStore {
  status = $state.raw<SceneStatus | null>(null);
  busy = $state(false);

  #backend: Backend | null = null;
  #offs: Unsubscribe[] = [];
  #stopWatch: (() => void) | null = null;

  attach(backend: Backend): void {
    this.detach();
    this.#backend = backend;
    this.#offs = [
      backend.on(EVENT_SCENE_STATUS, (payload) => {
        this.status = parseSceneStatus(payload);
      }),
    ];
    this.#stopWatch = $effect.root(() => {
      $effect(() => {
        if (caps.has(CAP_SCENES_AUTO)) {
          untrack(() => void this.refresh());
        }
      });
    });
  }

  detach(): void {
    this.#stopWatch?.();
    this.#stopWatch = null;
    for (const off of this.#offs) off();
    this.#offs = [];
    this.#backend = null;
    this.status = null;
    this.busy = false;
  }

  async refresh(): Promise<void> {
    const backend = this.#backend;
    if (backend === null || !caps.has(CAP_SCENES_AUTO)) return;
    try {
      const next = await backend.scenesStatus();
      if (this.#backend === backend) this.status = next;
    } catch {
      // ignore transient error
    }
  }

  async setPaused(paused: boolean): Promise<ActionResult> {
    const backend = this.#backend;
    if (backend === null) return failureMessage(tr('未连接到桌面后端', 'Not connected to desktop backend'));
    if (this.busy) return failureMessage(tr('请稍候', 'Please wait'));
    this.busy = true;
    try {
      const next = await backend.scenesSetPaused(paused);
      if (this.#backend === backend) this.status = next;
      return SUCCESS;
    } catch (error: unknown) {
      return failure(error);
    } finally {
      if (this.#backend === backend) this.busy = false;
    }
  }

  async evaluateNow(): Promise<ActionResult> {
    const backend = this.#backend;
    if (backend === null) return failureMessage(tr('未连接到桌面后端', 'Not connected to desktop backend'));
    if (this.busy) return failureMessage(tr('请稍候', 'Please wait'));
    this.busy = true;
    try {
      const next = await backend.scenesEvaluateNow();
      if (this.#backend === backend) this.status = next;
      return SUCCESS;
    } catch (error: unknown) {
      return failure(error);
    } finally {
      if (this.#backend === backend) this.busy = false;
    }
  }
}

export const scenes = new ScenesStore();
