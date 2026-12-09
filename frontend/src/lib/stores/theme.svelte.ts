/*
 * 主题。保存在前端本地（localStorage['ferry.theme']），与 index.html 里的
 * 首屏脚本共用同一个键，避免启动时闪烁。
 *
 * 桌面端使用启动偏好；SettingsStore 负责串行持久化并在后端拒绝时恢复已确认的主题。
 */

import { tr } from '../i18n/index.svelte';

export type ThemeChoice = 'system' | 'dark' | 'light';
export type ResolvedTheme = 'dark' | 'light';

const STORAGE_KEY = 'ferry.theme';
const DARK_QUERY = '(prefers-color-scheme: dark)';

export const THEME_OPTIONS: ReadonlyArray<{ value: ThemeChoice; label: string }> = [
  { value: 'system', label: '跟随系统' },
  { value: 'light', label: '浅色' },
  { value: 'dark', label: '深色' },
];

export function themeOptions(): ReadonlyArray<{ value: ThemeChoice; label: string }> {
  return [
    { value: 'system', label: tr('跟随系统', 'System') },
    { value: 'light', label: tr('浅色', 'Light') },
    { value: 'dark', label: tr('深色', 'Dark') },
  ];
}

export function isThemeChoice(value: string): value is ThemeChoice {
  return value === 'system' || value === 'dark' || value === 'light';
}

interface FerryBootPrefs {
  readonly theme?: string;
  readonly language?: string;
}

function readBootPrefs(): FerryBootPrefs | null {
  if (typeof window === 'undefined') return null;
  const boot = (window as unknown as { __FERRY_BOOT__?: FerryBootPrefs }).__FERRY_BOOT__;
  return boot && typeof boot === 'object' ? boot : null;
}

function readStored(): ThemeChoice {
  const boot = readBootPrefs();
  if (boot !== null) {
    return typeof boot.theme === 'string' && isThemeChoice(boot.theme) ? boot.theme : 'system';
  }
  try {
    const stored = window.localStorage.getItem(STORAGE_KEY) ?? '';
    return isThemeChoice(stored) ? stored : 'system';
  } catch {
    return 'system';
  }
}

function writeStored(choice: ThemeChoice): void {
  // 桌面端由 Go 侧 /theme-init.js 与 Settings.SetTheme 持久化，不触碰 localStorage 以避免启动 StorageService 进程。
  if (readBootPrefs() !== null) return;
  try {
    window.localStorage.setItem(STORAGE_KEY, choice);
  } catch {
    // 本地存储不可用（例如被策略禁用）时只影响下次启动的初始主题。
  }
}

function readSystem(): ResolvedTheme {
  return window.matchMedia(DARK_QUERY).matches ? 'dark' : 'light';
}

class ThemeStore {
  choice = $state<ThemeChoice>(readStored());
  system = $state<ResolvedTheme>(readSystem());
  resolved = $derived<ResolvedTheme>(this.choice === 'system' ? this.system : this.choice);

  constructor() {
    window.matchMedia(DARK_QUERY).addEventListener('change', (event) => {
      this.system = event.matches ? 'dark' : 'light';
      this.#apply();
    });
    this.#apply();
  }

  #apply(): void {
    document.documentElement.dataset.theme = this.resolved;
  }

  set(choice: ThemeChoice): void {
    this.choice = choice;
    writeStored(choice);
    this.#apply();
  }

  syncFromBackend(value: string): void {
    if (readBootPrefs() === null) return;
    if (isThemeChoice(value) && value !== this.choice) {
      this.choice = value;
      this.#apply();
    }
  }

}

export const theme = new ThemeStore();
