import type { AdFilterCategory, AdFilterMode } from './api/types-rules';

export function adCategoriesForMode(mode: AdFilterMode): AdFilterCategory[] {
  switch (mode) {
    case 'basic': return ['ads'];
    case 'optimal': return ['ads', 'privacy', 'malware'];
    case 'complete': return ['ads', 'privacy', 'malware', 'annoyances', 'cn'];
    default: return [];
  }
}

export function normalizeAdDomain(domain: string): string {
  return domain.trim().replace(/\.$/, '').toLowerCase();
}

export function validAdDomain(domain: string): boolean {
  return domain.length > 0 && domain.length <= 253 && !/^\d+(\.\d+){3}$/.test(domain)
    && domain.split('.').every((part) => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(part));
}
