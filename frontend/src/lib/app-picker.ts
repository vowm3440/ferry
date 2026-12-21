import type { Group, NodeList } from './api/types';
import type { Rule } from './api/types-rules';
import { DEFAULT_TARGET_ID } from './api/types-rules';
import { t } from './i18n/locale';
import type { RunningApp } from './api/types-inspect';

export type AppMatchMode = 'name' | 'path';
export type AppRuleAction = 'default' | 'group' | 'node' | 'direct' | 'block';

export function filterRunningApps(apps: readonly RunningApp[], query: string): RunningApp[] {
  const needle = query.trim().toLocaleLowerCase();
  return apps
    .filter((app) => needle === '' || [app.name, app.title, app.productName, app.path].some((value) => value.toLocaleLowerCase().includes(needle)))
    .sort((left, right) => Number(right.hasWindow) - Number(left.hasWindow) || left.name.localeCompare(right.name) || left.path.localeCompare(right.path));
}

function normalizedPath(path: string): string {
  return path.replaceAll('/', '\\').replace(/\\+/g, '\\').toLocaleLowerCase();
}

export function sameNamePaths(apps: readonly RunningApp[], name: string): RunningApp[] {
  const expected = name.trim().toLocaleLowerCase();
  const unique = new Map<string, RunningApp>();
  for (const app of apps) {
    if (app.name.toLocaleLowerCase() !== expected || app.path.trim() === '') continue;
    unique.set(normalizedPath(app.path), app);
  }
  return [...unique.values()];
}

export function appMatcher(app: RunningApp | null, mode: AppMatchMode): string {
  if (app === null) return '';
  if (mode === 'name') return app.name.trim();
  return app.path.trim().replaceAll('/', '\\').replace(/\\+/g, '\\');
}

export function appRuleDraft(app: string, action: AppRuleAction, targetId = ''): Rule | null {
  const matcher = app.trim();
  if (matcher === '') return null;
  const name = matcher.split(/[\\/]/).findLast((part) => part !== '') ?? matcher;
  const base: Rule = {
    id: '',
    name: t(`应用：${name}`, `App: ${name}`),
    enabled: true,
    apps: [matcher],
    hosts: [],
    ports: [],
    network: 'any',
    action: action === 'direct' ? 'direct' : action === 'block' ? 'block' : 'proxy',
    resolveBefore: true,
  };
  if (action === 'direct' || action === 'block') return base;
  const selectedTarget = action === 'default' ? DEFAULT_TARGET_ID : targetId.trim();
  return selectedTarget === '' ? null : { ...base, targetId: selectedTarget };
}

export interface TargetSelectOptions {
  readonly groups: readonly { readonly value: string; readonly label: string }[];
  readonly nodes: readonly { readonly value: string; readonly label: string }[];
}

export function proxyTargetOptions(list: Pick<NodeList, 'groups' | 'nodes'>): TargetSelectOptions {
  return {
    groups: list.groups.filter((group) => group.id !== DEFAULT_TARGET_ID).map((group) => ({ value: group.id, label: group.name })),
    nodes: list.nodes.map((node) => ({ value: node.id, label: node.name })),
  };
}

export function defaultProxyGroup(groups: readonly Group[]): Group | undefined {
  return groups.find((group) => group.id === DEFAULT_TARGET_ID);
}
