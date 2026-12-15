<script lang="ts">
  import { tr } from '../../lib/i18n/index.svelte';
  import { BBR_PROFILES, CONGESTIONS, HY2_OBFS, OMHY_OBFS, PQC_GROUPS, type NodeWizard } from '../../lib/node-wizard';

  let { form = $bindable() }: { form: NodeWizard } = $props();
  const omhy = $derived(form.proto === 'oh-my-hysteria');
  const fixed = $derived(omhy && form.obfs !== '' && !HY2_OBFS.includes(form.obfs));
  const minBytes = $derived(fixed ? (form.obfs === 'blink' ? 16 : 32) : (omhy ? 4 : 1));
  const showHopIntervals = $derived(form.serverPorts.trim() !== '' || form.hopInterval.trim() !== '' || form.hopIntervalMax.trim() !== '');
  const hasMldsa = $derived(omhy && (form.requireMldsa || form.mldsaCa.trim() !== ''));
</script>

<div class="options">
  <label class="field wide">
    <span class="label">{tr('跳跃端口（可选，逗号分隔，替代固定端口）', 'Port hopping (optional, comma-separated, replaces the fixed port)')}</span>
    <input class="control mono" name="server_ports" placeholder="20000:30000, 443" maxlength="1056" bind:value={form.serverPorts} />
    {#if fixed}<small class="muted">{tr('当前混淆仅支持固定端口，请留空。', 'Leave this blank. The selected obfuscator requires a fixed port.')}</small>{/if}
  </label>
  {#if showHopIntervals}
    <label class="field start">
      <span class="label">{tr('跳跃间隔（可选，5s–24h）', 'Hop interval (optional, 5s–24h)')}</span>
      <input class="control mono" name="hop_interval" placeholder="30s" maxlength="32" bind:value={form.hopInterval} />
    </label>
    <label class="field">
      <span class="label">{tr('最大跳跃间隔（可选，5s–24h）', 'Max hop interval (optional, 5s–24h)')}</span>
      <input class="control mono" name="hop_interval_max" placeholder="60s" maxlength="32" bind:value={form.hopIntervalMax} />
    </label>
  {/if}
  <label class="field start">
    <span class="label">{tr('混淆类型', 'Obfuscation')}</span>
    <select class="select" name="obfs" bind:value={form.obfs}>
      <option value="">{tr('无', 'None')}</option>
      {#each omhy ? OMHY_OBFS : HY2_OBFS as kind}
        <option value={kind}>{kind}</option>
      {/each}
    </select>
  </label>
  {#if form.obfs}
    <label class="field">
      <span class="label">{tr(`混淆密码（至少 ${minBytes} 字节）`, `Obfuscation password (${minBytes}+ bytes)`)}</span>
      <input class="control mono" name="obfs_password" type="password" autocomplete="off" bind:value={form.obfsPassword} />
    </label>
  {/if}
  {#if form.obfs === 'gecko'}
    <label class="field start">
      <span class="label">{tr('Gecko 最小包大小（可选，64–2048）', 'Gecko min packet size (optional, 64–2048)')}</span>
      <input class="control num" name="gecko_min_packet_size" inputmode="numeric" placeholder="512" bind:value={form.geckoMinPacketSize} />
    </label>
    <label class="field">
      <span class="label">{tr('Gecko 最大包大小（可选，64–2048）', 'Gecko max packet size (optional, 64–2048)')}</span>
      <input class="control num" name="gecko_max_packet_size" inputmode="numeric" placeholder="1200" bind:value={form.geckoMaxPacketSize} />
    </label>
  {:else if omhy && form.obfs === 'blink'}
    <label class="check wide"><input type="checkbox" name="blink_fragmentation" bind:checked={form.blinkFragmentation} />{tr('启用 Blink 分片（允许 512–1400 字节）', 'Enable Blink fragmentation (allows 512–1400 bytes)')}</label>
    <label class="field start">
      <span class="label">{tr(`Blink 最大包大小（可选，${form.blinkFragmentation ? '512' : '1272'}–1400）`, `Blink max packet size (optional, ${form.blinkFragmentation ? '512' : '1272'}–1400)`)}</span>
      <input class="control num" name="blink_max_packet_size" inputmode="numeric" placeholder={form.blinkFragmentation ? '1200' : '1320'} bind:value={form.blinkMaxPacketSize} />
    </label>
    <label class="field">
      <span class="label">{tr('Blink 最大填充（可选，0–128）', 'Blink max padding (optional, 0–128)')}</span>
      <input class="control num" name="blink_padding_max" inputmode="numeric" placeholder="64" bind:value={form.blinkPaddingMax} />
    </label>
    <label class="field start">
      <span class="label">{tr('Blink 垃圾包数（可选，0–4）', 'Blink junk packets (optional, 0–4)')}</span>
      <input class="control num" name="blink_junk_packets" inputmode="numeric" placeholder="2" bind:value={form.blinkJunkPackets} />
    </label>
  {:else if form.obfs === 'netfront' || form.obfs === 'netfrontlite'}
    <label class="field wide">
      <span class="label">{tr('附加端口（2–3 个，不含主端口）', 'Extra ports (2–3, excluding the primary port)')}</span>
      <input class="control mono" name="extra_ports" placeholder="8443, 9443" bind:value={form.extraPorts} />
    </label>
  {:else if form.obfs === 'carakan'}
    <label class="field wide">
      <span class="label">{tr('目标熵（可选，1–7.5）', 'Target entropy (optional, 1–7.5)')}</span>
      <input class="control num" name="target_entropy" inputmode="decimal" placeholder="4.25" bind:value={form.targetEntropy} />
    </label>
  {/if}
  <label class="field start">
    <span class="label">{tr('上行带宽（可选，Mbps）', 'Upload (optional, Mbps)')}</span>
    <input class="control num" name="up_mbps" inputmode="numeric" bind:value={form.upMbps} />
  </label>
  <label class="field">
    <span class="label">{tr('下行带宽（可选，Mbps）', 'Download (optional, Mbps)')}</span>
    <input class="control num" name="down_mbps" inputmode="numeric" bind:value={form.downMbps} />
  </label>
  {#if omhy}
    <label class="field">
      <span class="label">{tr('拥塞控制', 'Congestion control')}</span>
      <select class="select" name="congestion" bind:value={form.congestion}>
        {#each CONGESTIONS as kind}<option value={kind}>{kind}</option>{/each}
      </select>
    </label>
  {/if}
  {#if !omhy || form.congestion === 'bbr' || form.congestion === 'bbr3'}
    <label class="field">
      <span class="label">{tr('BBR 配置', 'BBR profile')}</span>
      <select class="select" name="bbr_profile" bind:value={form.bbrProfile}>
        <option value="">{tr('默认', 'Default')}</option>
        {#each BBR_PROFILES as profile}<option value={profile}>{profile}</option>{/each}
      </select>
    </label>
  {:else if form.congestion === 'reno' || form.congestion === 'cubic'}
    <label class="field">
      <span class="label">{tr('慢启动', 'Slow start')}</span>
      <select class="select" name="slow_start" bind:value={form.slowStart}>
        <option value="">{tr('默认', 'Default')}</option>
        <option value="hystart++">hystart++</option>
      </select>
    </label>
  {/if}
  {#if !omhy}
    <label class="field wide">
      <span class="label">{tr('ALPN（可选，逗号分隔，如 h3）', 'ALPN (optional, comma-separated, e.g. h3)')}</span>
      <input class="control mono" name="alpn" spellcheck="false" placeholder="h3" bind:value={form.alpn} />
    </label>
  {/if}
  <label class="check wide">
    <input type="checkbox" name="tls_insecure" disabled={hasMldsa && !form.tlsInsecure} bind:checked={form.tlsInsecure} />
    {tr('跳过 TLS 证书校验（insecure）', 'Skip TLS certificate verification (insecure)')}
  </label>
  <label class="check start"><input type="checkbox" name="disable_chrome_parrot" bind:checked={form.disableChromeParrot} />{tr('禁用 Chrome 指纹模仿', 'Disable Chrome parrot')}</label>
  <label class="check"><input type="checkbox" name="disable_path_mtu_discovery" bind:checked={form.disablePathMtuDiscovery} />{tr('禁用路径 MTU 发现', 'Disable path MTU discovery')}</label>
  {#if omhy}
    <label class="check start"><input type="checkbox" name="fast_open" bind:checked={form.fastOpen} />{tr('启用 Fast Open', 'Enable Fast Open')}</label>
    <label class="check"><input type="checkbox" name="disable_loss_compensation" bind:checked={form.disableLossCompensation} />{tr('禁用丢包补偿', 'Disable loss compensation')}</label>
    <label class="field wide">
      <span class="label">{tr('服务器证书指纹（可选，pinSHA256）', 'Server certificate pin (optional, pinSHA256)')}</span>
      <input class="control mono" name="pin_sha256" spellcheck="false" placeholder={tr('64 位十六进制', '64 hex digits')} bind:value={form.pinSha256} />
    </label>
    <label class="check"><input type="checkbox" name="require_pqc" bind:checked={form.requirePqc} />{tr('要求 PQC', 'Require PQC')}</label>
    <label class="field">
      <span class="label">{tr('PQC 密钥交换组', 'PQC key exchange group')}</span>
      <select class="select" name="pqc_group" bind:value={form.pqcGroup}>
        <option value="">{tr('默认', 'Default')}</option>
        {#each PQC_GROUPS as group}<option value={group}>{group}</option>{/each}
      </select>
    </label>
    <label class="check wide"><input type="checkbox" name="require_mldsa" disabled={form.tlsInsecure && !form.requireMldsa} bind:checked={form.requireMldsa} />{tr('要求 ML-DSA 签名', 'Require ML-DSA signatures')}</label>
    <label class="field wide">
      <span class="label">{tr('ML-DSA CA（可选，内联 DER 的 Base64）', 'ML-DSA CA (optional, inline Base64 DER)')}</span>
      <textarea class="control mono" rows="2" name="mldsa_ca" spellcheck="false" disabled={form.tlsInsecure && !form.mldsaCa.trim()} bind:value={form.mldsaCa}></textarea>
    </label>
    <small class="wide muted">{tr('连接前请在「设置 → 代理与入站」中启用 oh-my-hysteria 辅核桥接。', 'Before connecting, enable the oh-my-hysteria bridge in Settings → Proxy & Inbounds.')}</small>
  {/if}
</div>

<style>
  .options { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px 10px; }
  .wide { grid-column: 1 / -1; }
  .start { grid-column-start: 1; }
  .check { display: flex; align-items: center; gap: 6px; font-size: 13px; }
  .field { min-width: 0; }
  small { line-height: 1.5; }
  @media (max-width: 480px) { .options { grid-template-columns: minmax(0, 1fr); } }
</style>
