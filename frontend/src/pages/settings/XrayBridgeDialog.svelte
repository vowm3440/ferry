<script lang="ts">
  import {
    hasFileDialogs,
    messageOfError,
    pickOpenFile,
    type SettingsValue,
    type XrayBinaryInfo,
    type XrayBridgeConfig,
  } from '../../lib/api';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import Switch from '../../lib/components/Switch.svelte';
  import { formatBytes } from '../../lib/format';
  import { tr } from '../../lib/i18n/index.svelte';
  import { connection } from '../../lib/stores/connection.svelte';

  interface Props {
    open: boolean;
    value: SettingsValue;
    disabled: boolean;
    onChange: (next: SettingsValue) => void;
    onCommit?: (next: SettingsValue) => Promise<boolean>;
    onclose: () => void;
  }

  let { open, value, disabled, onChange, onCommit, onclose }: Props = $props();

  let inspecting = $state(false);
  let inspected = $state.raw<XrayBinaryInfo | null>(null);
  let error = $state('');

  const cfg = $derived<XrayBridgeConfig>(value.xrayBridge ?? { enabled: false, binaryPath: '', sha256: '' });
  const hashValid = $derived(/^[0-9a-fA-F]{64}$/.test(cfg.sha256.trim()));
  const canPick = $derived(hasFileDialogs());

  function updateBridge(patch: Partial<XrayBridgeConfig>): void {
    error = '';
    onChange({
      ...value,
      xrayBridge: { ...cfg, ...patch },
    });
  }

  async function inspectPath(path: string): Promise<void> {
    const backend = connection.backend;
    const trimmed = path.trim();
    if (backend === null || trimmed === '' || inspecting) return;
    inspecting = true;
    error = '';
    try {
      inspected = await backend.inspectXrayBinary(trimmed);
    } catch (cause: unknown) {
      inspected = null;
      error = messageOfError(cause);
    } finally {
      inspecting = false;
    }
  }

  async function pickBinary(): Promise<void> {
    if (!canPick || disabled) return;
    try {
      const picked = await pickOpenFile({
        title: tr('选择本机 xray.exe 可执行文件', 'Select Local xray.exe Binary'),
        kinds: [{ name: tr('可执行文件 (*.exe)', 'Executable (*.exe)'), pattern: '*.exe' }],
      });
      if (picked === null) return;
      updateBridge({ binaryPath: picked });
      await inspectPath(picked);
    } catch (cause: unknown) {
      error = messageOfError(cause);
    }
  }

  function pinInspectedHash(): void {
    if (inspected === null || inspected.sha256 === '') return;
    updateBridge({ binaryPath: inspected.path, sha256: inspected.sha256 });
  }

  async function save(): Promise<void> {
    error = '';
    if (cfg.enabled) {
      if (cfg.binaryPath.trim() === '') {
        error = tr('启用桥接前请先选择本机 xray.exe 绝对路径', 'Select a local xray.exe absolute path before enabling');
        return;
      }
      if (!hashValid) {
        error = tr('启用桥接前必须锁定有效的 64 位 SHA-256 哈希', 'Pin a valid 64-hex SHA-256 digest before enabling');
        return;
      }
    }
    if (onCommit === undefined || (await onCommit(value))) {
      onclose();
    }
  }
</script>

<Dialog {open} title={tr('Xray-core 辅核桥接（沙箱 + SHA-256 锁定）', 'Xray-core Auxiliary Bridge (Sandboxed & SHA-256 Pinned)')} width={620} onclose={onclose}>
  <div class="xray-wrap">
    <div class="sec-box">
      <Icon name="shield" size={16} />
      <div>
        <b>{tr('最小权限安全边界', 'Least-Privilege Security Boundary')}</b>
        <p class="muted">
          {tr(
            '仅在节点使用 XHTTP / SplitHTTP 或 VLESS-Encryption 时按需启动本机 xray.exe：强制常时 SHA-256 校验、配置与随机凭据仅经 stdin 管道传输（不落盘）、仅监听 127.0.0.1 鉴权 SOCKS5、并通过 Windows Job Object 禁止派生子进程与隔离剪贴板/桌面；所有 TUN、FakeIP 与规则分流仍由 sing-box 主核统一接管。',
            'Launched on-demand only for XHTTP / VLESS-Encryption nodes: mandatory constant-time SHA-256 check, stdin-only config (no credentials on disk), authenticated 127.0.0.1 SOCKS5, and Windows Job Object sandbox blocking child process spawning & UI access. sing-box keeps 100% control over TUN, DNS, and routing.',
          )}
        </p>
      </div>
    </div>

    <div class="toggle-row">
      <span>
        <b>{tr('启用 Xray 辅核桥接', 'Enable Xray Auxiliary Bridge')}</b>
        <small class="muted">{tr('关闭时含 XHTTP 节点的混合订阅仍可正常导入和启动，仅 XHTTP 节点暂不可拨号', 'When disabled, mixed subscriptions still start normally while XHTTP nodes stay inactive')}</small>
      </span>
      <Switch
        checked={cfg.enabled}
        label={tr('启用 Xray 辅核桥接', 'Enable Xray Auxiliary Bridge')}
        {disabled}
        onchange={(next: boolean) => updateBridge({ enabled: next })}
      />
    </div>

    <label class="field">
      <span class="label">{tr('本机 xray.exe 路径（绝对路径，禁止 UNC/符号链接）', 'Local xray.exe Path (Absolute path, no UNC/symlinks)')}</span>
      <div class="path-row">
        <input
          class="control mono grow"
          type="text"
          autocomplete="off"
          spellcheck="false"
          placeholder="C:\Tools\xray\xray.exe"
          {disabled}
          value={cfg.binaryPath}
          oninput={(e) => updateBridge({ binaryPath: e.currentTarget.value })}
        />
        {#if canPick}
          <button type="button" class="btn sm" {disabled} onclick={() => void pickBinary()}>
            {tr('浏览…', 'Browse…')}
          </button>
        {/if}
        <button type="button" class="btn sm" disabled={disabled || inspecting || cfg.binaryPath.trim() === ''} onclick={() => void inspectPath(cfg.binaryPath)}>
          {inspecting ? tr('校验中…', 'Hashing…') : tr('计算 SHA-256', 'Compute SHA-256')}
        </button>
      </div>
    </label>

    {#if inspected !== null}
      <div class="hash-card">
        <div class="hash-head">
          <span class="pill ok">{tr('零执行校验完成', 'Hashed without executing')}</span>
          <span class="muted num">{formatBytes(inspected.size)}</span>
          <button type="button" class="btn sm primary pin-btn" {disabled} onclick={pinInspectedHash}>
            <Icon name="lock" size={13} />{tr('锁定此 SHA-256', 'Pin This SHA-256')}
          </button>
        </div>
        <div class="mono hash-val selectable">{inspected.sha256}</div>
      </div>
    {/if}

    <label class="field">
      <span class="label">{tr('已锁定的 SHA-256（64 位十六进制，可与 XTLS 官方发布页核对）', 'Pinned SHA-256 (64 hex chars; verify against official XTLS release)')}</span>
      <input
        class="control mono"
        type="text"
        autocomplete="off"
        spellcheck="false"
        placeholder={tr('64 位小写或大写十六进制 SHA-256 哈希', '64-character hex SHA-256 digest')}
        {disabled}
        value={cfg.sha256}
        oninput={(e) => updateBridge({ sha256: e.currentTarget.value })}
      />
    </label>

    {#if error !== ''}
      <div class="inline-error" role="alert"><Icon name="alert" /><span>{error}</span></div>
    {/if}
  </div>

  {#snippet footer()}
    <button type="button" class="btn" {disabled} onclick={onclose}>{tr('取消', 'Cancel')}</button>
    <button type="button" class="btn primary" {disabled} onclick={() => void save()}>
      {disabled ? tr('保存中…', 'Saving…') : tr('保存并应用', 'Save & Apply')}
    </button>
  {/snippet}
</Dialog>

<style>
  .xray-wrap {
    display: grid;
    gap: 12px;
  }

  .sec-box {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 10px 12px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
    font-size: 12.5px;
  }

  .sec-box b {
    display: block;
    font-weight: 500;
  }

  .sec-box p {
    margin: 4px 0 0;
    font-size: 12px;
    line-height: 1.5;
  }

  .toggle-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 8px 10px;
    border-radius: var(--r);
    background: var(--muted-soft);
  }

  .toggle-row b {
    display: block;
    font-size: 13px;
    font-weight: 500;
  }

  .toggle-row small {
    display: block;
    font-size: 12px;
  }

  .path-row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }

  .grow {
    flex: 1 1 220px;
    min-width: 180px;
  }

  .hash-card {
    display: grid;
    gap: 6px;
    padding: 8px 10px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid color-mix(in srgb, var(--ok) 40%, transparent);
  }

  .hash-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    font-size: 12px;
  }

  .pin-btn {
    margin-left: auto;
  }

  .hash-val {
    font-size: 11.5px;
    word-break: break-all;
    color: var(--text-2);
  }
</style>
