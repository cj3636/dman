package server

import (
	"net/http"
	"strings"

	"git.tyss.io/cj3636/dman/internal/logx"
	"git.tyss.io/cj3636/dman/internal/storage"
)

func writeServerError(w http.ResponseWriter, logger *logx.Logger, op string, err error, code int, attrs ...any) {
	msg := storage.DescribeError(err)
	if code == 0 {
		code = http.StatusInternalServerError
	}
	logAttrs := append([]any{"op", op, "err", msg}, attrs...)
	if logger != nil {
		logger.Error("request failed", logAttrs...)
	}
	http.Error(w, op+": "+msg, code)
}

func statusForStorageError(err error) int {
	msg := strings.ToLower(storage.DescribeError(err))
	switch {
	case strings.Contains(msg, "not found"):
		return http.StatusNotFound
	case strings.Contains(msg, "path too long"), strings.Contains(msg, "path traversal"), strings.Contains(msg, "absolute path"), strings.Contains(msg, "empty path"):
		return http.StatusBadRequest
	case strings.Contains(msg, "authentication"), strings.Contains(msg, "permission"):
		return http.StatusInternalServerError
	default:
		return http.StatusInternalServerError
	}
}
