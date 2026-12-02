<script lang="ts">
  import { CAP_SYSTEM_TOOLS, messageOfError, type DHCPIntranetInfo, type DnsRule, type DnsServer, type DnsSettings, type HostEntry, type SettingsValue } from '../../lib/api';
  import Dialog from '../../lib/components/Dialog.svelte';
  import Icon from '../../lib/components/Icon.svelte';
  import Switch from '../../lib/components/Switch.svelte';
  import { i18n, tr } from '../../lib/i18n/index.svelte';
  import { dnsDomainProblem, isValidDnsServerUrl, isValidId, isValidLabel, MAX_DNS_RULES, MAX_DNS_SERVERS } from '../../lib/rules-validate';
  import { parseTokens } from '../../lib/rules-view';
  import { dnsStrategyOptions, optionsWith } from '../../lib/settings-view';
  import { caps } from '../../lib/stores/caps.svelte';
  import { connection } from '../../lib/stores/connection.svelte';
  import { toasts } from '../../lib/stores/toasts.svelte';
  import SettingRow from './SettingRow.svelte';

  interface Props {
    value: SettingsValue;
    disabled: boolean;
    onChange: (next: SettingsValue) => void;
    onCommit?: (next: SettingsValue) => Promise<boolean>;
  }

  let { value, disabled, onChange, onCommit }: Props = $props();

  let splitDialogOpen = $state(false);
  let newSrvId = $state('');
  let newSrvName = $state('');
  let newSrvAddr = $state('');
  let newSrvDetour = $state<'direct' | 'proxy'>('direct');
  let newSrvIntranet = $state(false);
  let srvErr = $state('');

  let newRuleName = $state('');
  let newRuleDomains = $state('');
  let newRuleServer = $state('direct');
  let ruleErr = $state('');

  let hostsDialogOpen = $state(false);
  let newHostDomain = $state('');
  let newHostIps = $state('');
  let hostErr = $state('');

  let fakeFilterDialogOpen = $state(false);
  let newFakeFilter = $state('');
  let fakeFilterErr = $state('');
  let loadingFakeFilter = $state(false);
  let probingDhcp = $state(false);
  let dhcpEntries = $state.raw<DHCPIntranetInfo[]>([]);
  let dhcpChecked = $state(false);
  const canTools = $derived(caps.has(CAP_SYSTEM_TOOLS));

  const serverHint = $derived(
    tr('支持 local、IP 或加密域名（https://dns.alidns.com/dns-query、quic://、h3://、tls://、udp://10.0.0.53）', 'Supports local, IP, or encrypted domains (https://, quic://, h3://, tls://, udp://10.0.0.53)'),
  );

  const strategies = $derived((void i18n.locale, optionsWith(dnsStrategyOptions(), value.dns.strategy)));
  const servers = $derived(value.dns.servers ?? []);
  const dnsRules = $derived(value.dns.rules ?? []);
  const dnsHosts = $derived(value.dns.hosts ?? []);
  const fakeIpFilter = $derived(value.dns.fakeIpFilter ?? []);

  const serverOptions = $derived([
    { value: 'direct', label: tr('直连 DNS（国内 DoH）', 'Direct DNS (Domestic DoH)') },
    { value: 'remote', label: tr('远程 DNS（海外加密）', 'Remote DNS (Encrypted Proxy)') },
    ...servers.map((srv) => ({ value: srv.id, label: `${srv.name} (${srv.id})` })),
  ]);

  function setDns(patch: Partial<DnsSettings>): void {
    onChange({ ...value, dns: { ...value.dns, ...patch } });
  }

  function serverLabel(id: string): string {
    if (id === 'direct') return tr('直连 DNS', 'Direct DNS');
    if (id === 'remote') return tr('远程 DNS', 'Remote DNS');
    return servers.find((srv) => srv.id === id)?.name ?? id;
  }

  function addServer(): void {
    const id = newSrvId.trim();
    const name = newSrvName.trim();
    const address = newSrvAddr.trim();
    if (!isValidId(id) || id === 'direct' || id === 'remote' || servers.some((s) => s.id === id)) {
      srvErr = tr('标识无效或重复（不能使用 direct / remote）', 'Invalid or duplicate server ID');
      return;
    }
    if (!isValidLabel(name)) {
      srvErr = tr('请填写服务器名称', 'Please enter a server name');
      return;
    }
    if (!isValidDnsServerUrl(address)) {
      srvErr = tr('地址须为 local 或有效的 udp/tcp/tls/https/quic/h3 服务器', 'Address must be local or a valid udp/tcp/tls/https/quic/h3 server');
      return;
    }
    if (servers.length >= MAX_DNS_SERVERS) {
      srvErr = tr(`最多添加 ${MAX_DNS_SERVERS} 个自定义 DNS`, `Maximum ${MAX_DNS_SERVERS} custom DNS servers`);
      return;
    }
    const item: DnsServer = {
      id,
      name,
      address,
      detour: newSrvDetour,
      ...(newSrvIntranet ? { isIntranet: true } : {}),
    };
    setDns({ servers: [...servers, item] });
    newSrvId = '';
    newSrvName = '';
    newSrvAddr = '';
    newSrvDetour = 'direct';
    newSrvIntranet = false;
    srvErr = '';
  }

  function toggleServerIntranet(id: string, isIntranet: boolean): void {
    setDns({
      servers: servers.map((s) => (s.id === id ? { ...s, isIntranet: isIntranet ? true : undefined } : s)),
    });
  }

  function removeServer(id: string): void {
    if (dnsRules.some((r) => r.server === id)) {
      srvErr = tr('仍有分流 DNS 规则引用此服务器，请先修改或删除对应规则', 'Server is still referenced by a split DNS rule');
      return;
    }
    srvErr = '';
    setDns({ servers: servers.filter((s) => s.id !== id) });
  }

  function addRule(): void {
    const name = newRuleName.trim();
    const domains = parseTokens(newRuleDomains);
    if (!isValidLabel(name)) {
      ruleErr = tr('请填写分流 DNS 规则名称', 'Please enter a DNS rule name');
      return;
    }
    if (domains.length === 0) {
      ruleErr = tr('请至少填写一个域名或规则集（如 *.corp, geosite:cn）', 'Enter at least one domain or rule set (e.g. *.corp, geosite:cn)');
      return;
    }
    for (const d of domains) {
      const problem = dnsDomainProblem(d, null);
      if (problem !== '') {
        ruleErr = `${d}：${problem}`;
        return;
      }
    }
    if (dnsRules.length >= MAX_DNS_RULES) {
      ruleErr = tr(`分流 DNS 规则最多 ${MAX_DNS_RULES} 条`, `Maximum ${MAX_DNS_RULES} split DNS rules`);
      return;
    }
    const id = `dns-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 6)}`;
    const nextRule: DnsRule = { id, name, enabled: true, domains, server: newRuleServer };
    setDns({ rules: [...dnsRules, nextRule] });
    newRuleName = '';
    newRuleDomains = '';
    ruleErr = '';
  }

  function toggleRule(id: string, enabled: boolean): void {
    setDns({ rules: dnsRules.map((r) => (r.id === id ? { ...r, enabled } : r)) });
  }

  function removeRule(id: string): void {
    setDns({ rules: dnsRules.filter((r) => r.id !== id) });
  }

  function addHostEntry(): void {
    const domain = newHostDomain.trim().toLowerCase();
    const ips = parseTokens(newHostIps);
    if (domain === '' || !/^[a-z0-9.-]+$/i.test(domain) || !domain.includes('.')) {
      hostErr = tr('请输入有效的域名（如 github.com 或 nas.lan）', 'Please enter a valid domain name');
      return;
    }
    if (ips.length === 0) {
      hostErr = tr('请输入至少一个 IPv4 或 IPv6 地址（逗号或空格分隔）', 'Enter at least one IPv4 or IPv6 address');
      return;
    }
    if (dnsHosts.some((h) => h.domain.toLowerCase() === domain)) {
      hostErr = tr('该域名已在 Hosts 表中', 'Domain already exists in Hosts table');
      return;
    }
    const entry: HostEntry = { domain, ips };
    setDns({ hosts: [...dnsHosts, entry] });
    newHostDomain = '';
    newHostIps = '';
    hostErr = '';
  }

  function removeHostEntry(domain: string): void {
    setDns({ hosts: dnsHosts.filter((h) => h.domain !== domain) });
  }

  function addFakeFilter(): void {
    const tokens = parseTokens(newFakeFilter);
    if (tokens.length === 0) return;
    for (const token of tokens) {
      if (token.startsWith('ruleset:') || token.startsWith('geosite:') || token.startsWith('geoip:')) {
        fakeFilterErr = tr('FakeIP 排除列表仅支持域名或通配符（如 *.weixin.qq.com、time.windows.com）', 'FakeIP filter only accepts domains or wildcards (e.g. *.weixin.qq.com)');
        return;
      }
      const problem = dnsDomainProblem(token, null);
      if (problem !== '') {
        fakeFilterErr = `${token}：${problem}`;
        return;
      }
    }
    const merged = [...new Set([...fakeIpFilter, ...tokens])];
    if (merged.length > 256) {
      fakeFilterErr = tr('FakeIP 排除列表最多 256 条', 'Maximum 256 FakeIP filter entries');
      return;
    }
    setDns({ fakeIpFilter: merged });
    newFakeFilter = '';
    fakeFilterErr = '';
  }

  function removeFakeFilter(pattern: string): void {
    setDns({ fakeIpFilter: fakeIpFilter.filter((item) => item !== pattern) });
  }

  async function fillDefaultFakeFilter(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || loadingFakeFilter) return;
    loadingFakeFilter = true;
    fakeFilterErr = '';
    try {
      const defaults = await backend.defaultFakeIpFilter();
      const merged = [...new Set([...fakeIpFilter, ...defaults])].slice(0, 256);
      setDns({ fakeIpFilter: merged });
    } catch (cause: unknown) {
      fakeFilterErr = messageOfError(cause);
    } finally {
      loadingFakeFilter = false;
    }
  }

  async function probeDhcpIntranet(): Promise<void> {
    const backend = connection.backend;
    if (backend === null || probingDhcp) return;
    probingDhcp = true;
    try {
      dhcpEntries = await backend.dhcpIntranetInfo();
      dhcpChecked = true;
      if (dhcpEntries.length === 0) {
        toasts.info(tr('当前网络未检测到下发内网后缀的私有 DHCP DNS', 'No private DHCP DNS with search suffixes detected on active adapters'));
      }
    } catch (cause: unknown) {
      toasts.error(messageOfError(cause));
    } finally {
      probingDhcp = false;
    }
  }

  function quickIntranetTemplate(): void {
    if (!servers.some((s) => s.id === 'corp-dns')) {
      newSrvId = 'corp-dns';
      newSrvName = tr('公司内网 DNS', 'Corporate DNS');
      newSrvAddr = 'udp://10.0.0.53';
      newSrvDetour = 'direct';
      newSrvIntranet = true;
    }
    newRuleName = tr('公司内网定向解析', 'Corporate Intranet DNS');
    newRuleDomains = '*.corp, *.local, *.lan, *.internal';
    newRuleServer = servers.some((s) => s.id === 'corp-dns') ? 'corp-dns' : 'direct';
  }
</script>

<SettingRow title={tr('远程 DNS', 'Remote DNS')} desc={serverHint} wide>
  <label class="input server">
    <input
      type="text"
      class="mono"
      autocomplete="off"
      spellcheck="false"
      aria-label={tr('远程 DNS 服务器', 'Remote DNS Server')}
      value={value.dns.remote}
      {disabled}
      oninput={(event) => setDns({ remote: event.currentTarget.value })}
    />
  </label>
</SettingRow>
<SettingRow title={tr('直连 DNS', 'Direct DNS')} desc={tr('用于国内域名 DoH 解析及默认直连解析', 'Domestic DoH resolver for direct traffic')} wide>
  <label class="input server">
    <input
      type="text"
      class="mono"
      autocomplete="off"
      spellcheck="false"
      aria-label={tr('直连 DNS 服务器', 'Direct DNS Server')}
      value={value.dns.direct}
      {disabled}
      oninput={(event) => setDns({ direct: event.currentTarget.value })}
    />
  </label>
</SettingRow>
<SettingRow title={tr('解析策略', 'DNS Strategy')}>
  <select
    class="select"
    aria-label={tr('解析策略', 'DNS Strategy')}
    value={value.dns.strategy}
    {disabled}
    onchange={(event) => setDns({ strategy: event.currentTarget.value })}
  >
    {#each strategies as option (option.value)}
      <option value={option.value}>{option.label}</option>
    {/each}
  </select>
</SettingRow>
<SettingRow title="FakeIP" desc={tr('分流 DNS 规则优先于 FakeIP，保证内网与国内域名获取真实 IP', 'Split DNS rules run before FakeIP so intranet & domestic domains resolve real IPs')}>
  <Switch
    checked={value.tun.fakeIp}
    label="FakeIP"
    {disabled}
    onchange={(next: boolean) => onChange({ ...value, tun: { ...value.tun, fakeIp: next } })}
  />
</SettingRow>

<SettingRow
  title={tr('FakeIP 排除列表', 'FakeIP Filter')}
  desc={tr('列出的域名始终返回真实 IP（适用于微信/QQ/游戏联机、NTP 校时、Windows 连通性检测与内网）', 'Domains listed here always receive real IPs (WeChat/QQ/gaming, NTP, Windows NCSI, LAN)')}
>
  <div class="summary-act">
    <span class="chip num">{tr(`${fakeIpFilter.length} 条`, `${fakeIpFilter.length} patterns`)}</span>
    <button type="button" class="btn sm" onclick={() => (fakeFilterDialogOpen = true)}>
      {tr('管理排除…', 'Manage…')}
    </button>
  </div>
</SettingRow>

<Dialog open={fakeFilterDialogOpen} title={tr('管理 FakeIP 排除列表', 'Manage FakeIP Filter')} width={580} onclose={() => (fakeFilterDialogOpen = false)}>
  <div class="split-block first">
    <div class="block-head">
      <div>
        <b>{tr('免 FakeIP 域名与通配符', 'Real-IP Domains & Wildcards')}</b>
        <span class="muted">{tr('支持 *.weixin.qq.com、time.windows.com、stun.* 等；仅在启用 FakeIP 时生效', 'Supports *.weixin.qq.com, time.windows.com, stun.*; active when FakeIP is enabled')}</span>
      </div>
      <div class="summary-act">
        <button type="button" class="btn sm" disabled={disabled || loadingFakeFilter} onclick={() => void fillDefaultFakeFilter()}>
          <Icon name="zap" size={14} />{loadingFakeFilter ? tr('载入中…', 'Loading…') : tr('载入推荐列表', 'Load Defaults')}
        </button>
        {#if fakeIpFilter.length > 0}
          <button type="button" class="btn sm danger" {disabled} onclick={() => setDns({ fakeIpFilter: [] })}>
            {tr('清空', 'Clear')}
          </button>
        {/if}
      </div>
    </div>

    <div class="add-grid fake-grid">
      <input
        class="control mono"
        placeholder={tr('*.weixin.qq.com, time.windows.com', '*.weixin.qq.com, time.windows.com')}
        {disabled}
        bind:value={newFakeFilter}
        onkeydown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            addFakeFilter();
          }
        }}
      />
      <button type="button" class="btn sm primary" {disabled} onclick={addFakeFilter}>
        <Icon name="plus" />{tr('添加', 'Add')}
      </button>
    </div>
    {#if fakeFilterErr !== ''}
      <div class="err-line" role="alert">{fakeFilterErr}</div>
    {/if}

    {#if fakeIpFilter.length > 0}
      <div class="chip-grid">
        {#each fakeIpFilter as pattern (pattern)}
          <span class="filter-chip mono">
            {pattern}
            <button
              type="button"
              class="chip-del"
              {disabled}
              aria-label={tr(`移除 ${pattern}`, `Remove ${pattern}`)}
              onclick={() => removeFakeFilter(pattern)}
            >
              <Icon name="close" size={12} />
            </button>
          </span>
        {/each}
      </div>
    {:else}
      <div class="muted" style="font-size: 12.5px;">{tr('当前未配置 FakeIP 排除域名；可点击右上角「载入推荐列表」一键填充。', 'No FakeIP filter patterns yet; click "Load Defaults" to populate recommended entries.')}</div>
    {/if}
  </div>
  {#snippet footer()}
    <button
      type="button"
      class="btn primary"
      {disabled}
      onclick={async () => {
        if (onCommit === undefined || (await onCommit(value))) fakeFilterDialogOpen = false;
      }}
    >
      {disabled ? tr('保存中…', 'Saving…') : tr('保存并应用', 'Save & Apply')}
    </button>
  {/snippet}
</Dialog>

<SettingRow
  title={tr('自动 DHCP 内网分流 DNS', 'Auto DHCP Intranet Split-DNS')}
  desc={tr('连入公司 Wi-Fi 或企业 VPN 后自动按 DHCP 下发的内网域名后缀与私有 DNS 定向解析，免手动维护内网规则', 'Automatically routes corporate DHCP/VPN DNS suffixes to private adapter DNS servers before FakeIP')}
>
  <div class="summary-act">
    {#if canTools}
      <button type="button" class="btn sm" disabled={probingDhcp} onclick={() => void probeDhcpIntranet()}>
        {probingDhcp ? tr('检测中…', 'Probing…') : tr('检测 DHCP', 'Inspect DHCP')}
      </button>
    {/if}
    <Switch
      checked={value.dns.autoDhcpDns === true}
      label={tr('自动 DHCP 内网分流 DNS', 'Auto DHCP Intranet Split-DNS')}
      {disabled}
      onchange={(next: boolean) => setDns({ autoDhcpDns: next })}
    />
  </div>
</SettingRow>
{#if dhcpChecked && dhcpEntries.length > 0}
  <div class="dhcp-banner">
    {#each dhcpEntries as entry (entry.serverIp)}
      <span class="pill mono">{entry.interface}: {entry.suffixes.join(', ')} → {entry.serverIp}</span>
    {/each}
  </div>
{/if}

<SettingRow
  title={tr('自定义与分流 DNS', 'Custom & Split DNS')}
  desc={tr('配置公司内网 DNS 上游及域名 / 规则集定向解析策略', 'Configure intranet DNS resolvers and domain / rule-set split DNS rules')}
>
  <div class="summary-act">
    <span class="chip num">
      {tr(`${servers.length} 个上游 · ${dnsRules.length} 条规则`, `${servers.length} servers · ${dnsRules.length} rules`)}
    </span>
    <button type="button" class="btn sm" onclick={() => (splitDialogOpen = true)}>
      {tr('管理分流 DNS…', 'Manage…')}
    </button>
  </div>
</SettingRow>

<SettingRow
  title={tr('静态 Hosts 映射', 'Static Hosts Mapping')}
  desc={tr('优先于 FakeIP 与远程 DNS 解析，适合内网服务、开发域名或直连抗干扰', 'Overrides FakeIP and upstream DNS; great for LAN services, dev domains, or anti-tampering')}
>
  <div class="summary-act">
    <span class="chip num">{tr(`${dnsHosts.length} 条`, `${dnsHosts.length} entries`)}</span>
    <button type="button" class="btn sm" onclick={() => (hostsDialogOpen = true)}>
      {tr('管理 Hosts…', 'Manage Hosts…')}
    </button>
  </div>
</SettingRow>

<Dialog open={hostsDialogOpen} title={tr('管理静态 Hosts 映射', 'Manage Static Hosts')} width={560} onclose={() => (hostsDialogOpen = false)}>
  <div class="split-block first">
    {#if dnsHosts.length > 0}
      <div class="list">
        {#each dnsHosts as entry (entry.domain)}
          <div class="item">
            <b class="item-name mono">{entry.domain}</b>
            <span class="mono muted item-addr" title={entry.ips.join(', ')}>{entry.ips.join(', ')}</span>
            <button type="button" class="icon-btn" {disabled} aria-label={tr(`删除 Hosts「${entry.domain}」`, `Remove Host "${entry.domain}"`)} onclick={() => removeHostEntry(entry.domain)}>
              <Icon name="trash" />
            </button>
          </div>
        {/each}
      </div>
    {:else}
      <div class="muted" style="font-size: 12.5px;">{tr('尚未添加静态 Hosts 映射。', 'No static host entries configured yet.')}</div>
    {/if}

    <div class="add-grid hosts-grid">
      <input class="control mono" placeholder="github.com" {disabled} bind:value={newHostDomain} />
      <input class="control mono" placeholder="140.82.114.4" {disabled} bind:value={newHostIps} onkeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); addHostEntry(); } }} />
      <button type="button" class="btn sm primary" {disabled} onclick={addHostEntry}><Icon name="plus" />{tr('添加', 'Add')}</button>
    </div>
    {#if hostErr !== ''}
      <div class="err-line" role="alert">{hostErr}</div>
    {/if}
  </div>
  {#snippet footer()}
    <button
      type="button"
      class="btn primary"
      {disabled}
      onclick={async () => {
        if (onCommit === undefined || (await onCommit(value))) hostsDialogOpen = false;
      }}
    >
      {disabled ? tr('保存中…', 'Saving…') : tr('保存并应用', 'Save & Apply')}
    </button>
  {/snippet}
</Dialog>

<Dialog open={splitDialogOpen} title={tr('管理自定义与分流 DNS', 'Manage Custom & Split DNS')} width={680} onclose={() => (splitDialogOpen = false)}>
  <div class="split-block first">
    <div class="block-head">
      <div>
        <b>{tr('自定义 / 内网 DNS 上游', 'Custom / Intranet DNS Servers')}</b>
        <span class="muted">{tr('可添加公司内网 DNS（如 udp://10.0.0.53）或额外 DoH/DoQ 上游', 'Add intranet DNS (e.g. udp://10.0.0.53) or extra DoH/DoQ resolvers')}</span>
      </div>
      <button type="button" class="btn sm ghost" {disabled} onclick={quickIntranetTemplate}>
        <Icon name="zap" />{tr('填入内网模板', 'Intranet Template')}
      </button>
    </div>

    {#if servers.length > 0}
      <div class="list">
        {#each servers as srv (srv.id)}
          <div class="item">
            <span class="chip">{srv.id}</span>
            <b class="item-name">{srv.name}</b>
            <span class="mono muted item-addr">{srv.address}</span>
            <span class="pill">{srv.detour === 'proxy' ? tr('代理', 'Proxy') : tr('直连', 'Direct')}</span>
            <label class="intranet-chk" title={tr('标记为内网 DNS，网络场景开关内网 DNS 时仅控制内网项', 'Mark as intranet DNS so network scenes only toggle intranet entries')}>
              <input
                type="checkbox"
                checked={srv.isIntranet === true}
                {disabled}
                onchange={(e) => toggleServerIntranet(srv.id, e.currentTarget.checked)}
              />
              <span>{tr('内网', 'Intranet')}</span>
            </label>
            <button type="button" class="icon-btn" {disabled} aria-label={tr(`删除 DNS「${srv.name}」`, `Remove DNS "${srv.name}"`)} onclick={() => removeServer(srv.id)}>
              <Icon name="trash" />
            </button>
          </div>
        {/each}
      </div>
    {/if}

    <div class="add-grid">
      <input class="control mono" placeholder={tr('标识 (corp-dns)', 'ID (corp-dns)')} {disabled} value={newSrvId} oninput={(e) => (newSrvId = e.currentTarget.value)} />
      <input class="control" placeholder={tr('名称 (公司内网 DNS)', 'Name (Corp DNS)')} {disabled} value={newSrvName} oninput={(e) => (newSrvName = e.currentTarget.value)} />
      <input class="control mono" placeholder="udp://10.0.0.53" {disabled} value={newSrvAddr} oninput={(e) => (newSrvAddr = e.currentTarget.value)} />
      <select class="select" {disabled} value={newSrvDetour} onchange={(e) => (newSrvDetour = e.currentTarget.value === 'proxy' ? 'proxy' : 'direct')}>
        <option value="direct">{tr('直连', 'Direct')}</option>
        <option value="proxy">{tr('代理', 'Proxy')}</option>
      </select>
      <label class="intranet-chk" title={tr('标记为内网 DNS（随网络场景自动启停）', 'Mark as intranet DNS (toggled by network scenes)')}>
        <input type="checkbox" {disabled} bind:checked={newSrvIntranet} />
        <span>{tr('内网 DNS', 'Intranet')}</span>
      </label>
      <button type="button" class="btn sm" {disabled} onclick={addServer}><Icon name="plus" />{tr('添加', 'Add')}</button>
    </div>
    {#if srvErr !== ''}
      <div class="err-line" role="alert">{srvErr}</div>
    {/if}
  </div>

  <div class="split-block">
    <div class="block-head">
      <div>
        <b>{tr('分流 DNS 规则（域名 / 规则集定向解析）', 'Split DNS Rules (Domain / Rule-Set Routing)')}</b>
        <span class="muted">{tr('自上而下匹配：如 *.corp, *.local 走内网 DNS，geosite:cn 走直连 DoH，其余走远程防泄露', 'Top-down: e.g. *.corp -> intranet DNS, geosite:cn -> direct DoH, fallback -> remote')}</span>
      </div>
    </div>

    {#if dnsRules.length > 0}
      <div class="list">
        {#each dnsRules as r (r.id)}
          <div class="item" class:off={!r.enabled}>
            <Switch checked={r.enabled} {disabled} label={tr(`启用分流 DNS「${r.name}」`, `Enable split DNS "${r.name}"`)} onchange={(on) => toggleRule(r.id, on)} />
            <b class="item-name">{r.name}</b>
            <span class="mono muted item-addr" title={r.domains.join(', ')}>{r.domains.join(', ')}</span>
            <span class="pill">{serverLabel(r.server)}</span>
            <button type="button" class="icon-btn" {disabled} aria-label={tr(`删除分流 DNS「${r.name}」`, `Remove split DNS "${r.name}"`)} onclick={() => removeRule(r.id)}>
              <Icon name="trash" />
            </button>
          </div>
        {/each}
      </div>
    {/if}

    <div class="add-grid rules">
      <input class="control" placeholder={tr('规则名称（如：内网域名）', 'Rule name (e.g. Intranet)')} {disabled} value={newRuleName} oninput={(e) => (newRuleName = e.currentTarget.value)} />
      <input class="control mono" placeholder={tr('*.corp, *.local 或 geosite:cn, ruleset:apple-cn', '*.corp, *.local or geosite:cn')} {disabled} value={newRuleDomains} oninput={(e) => (newRuleDomains = e.currentTarget.value)} />
      <select class="select" {disabled} value={newRuleServer} onchange={(e) => (newRuleServer = e.currentTarget.value)}>
        {#each serverOptions as opt (opt.value)}
          <option value={opt.value}>{opt.label}</option>
        {/each}
      </select>
      <button type="button" class="btn sm" {disabled} onclick={addRule}><Icon name="plus" />{tr('添加规则', 'Add Rule')}</button>
    </div>
    {#if ruleErr !== ''}
      <div class="err-line" role="alert">{ruleErr}</div>
    {/if}
  </div>

  {#snippet footer()}
    <button
      type="button"
      class="btn primary"
      {disabled}
      onclick={async () => {
        if (onCommit === undefined || (await onCommit(value))) splitDialogOpen = false;
      }}
    >
      {disabled ? tr('保存中…', 'Saving…') : tr('保存并应用', 'Save & Apply')}
    </button>
  {/snippet}
</Dialog>

<style>
  .server {
    width: 260px;
    min-width: 0;
    max-width: 100%;
  }

  .summary-act {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .dhcp-banner {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    padding: 0 16px 10px;
  }

  .split-block {
    padding: 12px 0;
    border-top: 1px solid var(--border);
    display: grid;
    gap: 10px;
  }

  .split-block.first {
    padding-top: 0;
    border-top: 0;
  }

  .block-head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .block-head b {
    display: block;
    font-size: 13px;
    font-weight: 500;
  }

  .block-head span {
    display: block;
    font-size: 12px;
  }

  .list {
    display: grid;
    gap: 6px;
  }

  .item {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding: 6px 10px;
    border-radius: 7px;
    background: var(--muted-soft);
    font-size: 12.5px;
  }

  .item.off {
    opacity: 0.5;
  }

  .item-name {
    font-weight: 500;
  }

  .item-addr {
    flex: 1 1 160px;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 12px;
  }

  .add-grid {
    display: grid;
    grid-template-columns: minmax(80px, 0.75fr) minmax(100px, 0.95fr) minmax(130px, 1.25fr) auto auto auto;
    gap: 6px;
    align-items: center;
  }

  .intranet-chk {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    color: var(--text-2);
    white-space: nowrap;
    cursor: pointer;
  }

  .add-grid.rules {
    grid-template-columns: minmax(110px, 0.9fr) minmax(160px, 1.6fr) auto auto;
  }

  .add-grid.hosts-grid {
    grid-template-columns: minmax(140px, 1fr) minmax(160px, 1.4fr) auto;
  }

  .add-grid.fake-grid {
    grid-template-columns: minmax(180px, 1fr) auto;
  }

  .chip-grid {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    max-height: 220px;
    overflow: auto;
  }

  .filter-chip {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 6px 2px 8px;
    font-size: 12px;
    border-radius: 6px;
    background: var(--surface-2);
    border: 1px solid var(--border);
  }

  .chip-del {
    display: grid;
    place-items: center;
    padding: 2px;
    border: 0;
    border-radius: 4px;
    background: transparent;
    color: var(--text-3);
    cursor: pointer;
  }

  .chip-del:hover:not(:disabled) {
    color: var(--err);
    background: var(--muted-soft);
  }

  .add-grid .control,
  .add-grid .select {
    min-width: 0;
    width: 100%;
  }

  .err-line {
    font-size: 12px;
    color: var(--err);
  }

  @container content (max-width: 720px) {
    .add-grid,
    .add-grid.rules {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
