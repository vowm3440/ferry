/*
 * Sparkline 纯函数：单调三次贝塞尔控制点、颜色透明化与重绘指纹。
 * 供 Canvas 2D 渲染器复用并支持纯 Node 单元测试。
 */

export interface SparkPoint {
  readonly x: number;
  readonly y: number;
}

export interface BezierSegment {
  readonly c1x: number;
  readonly c1y: number;
  readonly c2x: number;
  readonly c2y: number;
  readonly x: number;
  readonly y: number;
}

/** 计算 Fritsch-Carlson 单调三次贝塞尔曲线段，避免折线生硬拐角且不产生过冲。 */
export function computeMonotoneBeziers(
  points: readonly SparkPoint[],
  pad: number,
  baseline: number,
): BezierSegment[] {
  const n = points.length;
  if (n < 2) return [];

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

  // Fritsch–Carlson's circle limiter must scale both tangents of a segment.
  // Clamping the resulting control points to the chart leaves local overshoot.
  for (let i = 0; i < slopes.length; i += 1) {
    const slope = slopes[i]!;
    if (slope === 0) {
      tangents[i] = tangents[i + 1] = 0;
      continue;
    }
    const radius = Math.hypot(tangents[i]! / slope, tangents[i + 1]! / slope);
    if (radius > 3) {
      tangents[i] = (3 / radius) * tangents[i]!;
      tangents[i + 1] = (3 / radius) * tangents[i + 1]!;
    }
  }

  const segments: BezierSegment[] = [];
  for (let i = 0; i < n - 1; i += 1) {
    const p0 = points[i]!;
    const p1 = points[i + 1]!;
    const dx = (p1.x - p0.x) / 3;
    segments.push({
      c1x: p0.x + dx,
      c1y: Math.max(pad, Math.min(baseline, p0.y + tangents[i]! * dx)),
      c2x: p1.x - dx,
      c2y: Math.max(pad, Math.min(baseline, p1.y - tangents[i + 1]! * dx)),
      x: p1.x,
      y: p1.y,
    });
  }
  return segments;
}

/** Two-dimensional RGBA backing store, bounded even at high zoom/DPI. */
export function sparklinePixels(width: number, height: number, dpr: number) {
  const ratio = Math.min(dpr > 0 ? dpr : 1, Math.sqrt(1048576 / (width * height)), 16384 / Math.max(width, height));
  return { width: Math.max(1, Math.floor(width * ratio)), height: Math.max(1, Math.floor(height * ratio)) };
}

/** A resolution query watches its current DPR; the next screen needs a new query. */
export function observeSparkDisplay(win: Window, change: (dpr: number, forced: boolean) => void): () => void {
  const colors = win.matchMedia('(forced-colors: active)');
  const resolution = () => win.matchMedia(`(resolution: ${win.devicePixelRatio || 1}dppx)`);
  let density = resolution();
  const report = () => change(win.devicePixelRatio || 1, colors.matches);
  const rebind = () => {
    density.removeEventListener('change', rebind);
    density = resolution();
    density.addEventListener('change', rebind);
    report();
  };
  density.addEventListener('change', rebind);
  colors.addEventListener('change', report);
  report();
  return () => {
    density.removeEventListener('change', rebind);
    colors.removeEventListener('change', report);
  };
}

/** 计算序列 + 尺寸 + 主题的稳定指纹，内容未变化时跳过 Canvas 重绘。 */
export function sparklineFingerprint(
  up: readonly number[],
  down: readonly number[],
  width: number,
  height: number,
  dpr: number,
  themeKey: string,
): string {
  const count = Math.min(up.length, down.length);
  if (count < 2) return `empty|${width}x${height}@${dpr}|${themeKey}`;
  let h1 = 2166136261;
  let h2 = 2166136261;
  for (let i = 0; i < count; i += 1) {
    const u = Math.trunc(up[i] ?? 0);
    const d = Math.trunc(down[i] ?? 0);
    h1 = Math.imul(h1 ^ (u & 0xffffffff), 16777619);
    h1 = Math.imul(h1 ^ ((u / 0x100000000) | 0), 16777619);
    h2 = Math.imul(h2 ^ (d & 0xffffffff), 16777619);
    h2 = Math.imul(h2 ^ ((d / 0x100000000) | 0), 16777619);
  }
  return `${count}:${h1 >>> 0}:${h2 >>> 0}|${width}x${height}@${dpr}|${themeKey}`;
}

/** 将 #rgb / #rrggbb / rgb(...) / rgba(...) 转换为带指定透明度的 rgba 字符串。 */
export function colorWithAlpha(color: string, alpha: number): string {
  const trimmed = color.trim();
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6})$/i.exec(trimmed);
  if (hex !== null) {
    const raw = hex[1]!;
    const full = raw.length === 3 ? raw.split('').map((c) => c + c).join('') : raw;
    const r = Number.parseInt(full.slice(0, 2), 16);
    const g = Number.parseInt(full.slice(2, 4), 16);
    const b = Number.parseInt(full.slice(4, 6), 16);
    return `rgba(${r}, ${g}, ${b}, ${alpha})`;
  }
  const rgb = /^rgba?\(\s*([\d.]+)\s*[,\s]\s*([\d.]+)\s*[,\s]\s*([\d.]+)/i.exec(trimmed);
  if (rgb !== null) {
    return `rgba(${rgb[1]}, ${rgb[2]}, ${rgb[3]}, ${alpha})`;
  }
  return trimmed;
}
