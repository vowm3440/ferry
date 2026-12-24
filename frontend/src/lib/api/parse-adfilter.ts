import { asRecord, readArray, readBool, readNumber, readString, readStringArray } from '../guard';
import { adCategoriesForMode } from '../ad-filter';
import { AD_FILTER_CATEGORIES, AD_FILTER_MODES, type AdFilteringConfig, type AdFilterMode, type AdFilterCategory, type AdFilterSnapshot, type AdListImportPreview, type AdListImportCommitResult } from './types-rules';

export function parseAdMode(value: unknown): AdFilterMode {
  return typeof value === 'string' && (AD_FILTER_MODES as readonly string[]).includes(value) ? value as AdFilterMode : 'off';
}

function categories(source: Record<string, unknown>, mode: AdFilterMode): AdFilterCategory[] {
  if (!Array.isArray(source.categories)) return adCategoriesForMode(mode);
  return [...new Set(readStringArray(source, 'categories'))].filter((item): item is AdFilterCategory => (AD_FILTER_CATEGORIES as readonly string[]).includes(item));
}

const count = (source: Record<string, unknown>, key: string): number => Math.max(0, Math.floor(readNumber(source, key)));

export function parseAdFilteringConfig(value: unknown): AdFilteringConfig {
  const source = asRecord(value);
  const mode = parseAdMode(source.mode);
  return {
    mode, categories: categories(source, mode),
    allowDomains: readStringArray(source, 'allowDomains'),
    customBlockDomains: readStringArray(source, 'customBlockDomains'),
    customLists: readArray(source, 'customLists').map((item) => {
      const list = asRecord(item);
      return { id: readString(list, 'id'), name: readString(list, 'name'), url: readString(list, 'url'), enabled: readBool(list, 'enabled'), autoUpdate: readBool(list, 'autoUpdate'), updateHours: count(list, 'updateHours') };
    }).filter((item) => item.id !== ''),
  };
}

export function parseAdFilterSnapshot(value: unknown): AdFilterSnapshot {
  const source = asRecord(value);
  const mode = parseAdMode(source.mode);
  return {
    mode, categories: categories(source, mode),
    dnsBlocked: count(source, 'dnsBlocked'), routeBlocked: count(source, 'routeBlocked'), totalBlocked: count(source, 'totalBlocked'), overflowEvents: count(source, 'overflowEvents'), updatedAt: readString(source, 'updatedAt'),
    recent: readArray(source, 'recent').map((item) => {
      const row = asRecord(item);
      return { time: readString(row, 'time'), domain: readString(row, 'domain'), layer: readString(row, 'layer'), category: readString(row, 'category') };
    }).filter((item) => item.domain !== ''),
    topDomains: readArray(source, 'topDomains').map((item) => {
      const row = asRecord(item);
      return { domain: readString(row, 'domain'), count: count(row, 'count'), lastSeen: readString(row, 'lastSeen'), lastLayer: readString(row, 'lastLayer') };
    }).filter((item) => item.domain !== ''),
  };
}

export function parseAdListImportCommitResult(value: unknown): AdListImportCommitResult {
  const source = asRecord(value);
  return { blockImported: count(source, 'blockImported'), allowImported: count(source, 'allowImported') };
}

export function parseAdListImportPreview(value: unknown): AdListImportPreview {
  const source = asRecord(value);
  return { ...parseAdListImportCommitResult(value), ignored: count(source, 'ignored'), rejected: count(source, 'rejected'), samples: readStringArray(source, 'samples'), blockDomains: readStringArray(source, 'blockDomains'), allowDomains: readStringArray(source, 'allowDomains') };
}
