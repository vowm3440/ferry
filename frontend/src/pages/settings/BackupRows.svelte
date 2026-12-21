<script lang="ts">
  import {
    CAP_BACKUP,
    CAP_BACKUP_PORTABLE,
    CAP_DIAGNOSTICS,
    CAP_SYSTEM_TOOLS,
    hasFileDialogs,
    messageOfError,
    pickOpenFile,
    pickSaveFile,
  } from '../../lib/api';
  import ConfirmDialog from '../../lib/components/ConfirmDialog.svelte';
  import Dialog from '../../lib/components/Dialog.svelte';
  import { i18n, tr } from '../../lib/i18n/index.svelte';
  import { caps } from '../../lib/stores/caps.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import { core } from '../../lib/stores/core.svelte';
  import { system } from '../../lib/stores/system.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import {
    backupFilename,
    backupKinds,
    diagnosticsContains,
    diagnosticsExcludes,
    diagnosticsFilename,
    diagnosticsKinds,
    fileActionBlock,
    restoreReplaces,
  } from '../../lib/system-view';
  import { reloadAll } from './reload-all';
  import SettingRow from './SettingRow.svelte';

  type Action = 'backup' | 'portable' | 'restore' | 'diagnostics';

  const dialogs = hasFileDialogs();

  /** 各行最近一次失败的说明（后端原文），下次操作开始时清掉。 */
  let errors = $state.raw<Readonly<Record<Action, string>>>({ backup: '', portable: '', restore: '', diagnostics: '' });
  /** 已选好、等待确认的备份文件；非 null 时显示确认框。 */
  let restorePath = $state<string | null>(null);
  let restoreFormat = $state<'dpapi' | 'portable'>('dpapi');
  let restorePass = $state('');
  let restoreModalError = $state('');
  let portableExportOpen = $state(false);
  let exportPass = $state('');
  let exportPassConfirm = $state('');
  let exportPassError = $state('');
  let diagnosticsOpen = $state(false);
  /** 系统的文件选择框正开着。 */
  let picking = $state(false);

  const backupBlock = $derived((void i18n.locale, fileActionBlock({ capsLoaded: caps.loaded, capable: caps.has(CAP_BACKUP), dialogs })));
  const portableCapable = $derived(caps.has(CAP_BACKUP_PORTABLE));
  const diagnosticsBlock = $derived((void i18n.locale, fileActionBlock({ capsLoaded: caps.loaded, capable: caps.has(CAP_DIAGNOSTICS), dialogs })));
  const replacesList = $derived((void i18n.locale, restoreReplaces()));
  const diagContains = $derived((void i18n.locale, diagnosticsContains()));
  const diagExcludes = $derived((void i18n.locale, diagnosticsExcludes()));
  const canTools = $derived(caps.has(CAP_SYSTEM_TOOLS));
  const busy = $derived(picking || system.task !== '');

  async function openDir(kind: 'config' | 'log'): Promise<void> {
    const backend = connection.backend;
    if (backend === null) return;
    try {
      await (kind === 'config' ? backend.openConfigDir() : backend.openLogDir());
    } catch (cause: unknown) {
      toasts.error(messageOfError(cause));
    }
  }

  function setError(action: Action, message: string): void {
    errors = { ...errors, [action]: message };
  }

  /** 打开系统的文件选择框；取消返回 null，出错时把说明记到对应的行上。 */
  async function pick(action: Action, open: () => Promise<string | null>): Promise<string | null> {
    picking = true;
    try {
      return await open();
    } catch (error: unknown) {
      setError(action, messageOfError(error));
      return null;
    } finally {
      picking = false;
    }
  }

  async function exportBackup(): Promise<void> {
    if (busy) return;
    setError('backup', '');
    const path = await pick('backup', () =>
      pickSaveFile({ title: tr('导出本机备份', 'Export Local Backup'), filename: backupFilename(Date.now()), kinds: [...backupKinds()] }),
    );
    if (path === null) return;
    const result = await system.exportBackup(path);
    if (result.ok) toasts.ok(tr(`备份已导出：${path}`, `Backup exported: ${path}`));
    else setError('backup', result.message);
  }

  function openPortableExport(): void {
    if (busy) return;
    setError('portable', '');
    exportPass = '';
    exportPassConfirm = '';
    exportPassError = '';
    portableExportOpen = true;
  }

  async function confirmPortableExport(): Promise<void> {
    exportPassError = '';
    if (exportPass.length < 8) {
      exportPassError = tr('口令长度至少 8 位字符', 'Passphrase must be at least 8 characters');
      return;
    }
    if (exportPass !== exportPassConfirm) {
      exportPassError = tr('两次输入的口令不一致', 'Passphrases do not match');
      return;
    }
    const pass = exportPass;
    portableExportOpen = false;
    exportPass = '';
    exportPassConfirm = '';
    const path = await pick('portable', () =>
      pickSaveFile({
        title: tr('导出跨机加密备份', 'Export Portable Encrypted Backup'),
        filename: backupFilename(Date.now()),
        kinds: [...backupKinds()],
      }),
    );
    if (path === null) return;
    const result = await system.exportPortableBackup(path, pass);
    if (result.ok) toasts.ok(tr(`跨机加密备份已导出：${path}`, `Portable backup exported: ${path}`));
    else setError('portable', result.message);
  }

  async function chooseRestore(): Promise<void> {
    if (busy) return;
    setError('restore', '');
    const selected = await pick('restore', () => pickOpenFile({ title: tr('选择备份文件', 'Select Backup File'), kinds: [...backupKinds()] }));
    if (selected === null) return;
    restorePass = '';
    restoreModalError = '';
    restoreFormat = 'dpapi';
    const backend = connection.backend;
    if (backend !== null && portableCapable) {
      try {
        const info = await backend.inspectBackup(selected);
        if (info.format === 'portable') restoreFormat = 'portable';
      } catch (cause: unknown) {
        setError('restore', messageOfError(cause));
        return;
      }
    }
    restorePath = selected;
  }

  async function restore(): Promise<void> {
    const path = restorePath;
    if (path === null || system.task !== '') return;
    if (restoreFormat === 'portable' && restorePass === '') {
      restoreModalError = tr('请输入解密口令', 'Enter backup passphrase');
      return;
    }
    restoreModalError = '';
    const pass = restorePass;
    restorePass = '';
    const result =
      restoreFormat === 'portable'
        ? await system.restorePortableBackup(path, pass)
        : await system.restoreBackup(path);
    if (!result.ok) {
      setError('restore', result.message);
      if (restoreFormat === 'portable') {
        // 跨机口令备份失败时保留所选文件与弹窗，内联提示错误，用户可直接重输口令。
        restoreModalError = result.message;
      } else {
        restorePath = null;
        restoreModalError = '';
        await reloadAll();
      }
      return;
    }
    restorePath = null;
    restoreModalError = '';
    await reloadAll();
    toasts.ok(tr('已从备份恢复', 'Restored from backup'));
  }

  async function exportDiagnostics(): Promise<void> {
    diagnosticsOpen = false;
    if (busy) return;
    setError('diagnostics', '');
    const path = await pick('diagnostics', () =>
      pickSaveFile({
        title: tr('导出诊断包', 'Export Diagnostics'),
        filename: diagnosticsFilename(Date.now()),
        kinds: [...diagnosticsKinds()],
      }),
    );
    if (path === null) return;
    const result = await system.exportDiagnostics(path);
    if (result.ok) toasts.ok(tr(`诊断包已导出：${path}`, `Diagnostics exported: ${path}`));
    else setError('diagnostics', result.message);
  }
</script>

{#if portableCapable}
  <SettingRow
    title={tr('跨机加密备份（推荐）', 'Portable Encrypted Backup')}
    desc={tr('使用 Argon2id + AES-256-GCM 口令加密，可在不同 Windows 设备间安全迁移完整配置', 'Encrypted with Argon2id + AES-256-GCM passphrase; transferable across Windows machines')}
    tag={backupBlock}
    error={errors.portable}
  >
    <button type="button" class="btn primary" data-action="backup-export-portable" disabled={backupBlock !== ''} aria-disabled={busy} onclick={openPortableExport}>
      {system.task === 'backup' ? tr('正在导出…', 'Exporting…') : tr('导出跨机备份…', 'Export Portable…')}
    </button>
  </SettingRow>
{/if}
<SettingRow
  title={tr('导出本机备份（DPAPI）', 'Export Local Backup (DPAPI)')}
  desc={tr('绑定当前 Windows 账户，无需输入口令', 'Bound to current Windows account, no passphrase needed')}
  tag={backupBlock}
  error={errors.backup}
>
  <button type="button" class="btn" data-action="backup-export" disabled={backupBlock !== ''} aria-disabled={busy} onclick={() => void exportBackup()}>
    {system.task === 'backup' ? tr('正在导出…', 'Exporting…') : tr('导出备份…', 'Export Backup…')}
  </button>
</SettingRow>
<SettingRow
  title={tr('从备份恢复', 'Restore from Backup')}
  desc={tr('自动识别跨机口令备份与本机 DPAPI 备份，恢复前自动留存快照', 'Auto-detects portable passphrase and local DPAPI backups; snapshots before restoring')}
  tag={backupBlock}
  error={errors.restore}
>
  <button type="button" class="btn" data-action="backup-restore" disabled={backupBlock !== ''} aria-disabled={busy} onclick={() => void chooseRestore()}>
    {system.task === 'restore' ? tr('正在恢复…', 'Restoring…') : tr('从备份恢复…', 'Restore Backup…')}
  </button>
</SettingRow>
<SettingRow title={tr('导出诊断包', 'Export Diagnostics')} tag={diagnosticsBlock} error={errors.diagnostics}>
  <button
    type="button"
    class="btn"
    data-action="diagnostics-export"
    disabled={diagnosticsBlock !== ''}
    aria-disabled={busy}
    onclick={() => {
      if (!busy) diagnosticsOpen = true;
    }}
  >
    {system.task === 'diagnostics' ? tr('正在导出…', 'Exporting…') : tr('导出诊断包…', 'Export Diagnostics…')}
  </button>
</SettingRow>
{#if canTools}
  <SettingRow title={tr('本地数据目录', 'Local Data Folders')}>
    <div class="dir-actions">
      <button type="button" class="btn sm" onclick={() => void openDir('config')}>{tr('配置目录', 'Config Dir')}</button>
      <button type="button" class="btn sm" onclick={() => void openDir('log')}>{tr('日志目录', 'Log Dir')}</button>
    </div>
  </SettingRow>
{/if}

<Dialog
  open={portableExportOpen}
  title={tr('设置跨机备份口令', 'Set Portable Backup Passphrase')}
  onclose={() => {
    portableExportOpen = false;
    exportPass = '';
    exportPassConfirm = '';
  }}
>
  <div class="pass-form">
    <p class="lead">
      {tr('请设置至少 8 位口令。口令不会被记录或保存，遗忘后将无法解密备份文件。', 'Enter a passphrase of at least 8 characters. It is never logged or stored; losing it means the backup cannot be recovered.')}
    </p>
    <label class="input">
      <input type="password" autocomplete="new-password" placeholder={tr('输入加密口令（至少 8 位）', 'Passphrase (min 8 chars)')} bind:value={exportPass} />
    </label>
    <label class="input">
      <input type="password" autocomplete="new-password" placeholder={tr('再次确认加密口令', 'Confirm passphrase')} bind:value={exportPassConfirm} />
    </label>
    {#if exportPassError !== ''}
      <p class="err-text" role="alert">{exportPassError}</p>
    {/if}
    <div class="dialog-foot">
      <button type="button" class="btn" onclick={() => (portableExportOpen = false)}>{tr('取消', 'Cancel')}</button>
      <button type="button" class="btn primary" onclick={() => void confirmPortableExport()}>{tr('选择保存位置', 'Choose Save Location')}</button>
    </div>
  </div>
</Dialog>

{#if restorePath !== null}
<ConfirmDialog
  open={restorePath !== null}
  title={restoreFormat === 'portable' ? tr('从跨机加密备份恢复', 'Restore Portable Encrypted Backup') : tr('从备份恢复', 'Restore from Backup')}
  confirmLabel={tr('替换并恢复', 'Replace & Restore')}
  busyLabel={tr('正在恢复…', 'Restoring…')}
  danger
  busy={system.task === 'restore'}
  onconfirm={() => void restore()}
  oncancel={() => {
    restorePath = null;
    restorePass = '';
    restoreModalError = '';
  }}
>
  <p class="lead">{tr('恢复会用备份里的内容替换当前的：', 'Restoring will overwrite your current:')}</p>
  <ul class="list">
    {#each replacesList as item (item)}
      <li>{item}</li>
    {/each}
  </ul>
  {#if restoreFormat === 'portable'}
    <div class="pass-wrap">
      <label class="input" class:invalid={restoreModalError !== ''}>
        <input
          type="password"
          autocomplete="off"
          placeholder={tr('输入此跨机备份的解密口令', 'Enter backup passphrase')}
          bind:value={restorePass}
          oninput={() => (restoreModalError = '')}
        />
      </label>
    </div>
  {/if}
  {#if restoreModalError !== ''}
    <p class="err-text" role="alert">{restoreModalError}</p>
  {/if}
  <p class="lead">
    {core.running
      ? tr('当前的内容不会保留，此操作无法撤销。内核正在运行，恢复后会自动重启，现有连接会中断。', 'Current data will not be kept and this cannot be undone. Running core will restart and drop active connections.')
      : tr('当前的内容不会保留，此操作无法撤销。', 'Current data will not be kept and this cannot be undone.')}
  </p>
  <p class="path mono selectable">{restorePath ?? ''}</p>
</ConfirmDialog>
{/if}

{#if diagnosticsOpen}
<ConfirmDialog
  open={diagnosticsOpen}
  title={tr('导出诊断包', 'Export Diagnostics')}
  confirmLabel={tr('选择保存位置', 'Choose Save Location')}
  onconfirm={() => void exportDiagnostics()}
  oncancel={() => (diagnosticsOpen = false)}
>
  <p class="lead">{tr('诊断包是一个未加密的 JSON 文件，只包含：', 'Diagnostics bundle is an unencrypted JSON file containing only:')}</p>
  <ul class="list">
    {#each diagContains as item (item)}
      <li>{item}</li>
    {/each}
  </ul>
  <p class="lead">{diagExcludes}</p>
</ConfirmDialog>
{/if}

<style>
  .lead {
    margin: 0;
    color: var(--text-2);
    line-height: 1.6;
  }

  .list {
    margin: 6px 0 10px;
    padding-left: 20px;
    color: var(--text);
    line-height: 1.7;
  }

  .path {
    margin: 10px 0 0;
    padding: 8px 10px;
    border-radius: var(--r);
    background: var(--surface-2);
    border: 1px solid var(--border);
    font-size: 12px;
    overflow-wrap: anywhere;
  }

  .dir-actions {
    display: flex;
    gap: 8px;
  }

  .pass-form {
    display: grid;
    gap: 10px;
  }

  .pass-wrap {
    margin: 8px 0;
  }

  .err-text {
    margin: 0;
    font-size: 12.5px;
    color: var(--err);
  }

  .dialog-foot {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 4px;
  }
</style>
