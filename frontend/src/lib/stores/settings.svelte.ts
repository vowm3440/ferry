/*
 * Settings.Get 提供页面草稿的完整基准。切换主题/语言即时预览，持久化失败时恢复最近确认的选择。
 * 同一后端的偏好写入、整页保存与重新读取按调用顺序执行。
 */
import { cloneSettings, hasDesktopBridge, messageOfError, type Backend, type SettingsValue } from '../api';
import { i18n, isLocale, tr, type Locale } from '../i18n/index.svelte';
import { SUCCESS, failure, failureMessage, type ActionResult } from '../result';
import { isThemeChoice, theme, type ThemeChoice } from './theme.svelte';
import { toasts } from './toasts.svelte';

interface Preferences {
  theme: ThemeChoice;
  language: Locale;
}

interface SettingsSession {
  backend: Backend;
  tail: Promise<unknown>;
  confirmed: Preferences;
  latest: Partial<Record<keyof Preferences, symbol>>;
}

const notConnected = () => tr('未连接到桌面后端', 'Not connected to desktop backend');

class SettingsStore {
  value = $state.raw<SettingsValue | null>(null);
  /** 完整快照更新或断开连接时才重建页面草稿。 */
  revision = $state(0);
  loading = $state(false);
  saving = $state(false);
  error = $state('');
  #session: SettingsSession | null = null;

  attach(backend: Backend): Promise<void> {
    if (this.#session !== null) this.detach();
    this.#session = {
      backend,
      tail: Promise.resolve(),
      confirmed: { language: i18n.locale, theme: theme.choice },
      latest: {},
    };
    return this.load();
  }

  detach(): void {
    const session = this.#session;
    if (session?.latest.theme) theme.set(session.confirmed.theme);
    if (session?.latest.language) i18n.set(session.confirmed.language);
    this.#session = null;
    this.value = null;
    this.revision++;
    this.loading = false;
    this.saving = false;
    this.error = '';
  }

  #enqueue<T>(session: SettingsSession, run: () => Promise<T>): Promise<T> {
    const result = session.tail.then(run);
    session.tail = result.catch(() => undefined);
    return result;
  }

  load(): Promise<void> {
    const session = this.#session;
    if (session === null) return Promise.resolve();
    return this.#enqueue(session, () => this.#read(session));
  }

  async #read(session: SettingsSession): Promise<void> {
    if (this.#session !== session) return;
    this.loading = true;
    try {
      const value = await session.backend.settingsGet();
      if (this.#session !== session) return;
      this.value = value;
      this.revision++;
      if (isLocale(value.language)) session.confirmed.language = value.language;
      if (isThemeChoice(value.theme)) session.confirmed.theme = value.theme;
      if (!session.latest.language) i18n.syncFromBackend(value.language);
      if (!session.latest.theme) theme.syncFromBackend(value.theme);
      this.error = '';
    } catch (error: unknown) {
      if (this.#session === session) this.error = messageOfError(error);
    } finally {
      if (this.#session === session) this.loading = false;
    }
  }

  async save(next: SettingsValue): Promise<ActionResult> {
    const session = this.#session;
    if (session === null) return failureMessage(notConnected());
    if (this.saving) return failureMessage(tr('正在保存，请稍候', 'Saving; please wait'));
    const draft = cloneSettings(next);
    this.saving = true;
    return this.#enqueue(session, async () => {
      if (this.#session !== session) return failureMessage(notConnected());
      try {
        // 较早的偏好已经确认，较晚的点击会在这次保存后单独写入。
        await session.backend.settingsSet({ ...draft, ...session.confirmed });
        await this.#read(session);
        return this.#session === session ? SUCCESS : failureMessage(notConnected());
      } catch (error: unknown) {
        return failure(error);
      } finally {
        if (this.#session === session) this.saving = false;
      }
    });
  }

  setLanguage(language: Locale): Promise<ActionResult> {
    return this.#setPreference('language', language, (next) => i18n.set(next), (backend) => backend.settingsSetLanguage(language));
  }

  setTheme(choice: ThemeChoice): Promise<ActionResult> {
    return this.#setPreference('theme', choice, (next) => theme.set(next), (backend) => backend.settingsSetTheme(choice));
  }

  #setPreference<K extends keyof Preferences>(
    key: K,
    next: Preferences[K],
    apply: (choice: Preferences[K]) => void,
    write: (backend: Backend) => Promise<void>,
  ): Promise<ActionResult> {
    const session = this.#session;
    if (session === null && hasDesktopBridge()) {
      const message = notConnected();
      toasts.error(message);
      return Promise.resolve(failureMessage(message));
    }
    apply(next);
    if (session === null) return Promise.resolve(SUCCESS);
    const intent = Symbol(key);
    session.latest[key] = intent;
    return this.#enqueue(session, async () => {
      if (this.#session !== session) return failureMessage(notConnected());
      try {
        await write(session.backend);
        if (this.#session !== session) return failureMessage(notConnected());
        session.confirmed[key] = next;
        if (this.value !== null) this.value = { ...this.value, [key]: next };
        return SUCCESS;
      } catch (cause: unknown) {
        if (this.#session !== session) return failureMessage(notConnected());
        if (session.latest[key] === intent) apply(session.confirmed[key]);
        const detail = messageOfError(cause);
        toasts.error(key === 'theme'
          ? tr(`主题未保存：${detail}`, `Theme could not be saved: ${detail}`)
          : tr(`语言未保存：${detail}`, `Language could not be saved: ${detail}`));
        return failureMessage(detail);
      } finally {
        if (session.latest[key] === intent) delete session.latest[key];
      }
    });
  }
}

export const settings = new SettingsStore();
