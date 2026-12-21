package app

import (
	"context"
	"errors"
	"time"

	"ferry/internal/telemetry"
)

type Logs struct{ session *Session }

func (s *Session) Logs() *Logs { return &Logs{s} }
func (l *Logs) Pause(_ context.Context, on bool) error {
	l.session.inspection.mu.Lock()
	defer l.session.inspection.mu.Unlock()
	if l.session.inspection.view.demand.Revision == 0 {
		l.session.inspection.logsPaused = on
	}
	return nil
}

func (l *Logs) Snapshot(ctx context.Context, limit int) ([]telemetry.LogEntry, error) {
	if limit < 1 || limit > telemetry.LogCapacity {
		return nil, errors.New("日志数量须在 1 到 5000 之间")
	}
	return l.session.collectLogs(ctx, false, true, limit)
}

func (s *Session) pollLogs(ctx context.Context, push bool) error {
	_, err := s.collectLogs(ctx, push, false, 0)
	return err
}

// AppendAppLog records a GUI/app-level telemetry log entry without disturbing
// the core log cursor.
func (s *Session) AppendAppLog(level, message string) {
	s.inspection.mu.Lock()
	s.inspection.displaySeq++
	entry := telemetry.LogEntry{
		Seq:     s.inspection.displaySeq,
		Time:    time.Now().UnixMilli(),
		Level:   level,
		Message: message,
	}
	s.inspection.logs = append(s.inspection.logs, entry)
	s.inspection.trimLogs()
	push := s.inspection.canPushLogs()
	s.inspection.mu.Unlock()
	if push {
		s.emit("logs:entry", []telemetry.LogEntry{entry})
	}
}

func (i *inspectionState) trimLogs() {
	if discard := len(i.logs) - telemetry.LogCapacity; discard > 0 {
		kept := len(i.logs) - discard
		copy(i.logs, i.logs[discard:])
		clear(i.logs[kept:])
		i.logs = i.logs[:kept]
	}
}

// Called with mu held. Modern documents express pause through revisioned demand.
func (i *inspectionState) canPushLogs() bool {
	visible := i.view.window == 0 || i.view.visible
	enabled := i.view.demand.Revision != 0 || !i.logsPaused
	return visible && enabled && (!i.demandGated || i.logsActive)
}

func (l *Logs) SetLevel(ctx context.Context, level string) error {
	l.session.mu.Lock()
	defer l.session.mu.Unlock()
	next := l.session.snapshot()
	next.Config.Log.Level = level
	if err := next.Config.Validate(); err != nil {
		return errors.New("日志级别无效")
	}
	state, err := l.session.remote.Status(ctx)
	if err != nil {
		return errors.New("无法确认内核状态，日志设置未更改")
	}
	if state.Status == "starting" {
		return errors.New("内核正在启动，请稍后重试")
	}
	running := state.Status == "running"
	if running {
		inspector, err := l.session.inspector()
		if err != nil {
			return err
		}
		if err := inspector.SetLogLevel(ctx, level); err != nil {
			return err
		}
	}
	next.Settings.LogLevel = level
	if err := l.session.commit(next); err != nil {
		if running {
			inspector, inspectErr := l.session.inspector()
			rollback, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if inspectErr != nil || inspector.SetLogLevel(rollback, l.session.config.Log.Level) != nil {
				return errors.New("日志设置保存失败且回退失败，请重新启动内核")
			}
		}
		return err
	}
	return nil
}
