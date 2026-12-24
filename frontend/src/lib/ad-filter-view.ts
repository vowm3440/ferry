import type { AdFilterCategory, AdFilterMode } from './api/types-rules';
import { tr } from './i18n/index.svelte';

export function adModeLabel(mode: AdFilterMode): string {
  switch (mode) {
    case 'basic': return tr('基础', 'Basic');
    case 'optimal': return tr('最佳', 'Optimal');
    case 'complete': return tr('完整', 'Complete');
    default: return tr('关闭', 'Off');
  }
}

export function adCategoryLabel(category: AdFilterCategory): string {
  switch (category) {
    case 'ads': return tr('广告', 'Ads');
    case 'privacy': return tr('隐私与跟踪', 'Privacy & Tracking');
    case 'malware': return tr('恶意域名', 'Malware');
    case 'annoyances': return tr('干扰内容', 'Annoyances');
    case 'cn': return tr('中文补充', 'Chinese Supplement');
  }
}
