<script lang="ts">
  import { tr } from '../i18n/index.svelte';
  import {
    colorWithAlpha,
    computeMonotoneBeziers,
    observeSparkDisplay,
    sparklinePixels,
    sparklineFingerprint,
    type SparkPoint,
  } from '../sparkline';
  import { theme } from '../stores/theme.svelte';

  interface Props {
    /** 每秒上行速率序列（最新在末尾）。 */
    up: readonly number[];
    /** 每秒下行速率序列（最新在末尾）。 */
    down: readonly number[];
    height?: number;
    /** 数据不足两个点时显示的说明。 */
    emptyText?: string;
  }

  const PAD = 3;

  let { up, down, height = 64, emptyText }: Props = $props();
  const resolvedEmpty = $derived(emptyText ?? tr('暂无流量数据', 'No traffic data'));
  const ready = $derived(Math.min(up.length, down.length) >= 2);

  let canvas = $state<HTMLCanvasElement | null>(null);
  let cssWidth = $state(0);
  let density = $state(1);
  let forcedColors = $state(false);
  let lastFingerprint = '';
  let colorCacheKey = '';
  let cachedColors = { border: '', down: '', up: '' };
  let gradientCacheKey = '';
  let cachedGradient: CanvasGradient | null = null;
  let cachedUpGradient: CanvasGradient | null = null;

  $effect(() => {
    const el = canvas;
    if (el === null) {
      cssWidth = 0;
      lastFingerprint = '';
      return;
    }
    const measure = (): void => {
      cssWidth = el.clientWidth;
    };
    measure();
    const unwatch = observeSparkDisplay(window, (dpr, forced) => {
      density = dpr;
      forcedColors = forced;
    });
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => {
      observer.disconnect();
      unwatch();
      lastFingerprint = '';
    };
  });

  function drawSeries(
    ctx: CanvasRenderingContext2D,
    points: readonly SparkPoint[],
    baseline: number,
    strokeColor: string,
    fillAlpha: number,
    dash: number[],
    gradient: CanvasGradient | null,
  ): void {
    const segments = computeMonotoneBeziers(points, PAD, baseline);
    if (segments.length === 0) return;
    const first = points[0]!;
    const last = points[points.length - 1]!;

    ctx.beginPath();
    ctx.moveTo(first.x, first.y);
    for (const seg of segments) {
      ctx.bezierCurveTo(seg.c1x, seg.c1y, seg.c2x, seg.c2y, seg.x, seg.y);
    }
    if (fillAlpha > 0) {
      ctx.lineTo(last.x, baseline);
      ctx.lineTo(first.x, baseline);
      ctx.closePath();
      if (gradient !== null) {
        ctx.fillStyle = gradient;
        ctx.fill();
      }
      ctx.beginPath();
      ctx.moveTo(first.x, first.y);
      for (const seg of segments) {
        ctx.bezierCurveTo(seg.c1x, seg.c1y, seg.c2x, seg.c2y, seg.x, seg.y);
      }
    }
    ctx.setLineDash(dash);
    ctx.strokeStyle = strokeColor;
    ctx.lineWidth = 1.7;
    ctx.lineJoin = 'round';
    ctx.lineCap = 'round';
    ctx.stroke();
  }

  $effect(() => {
    const el = canvas;
    const width = cssWidth;
    const h = height;
    const themeKey = theme.resolved;
    const count = Math.min(up.length, down.length);
    if (el === null || !ready || width <= 0 || h <= 0 || count < 2) return;

    const fp = sparklineFingerprint(up, down, width, h, density, `${themeKey}/${forcedColors}`);
    if (fp === lastFingerprint) return;
    const { width: pixelW, height: pixelH } = sparklinePixels(width, h, density);
    if (el.width !== pixelW) el.width = pixelW;
    if (el.height !== pixelH) el.height = pixelH;

    const ctx = el.getContext('2d');
    if (ctx === null) return;
    lastFingerprint = fp;

    const colorKey = `${h}/${themeKey}/${forcedColors}`;
    if (colorCacheKey !== colorKey) {
      const style = getComputedStyle(el);
      cachedColors = {
        border: style.getPropertyValue('--border').trim() || 'rgba(128, 128, 128, 0.35)',
        down: style.getPropertyValue('--chart-down').trim() || '#5b8cff',
        up: style.getPropertyValue('--chart-up').trim() || '#34d399',
      };
      colorCacheKey = colorKey;
      gradientCacheKey = '';
      cachedGradient = null;
      cachedUpGradient = null;
    }
    const borderColor = cachedColors.border;
    const downColor = cachedColors.down;
    const upColor = cachedColors.up;
    if (gradientCacheKey !== colorKey) {
      cachedGradient = ctx.createLinearGradient(0, 0, 0, h - PAD);
      cachedGradient.addColorStop(0, colorWithAlpha(downColor, 0.22));
      cachedGradient.addColorStop(1, colorWithAlpha(downColor, 0));
      cachedUpGradient = ctx.createLinearGradient(0, 0, 0, h - PAD);
      cachedUpGradient.addColorStop(0, colorWithAlpha(upColor, 0.18));
      cachedUpGradient.addColorStop(1, colorWithAlpha(upColor, 0));
      gradientCacheKey = colorKey;
    }

    ctx.setTransform(pixelW / width, 0, 0, pixelH / h, 0, 0);
    ctx.clearRect(0, 0, width, h);

    // 三条虚线水平网格
    ctx.save();
    ctx.strokeStyle = forcedColors ? 'GrayText' : borderColor;
    ctx.globalAlpha = 0.7;
    ctx.lineWidth = 1;
    ctx.setLineDash([3, 3]);
    for (const ratio of [0.25, 0.5, 0.75]) {
      const y = Math.round(h * ratio) + 0.5;
      ctx.beginPath();
      ctx.moveTo(0, y);
      ctx.lineTo(width, y);
      ctx.stroke();
    }
    ctx.restore();

    let max = 0;
    for (let i = 0; i < count; i += 1) {
      max = Math.max(max, up[i] ?? 0, down[i] ?? 0);
    }
    const baseline = h - PAD;
    const scale = max > 0 ? (h - PAD * 2) / max : 0;
    const toPoints = (series: readonly number[]): SparkPoint[] => {
      const pts: SparkPoint[] = [];
      for (let i = 0; i < count; i += 1) {
        pts.push({
          x: (i / (count - 1)) * width,
          y: baseline - (series[i] ?? 0) * scale,
        });
      }
      return pts;
    };

    drawSeries(ctx, toPoints(down), baseline, forcedColors ? 'CanvasText' : downColor, forcedColors ? 0 : 0.22, [], forcedColors ? null : cachedGradient);
    drawSeries(ctx, toPoints(up), baseline, forcedColors ? 'LinkText' : upColor, forcedColors ? 0 : 0.18, forcedColors ? [6, 3] : [], forcedColors ? null : cachedUpGradient);
  });
</script>

{#if ready}
  <canvas
    class="spark"
    bind:this={canvas}
    style={`height:${height}px`}
    aria-hidden="true"
  ></canvas>
{:else}
  <div class="placeholder muted" style={`height:${height}px`}>{resolvedEmpty}</div>
{/if}

<style>
  .spark {
    display: block;
    width: 100%;
    contain: strict;
  }

  .placeholder {
    display: grid;
    place-items: center;
    border: 1px dashed var(--border);
    border-radius: var(--r);
    font-size: 12px;
  }
</style>
