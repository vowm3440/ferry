<script lang="ts">
  import { onMount, untrack, type Component } from 'svelte';
  import { CAP_TELEMETRY_DEMAND, CAP_TELEMETRY_STREAM } from './lib/api';
  import { viewDemand } from './lib/view-demand';
  import BackendNotice from './lib/components/BackendNotice.svelte';
  import DemoBanner from './lib/components/DemoBanner.svelte';
  import LazyView from './lib/components/LazyView.svelte';
  import Sidebar from './lib/components/Sidebar.svelte';
  import TitleBar from './lib/components/TitleBar.svelte';
  import Toasts from './lib/components/Toasts.svelte';
  import { tr } from './lib/i18n/index.svelte';
  import { lazyComponent, type ComponentLoader } from './lib/lazy-component';
  import { caps } from './lib/stores/caps.svelte';
  import { connection } from './lib/stores/connection.svelte';
  import { core } from './lib/stores/core.svelte';
  import { deepLink } from './lib/stores/deeplink.svelte';
  import { modal } from './lib/stores/modal.svelte';
  import { nav, PAGES, pageTitle, type PageId } from './lib/stores/nav.svelte';
  import { nodes } from './lib/stores/nodes.svelte';
  import { scenes } from './lib/stores/scenes.svelte';
  import { settings } from './lib/stores/settings.svelte';
  import { shareRequest } from './lib/stores/share-request.svelte';
  import { subs } from './lib/stores/subs.svelte';
  import { system } from './lib/stores/system.svelte';
  import OverviewPage from './pages/OverviewPage.svelte';

  type LazyPageId = Exclude<PageId, 'overview'>;

  const PAGE_LOADERS: Record<LazyPageId, ComponentLoader<Component>> = {
    nodes: lazyComponent(() => import('./pages/NodesPage.svelte')),
    subs: lazyComponent(() => import('./pages/SubsPage.svelte')),
    rules: lazyComponent(() => import('./pages/RulesPage.svelte')),
    conns: lazyComponent(() => import('./pages/ConnsPage.svelte')),
    logs: lazyComponent(() => import('./pages/LogsPage.svelte')),
    settings: lazyComponent(() => import('./pages/SettingsPage.svelte')),
  };
  const loadShareDialog = lazyComponent(() => import('./lib/components/ShareDialog.svelte'));
  const loadDeepLinkDialog = lazyComponent(() => import('./lib/components/DeepLinkDialog.svelte'));

  let contentEl = $state<HTMLElement | null>(null);

  // 仅用于比较「上一次的值」，不参与渲染，所以不做成响应式状态。
  let lastPage: PageId | null = null;
  let lastStatus: string | null = null;
  let attachedRulesStore: typeof import('./lib/stores/rules.svelte').rules | null = null;
  let rulesStoreBackend: typeof connection.backend = null;

  const ready = $derived(connection.phase === 'ready');

  onMount(() => {
    const visibility = () => viewDemand.visibility(document.visibilityState === 'visible');
    document.addEventListener('visibilitychange', visibility);
    visibility();
    void connection.connect();
    return () => {
      document.removeEventListener('visibilitychange', visibility);
      viewDemand.configure(null, null, 'overview', '', '');
    };
  });

  // 后端就绪后挂接各 store；断开或退出演示时解除订阅并清空数据。
  $effect(() => {
    const backend = connection.backend;
    if (backend === null) return;
    untrack(() => {
      // 能力最先读：其余 store 靠它决定哪些接口可以调用。
      void caps.attach(backend);
      void core.attach(backend);
      void nodes.attach(backend);
      void settings.attach(backend);
      void subs.attach(backend);
      void system.attach(backend);
      scenes.attach(backend);
      deepLink.attach(backend);
    });
    return () => {
      shareRequest.close();
      deepLink.detach();
      scenes.detach();
      caps.detach();
      core.detach();
      nodes.detach();
      settings.detach();
      subs.detach();
      system.detach();
    };
  });

  $effect(() => {
    const backend = connection.backend;
    if (backend === null) return;
    return () => {
      if (rulesStoreBackend !== backend) return;
      attachedRulesStore?.detach();
      attachedRulesStore = null;
      rulesStoreBackend = null;
    };
  });

  // Page-only stores are imported and attached only while their consumer is mounted.
  $effect(() => {
    const backend = connection.backend;
    const page = nav.current;
    if (backend === null || (page !== 'rules' && page !== 'conns')) return;
    let active = true;
    void import('./lib/stores/rules.svelte').then(({ rules }) => {
      if (!active || connection.backend !== backend || nav.current !== page) return;
      if (rulesStoreBackend !== backend) {
        if (rules.attached) rules.detach();
        rulesStoreBackend = backend;
        attachedRulesStore = rules;
        void rules.attach(backend);
      }
      rules.ensureLoaded();
    });
    return () => {
      active = false;
    };
  });

  $effect(() => {
    const backend = connection.backend;
    if (backend === null || nav.current !== 'conns') return;
    let active = true;
    let attachedStore: typeof import('./lib/stores/conns.svelte').conns | null = null;
    void import('./lib/stores/conns.svelte').then(({ conns }) => {
      if (!active || connection.backend !== backend || nav.current !== 'conns') return;
      attachedStore = conns;
      void conns.attach(backend);
    });
    return () => {
      active = false;
      attachedStore?.detach();
    };
  });

  $effect(() => {
    const backend = connection.backend;
    if (backend === null || nav.current !== 'logs') return;
    let active = true;
    let attachedStore: typeof import('./lib/stores/logs.svelte').logs | null = null;
    void import('./lib/stores/logs.svelte').then(({ logs }) => {
      if (!active || connection.backend !== backend || nav.current !== 'logs') return;
      attachedStore = logs;
      void logs.attach(backend);
    });
    return () => {
      active = false;
      attachedStore?.detach();
    };
  });

  // 同步当前激活页面到 core 计时器与桌面后端遥测门禁（按需启停连接/日志推送）。
  $effect(() => {
    const page = nav.current;
    const backend = connection.backend;
    const version = caps.has(CAP_TELEMETRY_STREAM) ? 'v2' : caps.has(CAP_TELEMETRY_DEMAND) ? 'v1' : null;
    const state = core.state;
    const instance = [state?.status, state?.coreInstanceId, state?.restartCount].join('/');
    const lease = document.querySelector('script[data-telemetry-lease]')?.getAttribute('data-telemetry-lease') ?? '';
    untrack(() => {
      core.setOverviewActive(page === 'overview');
      viewDemand.configure(backend, version, page, instance, lease);
    });
  });

  // 内核启动或停止会改变分组的实际选中项，重新读取节点列表。
  $effect(() => {
    const status = core.state?.status ?? null;
    if (status === lastStatus) return;
    const previous = lastStatus;
    lastStatus = status;
    if (previous !== null && status !== null) untrack(() => void nodes.refresh());
  });

  // 切换页面后回到顶部。
  $effect(() => {
    const page = nav.current;
    if (page === lastPage) return;
    lastPage = page;
    contentEl?.scrollTo({ top: 0 });
  });

  /** Ctrl+1…7 按侧栏顺序切换页面。有对话框打开时不响应，以免把正在填写的内容连同页面一起丢掉。 */
  function onKeydown(event: KeyboardEvent): void {
    if (!event.ctrlKey || event.altKey || event.metaKey || event.shiftKey) return;
    if (modal.active) return;
    const index = Number.parseInt(event.key, 10);
    if (!Number.isInteger(index) || index < 1 || index > PAGES.length) return;
    event.preventDefault();
    nav.goIndex(index - 1);
  }
</script>

<svelte:window onkeydown={onKeydown} />

<Sidebar />

<div class="main">
  <TitleBar />
  {#if connection.isDemo}
    <DemoBanner />
  {/if}

  <main class="content" class:instant-nav={nav.viaKeyboard} bind:this={contentEl}>
    {#if !ready}
      <div class="page"><BackendNotice /></div>
    {:else if nav.current === 'overview'}
      <OverviewPage />
    {:else}
      {#key nav.current}
        <LazyView load={PAGE_LOADERS[nav.current]} title={pageTitle(nav.meta)}>
          {#snippet children(ActivePage)}<ActivePage />{/snippet}
        </LazyView>
      {/key}
    {/if}
  </main>
</div>

{#if ready && shareRequest.target !== null}
  {#key shareRequest.target}
    <LazyView load={loadShareDialog} title={tr('分享', 'Share')} onclose={() => shareRequest.close()}>
      {#snippet children(ShareDialog)}<ShareDialog />{/snippet}
    </LazyView>
  {/key}
{/if}
{#if ready && deepLink.pending !== null}
  {#key deepLink.pending}
    <LazyView load={loadDeepLinkDialog} title={tr('确认导入外部深链', 'Confirm External Deep Link')} onclose={() => deepLink.dismiss()}>
      {#snippet children(DeepLinkDialog)}<DeepLinkDialog />{/snippet}
    </LazyView>
  {/key}
{/if}

<Toasts />
