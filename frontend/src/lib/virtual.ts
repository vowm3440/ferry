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
  threshold = 60,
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
