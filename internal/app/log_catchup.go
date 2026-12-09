package app

import (
	"context"
	"errors"

	"ferry/internal/ipc"
	"ferry/internal/telemetry"
)

var errLogGap = errors.New("部分内核日志已被覆盖，请重新读取当前保留的日志")
var errLogRange = errors.New("内核日志来源或范围已变更，请重新读取")

type logBatch struct {
	source string
	cursor int64
	high   int64
	rows   []telemetry.LogEntry
	gap    bool
}

func (b *logBatch) read(ctx context.Context, r ipc.LogPager, all bool) error {
	q := telemetry.LogPageRequest{After: b.cursor, Source: b.source, Limit: telemetry.LogPageSize}
	for range (telemetry.LogCapacity + telemetry.LogPageSize - 1) / telemetry.LogPageSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		p, err := r.LogPage(ctx, q)
		if err != nil {
			return err
		}
		if p.Source == "" && q.Through == 0 && p.High == 0 && len(p.Entries) == 0 {
			if b.cursor < b.high {
				return errLogRange
			}
			return nil // no live transport; GUI and previously collected records remain readable
		}
		if err := b.accept(p, q); err != nil {
			return err
		}
		if !all || b.cursor == p.High {
			return nil
		}
		q.Source, q.Through, q.After = b.source, p.High, b.cursor
	}
	return errLogRange
}

func (b *logBatch) accept(p telemetry.LogPage, q telemetry.LogPageRequest) error {
	if p.Source == "" || p.Oldest < 1 || p.High < 0 || len(p.Entries) > q.Limit || p.High-p.Oldest >= telemetry.LogCapacity {
		return errLogRange
	}
	if q.Through > 0 {
		if p.Source != q.Source || p.High != q.Through {
			return errLogRange
		}
		if p.Oldest-1 > b.cursor {
			return errLogGap
		}
	} else if p.Source != b.source || p.Oldest-1 > b.cursor {
		b.gap = b.source != "" && (p.Oldest-1 > b.cursor || b.cursor < b.high)
		b.source, b.cursor = p.Source, p.Oldest-1
	}
	b.high = p.High
	if b.cursor > p.High || int64(len(p.Entries)) != min(int64(q.Limit), p.High-b.cursor) {
		return errLogRange
	}
	for _, entry := range p.Entries {
		if entry.Seq != b.cursor+1 {
			return errLogRange
		}
		b.rows = append(b.rows, entry)
		b.cursor = entry.Seq
	}
	return nil
}

func (s *Session) collectLogs(ctx context.Context, push, all bool, limit int) ([]telemetry.LogEntry, error) {
	reader, ok := s.remote.(ipc.LogPager)
	if !ok {
		return nil, errors.New("当前内核不支持分页读取日志")
	}
	i := &s.inspection
	i.logRead.Lock()
	i.mu.Lock()
	batch := logBatch{source: i.logSource, cursor: i.logCursor, high: i.logHigh}
	i.mu.Unlock()
	if err := batch.read(ctx, reader, all); err != nil {
		if limit == 0 && errors.Is(err, errLogGap) {
			i.mu.Lock()
			i.logGap = true
			i.mu.Unlock()
		}
		i.logRead.Unlock()
		return nil, err
	}
	result, gap := i.commitLogs(&batch, limit)
	i.logRead.Unlock()
	if push {
		s.pushLogs(batch.rows)
	}
	if gap {
		return nil, errLogGap
	}
	return result, nil
}

func (i *inspectionState) commitLogs(b *logBatch, limit int) ([]telemetry.LogEntry, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.logSource, i.logCursor, i.logHigh = b.source, b.cursor, b.high
	i.logGap = i.logGap || b.gap
	for k := range b.rows {
		i.displaySeq++
		b.rows[k].Seq = i.displaySeq
	}
	i.logs = append(i.logs, b.rows...)
	i.trimLogs()
	if limit == 0 {
		return nil, i.logGap
	}
	gap := i.logGap
	i.logGap = false
	return append([]telemetry.LogEntry{}, i.logs[max(0, len(i.logs)-limit):]...), gap
}

func (s *Session) pushLogs(rows []telemetry.LogEntry) {
	for start := 0; start < len(rows); start += 20 {
		s.inspection.mu.Lock()
		active := s.inspection.canPushLogs()
		s.inspection.mu.Unlock()
		if !active {
			return
		}
		s.emit("logs:entry", rows[start:min(start+20, len(rows))])
	}
}
