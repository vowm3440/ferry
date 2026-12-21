/*
 * 固定行高虚拟列表窗口计算（纯函数，无 DOM 依赖，便于单元测试与复用）。
 */

export interface VirtualRange {
  readonly start: number;
  readonly end: number;
  readonly topPx: number;
  readonly bottomPx: number;
}

/**
 * 计算当前滚动位置应当渲染的元素下标区间 [start, end) 以及上下占位高度。
 * 列表条目数不超过 threshold 时直接全量渲染，避免小列表引入多余空白。
 */
export function virtualRange(
  total: number,
  scrollTop: number,
  viewportHeight: number,
  rowHeight: number,
  overscan = 10,
  threshold = 50,
): VirtualRange {
  if (total <= 0) return { start: 0, end: 0, topPx: 0, bottomPx: 0 };
  if (total <= threshold || rowHeight <= 0 || viewportHeight <= 0) {
    return { start: 0, end: total, topPx: 0, bottomPx: 0 };
  }
  const safeTop = Math.max(0, scrollTop);
  const first = Math.floor(safeTop / rowHeight);
  const visible = Math.ceil(viewportHeight / rowHeight);
  const start = Math.max(0, first - overscan);
  const end = Math.min(total, first + visible + overscan);
  return {
    start,
    end,
    topPx: start * rowHeight,
    bottomPx: Math.max(0, (total - end) * rowHeight),
  };
}

/**
 * 变高虚拟列表窗口计算（用于可能换行的多行日志等列表），基于前缀和二分定位区间。
 */
export function variableVirtualRange(
  heights: readonly number[],
  scrollTop: number,
  viewportHeight: number,
  overscan = 16,
  threshold = 50,
  cachedOffsets?: Float64Array,
): VirtualRange {
  const total = heights.length;
  if (total <= 0) return { start: 0, end: 0, topPx: 0, bottomPx: 0 };
  if (total <= threshold || viewportHeight <= 0) {
    return { start: 0, end: total, topPx: 0, bottomPx: 0 };
  }
  const offsets = cachedOffsets?.length === total + 1 ? cachedOffsets : buildVariableOffsets(heights);
  const totalPx = offsets[total];
  const safeTop = Math.max(0, scrollTop);
  const bottomEdge = safeTop + viewportHeight;

  let lo = 0;
  let hi = total;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (offsets[mid + 1] <= safeTop) lo = mid + 1;
    else hi = mid;
  }
  const first = lo;

  lo = first;
  hi = total;
  while (lo < hi) {
    const mid = (lo + hi) >>> 1;
    if (offsets[mid] < bottomEdge) lo = mid + 1;
    else hi = mid;
  }
  const last = lo;

  const start = Math.max(0, first - overscan);
  const end = Math.min(total, last + overscan);
  return {
    start,
    end,
    topPx: offsets[start],
    bottomPx: Math.max(0, totalPx - offsets[end]),
  };
}

/** Build the prefix sums used by variable-height virtual lists. */
export function buildVariableOffsets(heights: readonly number[]): Float64Array {
  const offsets = new Float64Array(heights.length + 1);
  for (let i = 0; i < heights.length; i += 1) {
    offsets[i + 1] = offsets[i] + Math.max(1, heights[i] ?? 1);
  }
  return offsets;
}

/** 根据消息内容与当前列宽估算等宽多行日志条目的渲染高度。 */
export function estimateLogRowHeight(message: string, charsPerLine: number, lineHeight = 22): number {
  const width = Math.max(24, Math.floor(charsPerLine));
  let lines = 0;
  let start = 0;
  while (start <= message.length) {
    let end = message.indexOf('\n', start);
    if (end < 0) end = message.length;
    lines += Math.max(1, Math.ceil((end - start) / width));
    if (end === message.length) break;
    start = end + 1;
  }
  return Math.max(1, lines) * lineHeight;
}
