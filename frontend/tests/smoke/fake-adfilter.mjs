export function fakeAdFiltering({ s, Rejected }) {
  s.adFiltering = { mode: 'optimal', categories: ['ads', 'privacy', 'malware'], allowDomains: [], customBlockDomains: [], customLists: [] };
  const clone = (value) => structuredClone(value);
  const domain = (value) => value.trim().toLowerCase().replace(/\.$/, '');
  const parsed = (text) => {
    const blocks = [], allows = [], samples = [];
    let ignored = 0, rejected = 0;
    for (const raw of text.split('\n')) {
      const line = raw.trim();
      if (!line || line.startsWith('!')) continue;
      const match = /^(\@\@)?\|\|([a-z0-9.-]+)\^(\$document)?$/.exec(line);
      if (match) (match[1] ? allows : blocks).push(match[2]);
      else if (line.includes('##') || line.includes('/')) { ignored++; samples.push(`ignored: ${line}`); }
      else { rejected++; samples.push(`rejected: ${line}`); }
    }
    return { blockImported: blocks.length, allowImported: allows.length, ignored, rejected, samples, blockDomains: blocks, allowDomains: allows };
  };
  return {
    'Core.AdFilterSnapshot': () => ({ mode: s.adFiltering.mode, categories: structuredClone(s.adFiltering.categories), dnsBlocked: 5, routeBlocked: 2, totalBlocked: 7, overflowEvents: 0, updatedAt: new Date().toISOString(), recent: [{ time: new Date().toISOString(), domain: 'ads.example.invalid', layer: 'dns', category: 'ads' }], topDomains: [{ domain: 'ads.example.invalid', count: 7, lastSeen: new Date().toISOString(), lastLayer: 'dns' }] }),
    'Core.AdFilterSnapshot': () => ({ mode: s.adFiltering.mode, categories: clone(s.adFiltering.categories), dnsBlocked: 5, routeBlocked: 2, totalBlocked: 7, overflowEvents: 0, updatedAt: new Date().toISOString(), recent: [{ time: new Date().toISOString(), domain: 'ads.example.invalid', layer: 'dns', category: 'ads' }], topDomains: [{ domain: 'ads.example.invalid', count: 7, lastSeen: new Date().toISOString(), lastLayer: 'dns' }] }),
    'Rules.GetAdFiltering': () => clone(s.adFiltering),
    'Rules.SaveAdFiltering': (cfg) => { s.adFiltering = clone(cfg); return clone(cfg); },
    'Rules.AllowAdDomain': (raw) => { const host = domain(raw); if (!/^[a-z0-9.-]+$/.test(host)) throw new Rejected('广告拦截域名无效'); s.adFiltering.allowDomains = [...new Set([...s.adFiltering.allowDomains, host])]; return clone(s.adFiltering); },
    'Rules.RemoveAllowAdDomain': (raw) => { s.adFiltering.allowDomains = s.adFiltering.allowDomains.filter((item) => item !== domain(raw)); return clone(s.adFiltering); },
    'Rules.PreviewAdList': (text) => parsed(text),
    'Rules.ImportAdList': (text, replace) => {
      const preview = parsed(text);
      s.adFiltering.customBlockDomains = [...new Set([...(replace ? [] : s.adFiltering.customBlockDomains), ...preview.blockDomains])];
      s.adFiltering.allowDomains = [...new Set([...(replace ? [] : s.adFiltering.allowDomains), ...preview.allowDomains])];
      return { blockImported: preview.blockImported, allowImported: preview.allowImported };
    },
  };
}
