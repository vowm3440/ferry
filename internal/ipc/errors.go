package ipc

import (
	"errors"
	"strings"
)

// UserError marks a sanitized, user-facing domain error that is safe to return
// across the IPC boundary instead of the generic fallback message.
type UserError struct {
	msg string
}

func NewUserError(msg string) error {
	clean := sanitizeUserMessage(msg)
	if clean == "" {
		clean = "内核操作失败，请检查配置或端口占用"
	}
	return UserError{msg: clean}
}

func (e UserError) Error() string       { return e.msg }
func (e UserError) UserMessage() string { return e.msg }

type userMessager interface {
	UserMessage() string
}

func UserErrorMessage(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	var um userMessager
	if !errors.As(err, &um) {
		return "", false
	}
	clean := sanitizeUserMessage(um.UserMessage())
	if clean == "" {
		return "", false
	}
	return clean, true
}

func sanitizeUserMessage(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		count++
		if count >= 240 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}
