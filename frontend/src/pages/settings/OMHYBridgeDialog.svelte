<script lang="ts">
  import { untrack } from 'svelte';
  import { hasFileDialogs, pickOpenFile, type XrayBinaryInfo, type XrayBridgeConfig } from '../../lib/api';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Switch from '../../lib/components/Switch.svelte';
  import { formatBytes } from '../../lib/format';
  import { tr } from '../../lib/i18n/index.svelte';
  import { BUNDLED_OMHY_VERSION } from '../../lib/settings-view';
  import { connection } from '../../lib/stores/connection.svelte';

  interface Props {
    initial?: XrayBridgeConfig;
    bundledReady?: boolean;
    disabled: boolean;
    onCommit: (bridge: XrayBridgeConfig) => Promise<string>;
    onclose: () => void;
  }

  let { initial, bundledReady = false, disabled, onCommit, onclose }: Props = $props();
  const initialBundledActive = untrack(
    () => Boolean(bundledReady) && !initial?.disabled && !initial?.enabled && !initial?.binaryPath && !initial?.sha256,
  );
  const initialActive = untrack(() => Boolean(initial?.enabled) || initialBundledActive);

  let bridgeOn = $state(initialActive);
  let draft = $state<XrayBridgeConfig>(untrack(() => ({ enabled: false, binaryPath: '', sha256: '', ...initial })));
  let inspected = $state.raw<XrayBinaryInfo | null>(null);
  let inspecting = $state(false);
  let confirmDisable = $state(false);
  let error = $state('');
  let committing = $state(false);

  const busy = $derived(disabled || inspecting || committing);
  const binaryPath = $derived(draft.binaryPath.trim());
  const pinned = $derived(inspected !== null && inspected.sha256 === draft.sha256);
  const usingBundled = $derived(Boolean(bundledReady) && bridgeOn && binaryPath === '' && draft.sha256 === '');

  function changePath(path: string): void {
    if (path === draft.binaryPath) return;
    draft.binaryPath = path;
    draft.sha256 = '';
    inspected = null;
    error = '';
  }

  function resetToBundled(): void {
    draft.binaryPath = '';
    draft.sha256 = '';
    inspected = null;
    bridgeOn = true;
    error = '';
  }

  function validPath(path: string): boolean {
    return /^[a-z]:[\\/][^:*?"<>|\p{Cc}]+\.exe$/iu.test(path) && new TextEncoder().encode(path).length <= 1024;
  }

  async function inspect(browse = false): Promise<void> {
    if (busy) return;
    inspecting = true;
    error = '';
    try {
      if (browse) {
        const path = await pickOpenFile({
          title: tr('选择本机 oh-my-hysteria 可执行文件', 'Select a local oh-my-hysteria executable'),
          kinds: [{ name: 'oh-my-hysteria (*.exe)', pattern: 'oh-my-hysteria*.exe' }],
        });
        if (path === null) return;
        changePath(path);
      }
      inspected = null;
      if (!validPath(binaryPath)) {
        error = tr('请输入本机 .exe 文件的绝对路径，禁止 UNC 路径。', 'Enter an absolute local .exe path. UNC paths are not allowed.');
        return;
      }
      const info = await connection.backend?.inspectXrayBinary(binaryPath);
      if (!info?.exists || info.size <= 0 || !validPath(info.path) || !/^[a-f0-9]{64}$/i.test(info.sha256)) {
        error = tr('无法验证此文件及其 SHA-256。', 'Could not verify this file and its SHA-256.');
        return;
      }
      draft.binaryPath = info.path;
      inspected = { ...info, sha256: info.sha256.toLowerCase() };
    } catch {
      error = tr('无法读取辅核。请检查本机文件、访问权限和路径，避免使用符号链接。', 'Cannot read the bridge. Check the local file, access permissions and path. Avoid symlinks.');
    } finally {
      inspecting = false;
    }
  }

  function buildCommitPayload(): XrayBridgeConfig {
    const sha256 = draft.sha256.toLowerCase();
    if (!bridgeOn) {
      return {
        enabled: false,
        ...(bundledReady ? { disabled: true } : {}),
        binaryPath,
        sha256,
      };
    }
    if (bundledReady && binaryPath === '' && sha256 === '') {
      return { enabled: false, binaryPath: '', sha256: '' };
    }
    return { enabled: true, binaryPath, sha256 };
  }

  async function apply(): Promise<void> {
    if (busy) return;
    confirmDisable = false;
    committing = true;
    try {
      error = await onCommit(buildCommitPayload());
      if (!error) onclose();
    } finally {
      committing = false;
    }
  }

  async function submit(): Promise<void> {
    if (busy) return;
    error = '';
    if (binaryPath && !validPath(binaryPath)) {
      error = tr('请填写有效的本机 .exe 绝对路径或清空路径。', 'Enter a valid absolute local .exe path or clear the path.');
      return;
    }
    if (bridgeOn) {
      if (bundledReady && binaryPath === '' && draft.sha256 === '') {
        await apply();
        return;
      }
      if (!inspected) await inspect();
      if (!inspected) return;
      if (!pinned) {
        error = tr('启用前请核对并锁定当前文件的 SHA-256。', 'Verify and pin the current file’s SHA-256 before enabling.');
        return;
      }
    } else if (initialActive) {
      confirmDisable = true;
      return;
    }
    await apply();
  }
</script>

<Dialog open title={tr('oh-my-hysteria 辅核桥接', 'oh-my-hysteria Auxiliary Bridge')} width={620} {busy} backdropClose={false} {onclose}>
  <div class="bridge">
    <div class="line">
      <strong>{tr('启用 OMHY 桥接', 'Enable OMHY bridge')}</strong>
      <Switch checked={bridgeOn} disabled={busy} label={tr('启用 OMHY 桥接', 'Enable OMHY bridge')} onchange={(on) => { bridgeOn = on; error = ''; }} />
    </div>
    {#if bundledReady}
      <div class="details">
        <div class="line full">
          <strong>
            {usingBundled
              ? tr(`内置验证版已自动启用 (${BUNDLED_OMHY_VERSION})`, `Verified Built-in Active (${BUNDLED_OMHY_VERSION})`)
              : bridgeOn
                ? tr(`当前使用自定义可执行文件（可随时恢复内置 ${BUNDLED_OMHY_VERSION}）`, `Using Custom Executable (built-in ${BUNDLED_OMHY_VERSION} available)`)
                : tr(`已禁用内置验证版 (${BUNDLED_OMHY_VERSION})`, `Built-in Verified Binary Disabled (${BUNDLED_OMHY_VERSION})`)}
          </strong>
          {#if !usingBundled}
            <button type="button" class="btn sm" disabled={busy} onclick={resetToBundled}>
              {tr(`恢复内置默认 (${BUNDLED_OMHY_VERSION})`, `Use Built-in (${BUNDLED_OMHY_VERSION})`)}
            </button>
          {/if}
        </div>
        <p>
          {tr(
            `程序目录已检测到通过内置 SHA-256 校验的 oh-my-hysteria ${BUNDLED_OMHY_VERSION}。留空下方自定义路径即可自动启用；如需替换为其他版本，请指定本地 .exe 并锁定其 SHA-256。`,
            `A verified bundled oh-my-hysteria ${BUNDLED_OMHY_VERSION} binary is ready next to Ferry. Leave the custom path empty to use it automatically, or choose a local .exe and pin its SHA-256 to override.`,
          )}
        </p>
      </div>
    {/if}
    <div class="details">
      <p>{tr('仅 oh-my-hysteria 节点按需连接（默认 lazy: true），每次运行最多 16 个。必须锁定 SHA-256。', 'Only oh-my-hysteria nodes connect on demand (lazy: true by default), up to 16 per run. SHA-256 pinning is mandatory.')}</p>
      <p>{tr('临时 YAML 存放在严格 ACL 保护的私有目录，端口就绪即删除。每个进程受 256 MiB Windows Job 沙箱限制，服务模式下还使用低完整性受限令牌。TUN 豁免该进程以防回环。', 'Temporary YAML lives in a private directory with a strict ACL and is deleted when the port is ready. A Windows Job sandbox limits each process to 256 MiB. Service mode also uses a low-integrity restricted token. TUN excludes the process to prevent loops.')}</p>
    </div>
    <label class="field">
      <span class="label">
        {bundledReady
          ? tr('自定义本地可执行文件路径（可选，留空使用内置版本）', 'Custom local executable path (optional; leave empty for built-in)')
          : tr('本机可执行文件的绝对路径', 'Absolute path to the local executable')}
      </span>
      <input class="control mono" name="omhyPath" placeholder="C:\Tools\oh-my-hysteria.exe" autocomplete="off" spellcheck="false" disabled={busy} value={draft.binaryPath} oninput={(event) => changePath(event.currentTarget.value)} />
    </label>
    <div class="line actions">
      {#if hasFileDialogs()}
        <button type="button" class="btn sm" disabled={busy} onclick={() => void inspect(true)}>{tr('浏览…', 'Browse…')}</button>
      {/if}
      <button type="button" class="btn sm" disabled={busy || !binaryPath} onclick={() => void inspect()}>
        {inspecting ? tr('校验中…', 'Checking…') : tr('计算 SHA-256', 'Compute SHA-256')}
      </button>
    </div>
    {#if inspected && !pinned}
      <div class="details">
        <p>{tr('仅计算摘要，未执行文件。请与发布方提供的 SHA-256 核对。', 'Hashed without execution. Compare with the publisher’s SHA-256.')} {formatBytes(inspected.size)}</p>
        <div class="mono selectable digest">{inspected.sha256}</div>
        <button type="button" class="btn sm" disabled={busy} onclick={() => { if (inspected) draft.sha256 = inspected.sha256; error = ''; }}>{tr('锁定此 SHA-256', 'Pin this SHA-256')}</button>
      </div>
    {/if}
    {#if draft.sha256}
      <div>{tr('已锁定的 SHA-256', 'Pinned SHA-256')}<div class="mono selectable digest">{draft.sha256}</div></div>
    {/if}
    <p class="muted">{tr('保存时会一并应用设置页的其他修改。', 'Saving also applies other pending changes in Settings.')}</p>
  </div>
  {#snippet footer()}
    {#if error}<div class="inline-error" role="alert">{error}</div>{/if}
    <button type="button" class="btn" disabled={busy} onclick={onclose}>{tr('取消', 'Cancel')}</button>
    <button type="button" class="btn primary" disabled={busy} onclick={() => void submit()}>{committing ? tr('保存中…', 'Saving…') : tr('保存并应用', 'Save & Apply')}</button>
  {/snippet}
</Dialog>
{#if confirmDisable}
<ConfirmDialog open={confirmDisable} title={tr('禁用 OMHY 桥接？', 'Disable the OMHY bridge?')}
  message={tr('保存后 OMHY 节点将无法连接。原生 Hysteria2 不受影响。', 'Once saved, OMHY nodes will be unavailable. Native Hysteria2 is unaffected.')}
  confirmLabel={tr('确认禁用', 'Disable bridge')} danger {busy} onconfirm={apply} oncancel={() => (confirmDisable = false)} />
{/if}

<style>
  .bridge, .details { display: grid; gap: 12px; min-width: 0; }
  .details { gap: 6px; background: var(--surface-2); border: 1px solid var(--border); border-radius: var(--r); padding: 12px; justify-items: start; }
  .line { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .full { width: 100%; flex-wrap: wrap; }
  .actions { justify-content: flex-end; flex-wrap: wrap; }
  p, .digest { margin: 0; font-size: 12px; line-height: 1.55; color: var(--text-2); }
  .digest { overflow-wrap: anywhere; }
  .inline-error { flex-basis: 100%; max-height: 20vh; overflow: auto; overflow-wrap: anywhere; }
</style>
