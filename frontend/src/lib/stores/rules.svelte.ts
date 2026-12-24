/*
 * 规则、应用分组与规则集。
 *
 * 数据只来自后端；每次改动成功后后端会推送 rules:applied，这里据此重新读取。
 * 改动会让运行中的内核重建，所以同一时间只允许一个改动（pending）。
 * 后端没有公布对应能力时不读取、也不调用（见 caps）。
 */

import { untrack } from 'svelte';
import {
  CAP_APP_GROUPS,
  CAP_RULES,
  CAP_RULE_SETS,
  EVENT_RULES_APPLIED,
  messageOfError,
  type AppGroup,
  type AdFilteringConfig,
  type AdFilterSnapshot,
  type AdListImportPreview,
  type AdListImportCommitResult,
  type ApplyPresetResult,
  type Backend,
  type CustomRuleSet,
  type ImportPreview,
  type LazyPresetOptions,
  type PPXCommitResult,
  type Rule,
  type RuleSetInfo,
  type RuleTestResult,
  type Unsubscribe,
} from '../api';
import { tr } from '../i18n/index.svelte';
import { SUCCESS, failureMessage, type ActionResult } from '../result';
import { moveRule } from '../rules-view';
import { caps } from './caps.svelte';
import { nodes } from './nodes.svelte';

/** 进行中的改动；空串表示空闲。 */
export type RulesPending = '' | 'save' | 'remove' | 'toggle' | 'move' | 'import' | 'ppx-import' | 'group' | 'sets' | 'preset' | 'adfilter';

/** 带返回值的读取结果。 */
export type Outcome<T> = { readonly ok: true; readonly value: T } | { readonly ok: false; readonly message: string };

const notConnected = (): string => tr('未连接到桌面后端', 'Not connected to desktop backend');
const busyMsg = (): string => tr('上一个操作还在进行中，请稍候', 'Previous operation in progress; please wait');

class RulesStore {
  adConfig = $state.raw<AdFilteringConfig | null>(null);
  adSnapshot = $state.raw<AdFilterSnapshot | null>(null);
  adError = $state('');
  adLoading = $state(false);
  #adSeq = 0;
  list = $state.raw<readonly Rule[]>([]);
  groups = $state.raw<readonly AppGroup[]>([]);
  sets = $state.raw<readonly RuleSetInfo[]>([]);
  loaded = $state(false);
  loading = $state(false);
  /** 读取规则失败的说明。 */
  error = $state('');
  groupsError = $state('');
  setsLoaded = $state(false);
  setsLoading = $state(false);
  setsError = $state('');
  pending = $state<RulesPending>('');
  /** 进行中的改动针对的规则、分组 id（用于行内的进行中状态）。 */
  pendingId = $state('');
  busy = $derived(this.pending !== '');

  #backend: Backend | null = null;
  #offs: Unsubscribe[] = [];
  #seq = 0;
  #reorderTimer: ReturnType<typeof setTimeout> | null = null;
  #reorderResolvers: Array<(res: ActionResult) => void> = [];
  #reorderIds: string[] | null = null;
  #reorderFocusId = '';

  get attached(): boolean {
    return this.#backend !== null;
  }

  async attach(backend: Backend): Promise<void> {
    this.detach();
    this.#backend = backend;
    this.#offs = [
      backend.on(EVENT_RULES_APPLIED, () => {
        // 自己发起的改动结束时会重新读取，不必读两遍；未加载过时不抢跑拉取。
        if (this.pending === '' && this.loaded) void this.refresh();
        if (this.pending === '' && this.adConfig !== null) void this.loadAdFiltering();
      }),
    ];
  }

  /** 按需懒加载：仅在进入规则页或连接页时首次拉取，避免概览页常驻规则表。 */
  ensureLoaded(): void {
    // 调用方只跟踪页面和能力。失败后 loading 变回 false 不能触发下一次读取。
    untrack(() => {
      if (this.loaded || this.loading || this.#backend === null || !caps.has(CAP_RULES)) return;
      void this.refresh();
    });
  }

  /** 离开规则页时释放规则集临时缓存。 */
  releaseSets(): void {
    this.sets = [];
    this.setsLoaded = false;
    this.setsError = '';
  }

  detach(): void {
    this.releaseAdFiltering();
    this.#cancelPendingReorder();
    for (const off of this.#offs) off();
    this.#offs = [];
    this.#backend = null;
    this.#seq += 1;
    this.list = [];
    this.groups = [];
    this.sets = [];
    this.loaded = false;
    this.loading = false;
    this.error = '';
    this.groupsError = '';
    this.setsLoaded = false;
    this.setsLoading = false;
    this.setsError = '';
    this.pending = '';
    this.pendingId = '';
  }

  releaseAdFiltering(): void {
    this.#adSeq += 1;
    this.adConfig = null;
    this.adSnapshot = null;
    this.adError = '';
    this.adLoading = false;
  }

  async loadAdFiltering(): Promise<void> {
    const backend = this.#backend;
    if (backend === null || !caps.has(CAP_RULES)) return;
    const seq = ++this.#adSeq;
    this.adLoading = true;
    const [cfg, snapshot] = await Promise.allSettled([backend.rulesGetAdFiltering(), backend.coreAdFilterSnapshot()]);
    if (this.#backend !== backend || this.#adSeq !== seq) return;
    if (cfg.status === 'fulfilled') this.adConfig = cfg.value;
    if (snapshot.status === 'fulfilled') this.adSnapshot = snapshot.value;
    const failed = [cfg, snapshot].find((result) => result.status === 'rejected');
    this.adError = failed?.status === 'rejected' ? messageOfError(failed.reason) : '';
    this.adLoading = false;
  }

  saveAdFiltering(config: AdFilteringConfig): Promise<ActionResult> {
    return this.#mutate('adfilter', '', async (backend) => { await backend.rulesSaveAdFiltering(config); });
  }

  allowAdDomain(domain: string): Promise<ActionResult> {
    return this.#mutate('adfilter', domain, async (backend) => { await backend.rulesAllowAdDomain(domain); });
  }

  removeAllowAdDomain(domain: string): Promise<ActionResult> {
    return this.#mutate('adfilter', domain, async (backend) => { await backend.rulesRemoveAllowAdDomain(domain); });
  }

  async previewAdList(text: string): Promise<Outcome<AdListImportPreview>> {
    const backend = this.#backend;
    if (backend === null) return { ok: false, message: notConnected() };
    try { return { ok: true, value: await backend.rulesPreviewAdList(text) }; }
    catch (error: unknown) { return { ok: false, message: messageOfError(error) }; }
  }

  async importAdList(text: string, replace: boolean): Promise<Outcome<AdListImportCommitResult>> {
    let value: AdListImportCommitResult | null = null;
    const result = await this.#mutate('adfilter', '', async (backend) => { value = await backend.rulesImportAdList(text, replace); });
    return result.ok && value !== null ? { ok: true, value } : { ok: false, message: result.ok ? notConnected() : result.message };
  }

  /** 重新读取规则与应用分组；规则集只在读过之后才跟着刷新。 */
  async refresh(): Promise<void> {
    const backend = this.#backend;
    if (backend === null || !caps.has(CAP_RULES)) return;
    const seq = (this.#seq += 1);
    const current = (): boolean => this.#backend === backend && this.#seq === seq;
    this.loading = true;
    const [listResult, groupsResult] = await Promise.all([
      backend.rulesList().then((value) => ({ value }), (error: unknown) => ({ error })),
      caps.has(CAP_APP_GROUPS)
        ? backend.appGroupsList().then((value) => ({ value }), (error: unknown) => ({ error }))
        : Promise.resolve(null),
    ]);
    if (!current()) return;
    if ('value' in listResult) {
      this.list = listResult.value;
      this.error = '';
      this.loaded = true;
    } else {
      this.error = messageOfError(listResult.error);
    }
    if (groupsResult !== null) {
      if ('value' in groupsResult) {
        this.groups = groupsResult.value;
        this.groupsError = '';
      } else {
        this.groupsError = messageOfError(groupsResult.error);
      }
    }
    if (current()) this.loading = false;
  }

  /** 读取规则集状态。只读本地缓存的元数据，不会触发下载。 */
  async loadSets(refresh: boolean): Promise<void> {
    const backend = this.#backend;
    if (backend === null || !caps.has(CAP_RULE_SETS)) return;
    this.setsLoading = true;
    try {
      const sets = await backend.ruleSetsList(refresh);
      if (this.#backend !== backend) return;
      this.sets = sets;
      this.setsError = '';
      this.setsLoaded = true;
    } catch (error: unknown) {
      if (this.#backend === backend) this.setsError = messageOfError(error);
    } finally {
      if (this.#backend === backend) this.setsLoading = false;
    }
  }

  async #mutate(kind: RulesPending, id: string, action: (backend: Backend) => Promise<void>): Promise<ActionResult> {
    const backend = this.#backend;
    if (backend === null) return failureMessage(notConnected());
    if (this.pending !== '') return failureMessage(busyMsg());
    this.pending = kind;
    this.pendingId = id;
    let result: ActionResult = SUCCESS;
    try {
      await action(backend);
    } catch (error: unknown) {
      result = failureMessage(messageOfError(error));
    }
    if (this.#backend !== backend) return result;
    // 失败后也重新读取：列表可能已经被别处改过（例如「规则不存在」）。
    await (kind === 'sets' ? this.loadSets(true) : this.refresh());
    if (kind === 'adfilter' || (kind === 'preset' && this.adConfig !== null)) await this.loadAdFiltering();
    if (this.#backend === backend) {
      this.pending = '';
      this.pendingId = '';
    }
    return result;
  }

  /** 新建（id 为空）或修改一条规则。 */
  save(rule: Rule): Promise<ActionResult> {
    return this.#mutate('save', rule.id, async (backend) => {
      await backend.rulesSave(rule);
    });
  }

  remove(id: string): Promise<ActionResult> {
    return this.#mutate('remove', id, (backend) => backend.rulesRemove(id));
  }

  setEnabled(id: string, on: boolean): Promise<ActionResult> {
    return this.#mutate('toggle', id, (backend) => backend.rulesSetEnabled(id, on));
  }

  #cancelPendingReorder(): void {
    if (this.#reorderTimer !== null) {
      clearTimeout(this.#reorderTimer);
      this.#reorderTimer = null;
    }
    this.#reorderIds = null;
    this.#reorderFocusId = '';
    const pending = this.#reorderResolvers.splice(0);
    for (const resolve of pending) resolve(SUCCESS);
  }

  /** 将连续的上移/下移或拖拽排序合并为一次后端提交（350ms 防抖），避免连续重启内核。 */
  reorder(ids: readonly string[], focusId = ''): Promise<ActionResult> {
    if (this.#backend === null) return Promise.resolve(failureMessage(notConnected()));
    if (this.pending !== '') return Promise.resolve(failureMessage(busyMsg()));

    const byId = new Map(this.list.map((r) => [r.id, r]));
    const next = ids.map((id) => byId.get(id)).filter((r): r is Rule => r !== undefined);
    if (next.length !== this.list.length) {
      return Promise.resolve(failureMessage(tr('规则顺序无效', 'Invalid rule order')));
    }
    // 立即乐观更新界面顺序。
    this.list = next;
    this.#reorderIds = [...ids];
    this.#reorderFocusId = focusId;

    if (this.#reorderTimer !== null) clearTimeout(this.#reorderTimer);
    return new Promise<ActionResult>((resolve) => {
      this.#reorderResolvers.push(resolve);
      this.#reorderTimer = setTimeout(() => {
        this.#reorderTimer = null;
        const commitIds = this.#reorderIds;
        const commitFocus = this.#reorderFocusId;
        this.#reorderIds = null;
        this.#reorderFocusId = '';
        const resolvers = this.#reorderResolvers.splice(0);
        if (commitIds === null) {
          for (const done of resolvers) done(SUCCESS);
          return;
        }
        void this.#mutate('move', commitFocus, (backend) => backend.rulesReorder(commitIds)).then((res) => {
          for (const done of resolvers) done(res);
        });
      }, 350);
    });
  }

  /** 上移（-1）或下移（1）一位（自动防抖合并连续点击）。 */
  async move(id: string, delta: -1 | 1): Promise<ActionResult> {
    const ids = moveRule(this.list, id, delta);
    if (ids === null) return failureMessage(tr('这条规则不能再移动了', 'This rule cannot be moved further'));
    return this.reorder(ids, id);
  }

  /**
   * 把导入预览里的规则一次写入：后端整批校验、只应用一次（运行中的内核只重启一次），
   * 有一条不通过就一条都不写。预览里的临时 id 不会被沿用。
   */
  saveImported(items: readonly Rule[]): Promise<ActionResult> {
    return this.#mutate('import', '', (backend) => backend.rulesSaveMany(items));
  }

  /** 使用唯一预览 token 原子提交 PPX 选择，不把 PPX 内容转换成 rulesSaveMany。 */
  async commitPPXImport(token: string, selectedItemIDs: readonly string[]): Promise<Outcome<PPXCommitResult>> {
    const backend = this.#backend;
    if (backend === null) return { ok: false, message: notConnected() };
    if (this.pending !== '') return { ok: false, message: busyMsg() };
    this.pending = 'ppx-import';
    this.pendingId = '';
    try {
      const value = await backend.rulesCommitPPXImport(token, [...selectedItemIDs]);
      if (this.#backend === backend) {
        await this.refresh();
        if (value.addedNodes > 0) await nodes.refresh();
      }
      return { ok: true, value };
    } catch (error: unknown) {
      return { ok: false, message: messageOfError(error) };
    } finally {
      if (this.#backend === backend) {
        this.pending = '';
        this.pendingId = '';
      }
    }
  }

  /** 解析规则文档，只生成预览，不写入任何东西。 */
  async preview(kind: string, content: string): Promise<Outcome<ImportPreview>> {
    const backend = this.#backend;
    if (backend === null) return { ok: false, message: notConnected() };
    try {
      return { ok: true, value: await backend.rulesImport(kind, content) };
    } catch (error: unknown) {
      return { ok: false, message: messageOfError(error) };
    }
  }

  /** 查看一个连接会命中哪条规则。不改动任何东西。 */
  async test(application: string, host: string, port: number, network: string): Promise<Outcome<RuleTestResult>> {
    const backend = this.#backend;
    if (backend === null) return { ok: false, message: notConnected() };
    try {
      return { ok: true, value: await backend.rulesTest(application, host, port, network) };
    } catch (error: unknown) {
      return { ok: false, message: messageOfError(error) };
    }
  }

  /** 新建（id 为空）或修改一个应用分组。 */
  saveGroup(group: AppGroup): Promise<ActionResult> {
    return this.#mutate('group', group.id, async (backend) => {
      await backend.appGroupsSave(group);
    });
  }

  /** 将一个进程名或路径一键加入已有的应用分组。 */
  addAppToGroup(groupId: string, app: string): Promise<ActionResult> {
    return this.#mutate('group', groupId, async (backend) => {
      await backend.appGroupsAddApp(groupId, app);
    });
  }

  removeGroup(id: string): Promise<ActionResult> {
    return this.#mutate('group', id, (backend) => backend.appGroupsRemove(id));
  }

  /** 下载并更新规则集。更新后的内容在重新应用规则或重启内核后生效。 */
  updateSets(ids: readonly string[]): Promise<ActionResult> {
    return this.#mutate('sets', '', (backend) => backend.ruleSetsUpdate([...ids]));
  }

  /** 新增或编辑一个自定义远程 SRS 规则集。 */
  saveRuleSet(rs: CustomRuleSet): Promise<ActionResult> {
    return this.#mutate('sets', rs.id, async (backend) => {
      await backend.ruleSetsSave(rs);
    });
  }

  /** 删除一个自定义远程 SRS 规则集。 */
  removeRuleSet(id: string): Promise<ActionResult> {
    return this.#mutate('sets', id, (backend) => backend.ruleSetsRemove(id));
  }

  /** 读取社区常用 SRS 规则集预设列表。 */
  async ruleSetPresets(): Promise<Outcome<CustomRuleSet[]>> {
    const backend = this.#backend;
    if (backend === null) return { ok: false, message: notConnected() };
    try {
      return { ok: true, value: await backend.ruleSetsPresets() };
    } catch (error: unknown) {
      return { ok: false, message: messageOfError(error) };
    }
  }

  /** 读取懒人分流默认预设选项。 */
  async defaultLazyPreset(): Promise<Outcome<LazyPresetOptions>> {
    const backend = this.#backend;
    if (backend === null) return { ok: false, message: notConnected() };
    try {
      return { ok: true, value: await backend.rulesDefaultLazyPreset() };
    } catch (error: unknown) {
      return { ok: false, message: messageOfError(error) };
    }
  }

  /** 一键应用懒人分流预设。 */
  async applyLazyPreset(opts: LazyPresetOptions): Promise<Outcome<ApplyPresetResult>> {
    const backend = this.#backend;
    if (backend === null) return { ok: false, message: notConnected() };
    if (this.pending !== '') return { ok: false, message: busyMsg() };
    this.pending = 'preset';
    this.pendingId = '';
    try {
      const value = await backend.rulesApplyLazyPreset(opts);
      if (this.#backend === backend) {
        await this.refresh();
        if (caps.has(CAP_RULE_SETS)) await this.loadSets(true);
        if (this.adConfig !== null) await this.loadAdFiltering();
      }
      return { ok: true, value };
    } catch (error: unknown) {
      return { ok: false, message: messageOfError(error) };
    } finally {
      if (this.#backend === backend) {
        this.pending = '';
        this.pendingId = '';
      }
    }
  }
}

export const rules = new RulesStore();
