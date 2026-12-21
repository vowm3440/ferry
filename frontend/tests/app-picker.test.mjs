import assert from 'node:assert/strict';
import { test } from 'node:test';
import { appMatcher, appRuleDraft, filterRunningApps, sameNamePaths, proxyTargetOptions } from '../src/lib/app-picker.ts';

const apps = [
  { name: 'code.exe', path: 'D:/Portable/Code/code.exe', title: 'Workspace Two', productName: 'Code Portable', pidCount: 2, hasWindow: false },
  { name: 'chrome.exe', path: 'C:/Apps/Chrome/chrome.exe', title: 'Browser Window', productName: 'Google Chrome', pidCount: 8, hasWindow: true },
  { name: 'code.exe', path: 'C:/Apps/Code/code.exe', title: 'Workspace One', productName: 'Visual Studio Code', pidCount: 4, hasWindow: true },
];

test('running apps filter searchable fields and put windowed apps first without mutation', () => {
  assert.equal(filterRunningApps(apps, ' CHROME ')[0].name, 'chrome.exe');
  assert.equal(filterRunningApps(apps, 'workspace one')[0].path, apps[2].path);
  assert.equal(filterRunningApps(apps, 'portable')[0].path, apps[0].path);
  assert.equal(filterRunningApps(apps, 'visual studio')[0].path, apps[2].path);
  assert.deepEqual(filterRunningApps(apps, '').map((app) => app.hasWindow), [true, true, false]);
  assert.equal(apps[0].hasWindow, false);
});

test('same-name ambiguity compares normalized case-insensitive paths', () => {
  assert.equal(sameNamePaths(apps, 'CODE.EXE').length, 2);
  assert.equal(sameNamePaths(apps, 'code').length, 0);
  assert.equal(sameNamePaths([...apps, { ...apps[2], path: 'c:\\apps\\code\\CODE.EXE' }], 'code.exe').length, 2);
  assert.equal(appMatcher(null, 'path'), '');
  assert.equal(appMatcher(apps[2], 'path'), 'C:\\Apps\\Code\\code.exe');
  assert.equal(appMatcher(apps[2], 'name'), 'code.exe');
  assert.equal(appMatcher({ ...apps[2], path: '' }, 'path'), '');
});

test('app binding drafts cover default, group, node, direct and block', () => {
  assert.equal(appRuleDraft('', 'default', ''), null);
  assert.equal(appRuleDraft('chrome.exe', 'node', ''), null);
  assert.equal(appRuleDraft('chrome.exe', 'group', ''), null);
  const defaults = appRuleDraft('chrome.exe', 'default', 'ignored');
  assert.equal(defaults.targetId, 'proxy');
  assert.equal(defaults.action, 'proxy');
  assert.deepEqual(defaults.apps, ['chrome.exe']);
  assert.deepEqual(defaults.hosts, []);
  assert.equal(defaults.id, '');
  assert.equal(defaults.enabled, true);
  assert.equal(appRuleDraft('chrome.exe', 'group', 'g-1').targetId, 'g-1');
  assert.equal(appRuleDraft('C:\\Apps\\Code\\code.exe', 'node', 'n-1').targetId, 'n-1');
  for (const action of ['direct', 'block']) {
    const rule = appRuleDraft('chrome.exe', action, 'ignored');
    assert.equal(rule.action, action);
    assert.equal('targetId' in rule, false);
  }
});

test('proxy options separate policy groups and individual nodes', () => {
  assert.deepEqual(proxyTargetOptions({ groups: [{ id: 'proxy', name: 'Default' }, { id: 'g-1', name: 'Work' }], nodes: [{ id: 'n-1', name: 'Node A' }] }), {
    groups: [{ value: 'g-1', label: 'Work' }],
    nodes: [{ value: 'n-1', label: 'Node A' }],
  });
});
