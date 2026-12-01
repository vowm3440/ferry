<script lang="ts">
  import { tr } from '../i18n/index.svelte';

  interface Props {
    /** 每秒上行速率序列（最新在末尾）。 */
    up: readonly number[];
    /** 每秒下行速率序列（最新在末尾）。 */
    down: readonly number[];
    height?: number;
    /** 数据不足两个点时显示的说明。 */
    emptyText?: string;
  }

  const VIEW_W = 100;
  const PAD = 3;

  let { up, down, height = 64, emptyText }: Props = $props();
  const uid = $props.id();
  const resolvedEmpty = $derived(emptyText ?? tr('暂无流量数据', 'No traffic data'));

  interface Point {
    readonly x: number;
    readonly y: number;
  }

  interface Lines {
    readonly upLine: string;
    readonly upArea: string;
    readonly downLine: string;
    readonly downArea: string;
    readonly ready: boolean;
  }

  /** 单调三次贝塞尔曲线（Fritsch-Carlson），避免折线生硬拐角且不产生过冲。 */
  function smoothPath(points: readonly Point[], baseline: number): { line: string; area: string } {
    const n = points.length;
    if (n === 0) return { line: '', area: '' };
    const first = points[0]!;
    if (n === 1) return { line: `M${first.x.toFixed(2)} ${first.y.toFixed(2)}`, area: '' };

    const slopes: number[] = [];
    for (let i = 0; i < n - 1; i += 1) {
      const dx = points[i + 1]!.x - points[i]!.x;
      slopes.push(dx === 0 ? 0 : (points[i + 1]!.y - points[i]!.y) / dx);
    }
    const tangents: number[] = [slopes[0]!];
    for (let i = 1; i < n - 1; i += 1) {
      const s0 = slopes[i - 1]!;
      const s1 = slopes[i]!;
      tangents.push(s0 * s1 <= 0 ? 0 : (s0 + s1) / 2);
    }
    tangents.push(slopes[n - 2]!);

    let line = `M${first.x.toFixed(2)} ${first.y.toFixed(2)}`;
    for (let i = 0; i < n - 1; i += 1) {
      const p0 = points[i]!;
      const p1 = points[i + 1]!;
      const dx = (p1.x - p0.x) / 3;
      const c1x = p0.x + dx;
      const c1y = Math.max(PAD, Math.min(baseline, p0.y + tangents[i]! * dx));
      const c2x = p1.x - dx;
      const c2y = Math.max(PAD, Math.min(baseline, p1.y - tangents[i + 1]! * dx));
      line += `C${c1x.toFixed(2)} ${c1y.toFixed(2)},${c2x.toFixed(2)} ${c2y.toFixed(2)},${p1.x.toFixed(2)} ${p1.y.toFixed(2)}`;
    }
    const last = points[n - 1]!;
    const area = `${line}L${last.x.toFixed(2)} ${baseline.toFixed(2)}L${first.x.toFixed(2)} ${baseline.toFixed(2)}Z`;
    return { line, area };
  }

  const lines = $derived.by<Lines>(() => {
    const count = Math.min(up.length, down.length);
    if (count < 2) return { upLine: '', upArea: '', downLine: '', downArea: '', ready: false };

    let max = 0;
    for (let index = 0; index < count; index += 1) {
      max = Math.max(max, up[index] ?? 0, down[index] ?? 0);
    }

    const baseline = height - PAD;
    const scale = max > 0 ? 1 / max : 0;
    const toPoints = (series: readonly number[]): Point[] =>
      Array.from({ length: count }, (_, index) => ({
        x: (index / (count - 1)) * VIEW_W,
        y: baseline - (series[index] ?? 0) * scale * (height - PAD * 2),
      }));

    const upCurve = smoothPath(toPoints(up), baseline);
    const downCurve = smoothPath(toPoints(down), baseline);
    return {
      upLine: upCurve.line,
      upArea: upCurve.area,
      downLine: downCurve.line,
      downArea: downCurve.area,
      ready: true,
    };
  });
</script>

{#if lines.ready}
  <svg
    class="spark"
    viewBox={`0 0 ${VIEW_W} ${height}`}
    preserveAspectRatio="none"
    style={`height:${height}px`}
    aria-hidden="true"
    focusable="false"
  >
    <defs>
      <linearGradient id={`${uid}-down`} x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="var(--chart-down)" stop-opacity="0.22" />
        <stop offset="100%" stop-color="var(--chart-down)" stop-opacity="0" />
      </linearGradient>
      <linearGradient id={`${uid}-up`} x1="0" y1="0" x2="0" y2="1">
        <stop offset="0%" stop-color="var(--chart-up)" stop-opacity="0.18" />
        <stop offset="100%" stop-color="var(--chart-up)" stop-opacity="0" />
      </linearGradient>
    </defs>
    <line class="grid" x1="0" x2={VIEW_W} y1={height * 0.25} y2={height * 0.25} vector-effect="non-scaling-stroke" />
    <line class="grid" x1="0" x2={VIEW_W} y1={height * 0.5} y2={height * 0.5} vector-effect="non-scaling-stroke" />
    <line class="grid" x1="0" x2={VIEW_W} y1={height * 0.75} y2={height * 0.75} vector-effect="non-scaling-stroke" />
    <path d={lines.downArea} fill={`url(#${uid}-down)`} />
    <path d={lines.upArea} fill={`url(#${uid}-up)`} />
    <path class="line down" d={lines.downLine} vector-effect="non-scaling-stroke" />
    <path class="line up" d={lines.upLine} vector-effect="non-scaling-stroke" />
  </svg>
{:else}
  <div class="placeholder muted" style={`height:${height}px`}>{resolvedEmpty}</div>
{/if}

<style>
  .spark {
    display: block;
    width: 100%;
  }

  .grid {
    stroke: var(--border);
    stroke-width: 1;
    stroke-dasharray: 3 3;
    opacity: 0.7;
  }

  .line {
    fill: none;
    stroke-width: 1.7;
    stroke-linejoin: round;
    stroke-linecap: round;
  }

  .line.up {
    stroke: var(--chart-up);
  }

  .line.down {
    stroke: var(--chart-down);
  }

  .placeholder {
    display: grid;
    place-items: center;
    border: 1px dashed var(--border);
    border-radius: var(--r);
    font-size: 12px;
  }
</style>
