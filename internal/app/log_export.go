package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"ferry/internal/telemetry"
)

func (l *Logs) Export(ctx context.Context, path string) error {
	entries, err := l.session.collectLogs(ctx, true, true, telemetry.LogCapacity)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".ferry-log-*")
	if err != nil {
		return errors.New("无法创建日志临时文件")
	}
	defer os.Remove(file.Name())
	err = writeLogEntries(ctx, file, entries)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil || ctx.Err() != nil {
		return errors.New("日志写入未完成")
	}
	if err = publishLogFile(file.Name(), path); err != nil {
		return errors.New("无法创建日志文件，请选择尚不存在的文件")
	}
	return nil
}

func writeLogEntries(ctx context.Context, file *os.File, entries []telemetry.LogEntry) error {
	buf := bufio.NewWriter(file)
	encoder := json.NewEncoder(buf)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := encoder.Encode(entry); err != nil {
			return errors.New("日志导出失败")
		}
	}
	if buf.Flush() != nil || file.Sync() != nil {
		return errors.New("日志文件写入失败")
	}
	return nil
}
