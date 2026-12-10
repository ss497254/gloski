package master

import (
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/logstore"
)

// openLogStore starts storing the master's and the agents' log lines. A master
// that cannot open its log store still runs; it just logs to stdout only.
func (t *Tower) openLogStore() {
	store, err := logstore.Open(filepath.Join(t.cfg.DataDir, "logs.db"))
	if err != nil {
		logger.Warn("Log store unavailable, logs go to stdout only: %v", err)
		return
	}
	t.logStore = store
	logger.SetSink(store.Writer())
	t.agentService.SetLogHook(func(deviceID string, lines [][]byte) {
		for _, line := range lines {
			store.Add(logstore.SourceAgent, deviceID, line)
		}
	})
}

func (t *Tower) closeLogStore() {
	if t.logStore == nil {
		return
	}
	logger.SetSink(nil)
	_ = t.logStore.Close()
}

// handleLogs returns stored log lines, newest first. Every filter is optional.
func (t *Tower) handleLogs(w http.ResponseWriter, r *http.Request) {
	if t.logStore == nil {
		httpapi.InternalError(w, "the log store is not available", "")
		return
	}
	query := r.URL.Query()
	before, _ := strconv.ParseInt(query.Get("before"), 10, 64)
	after, _ := strconv.ParseInt(query.Get("after"), 10, 64)
	limit, _ := strconv.Atoi(query.Get("limit"))
	entries, err := t.logStore.Query(r.Context(), logstore.Filter{
		DeviceID: query.Get("device"),
		Source:   query.Get("source"),
		Level:    query.Get("level"),
		Trace:    query.Get("trace"),
		Kind:     query.Get("kind"),
		SpanID:   query.Get("span_id"),
		Code:     query.Get("code"),
		Text:     query.Get("q"),
		Before:   before,
		After:    after,
		Limit:    limit,
	})
	if err != nil {
		httpapi.InternalError(w, "failed to read logs", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, map[string]any{"logs": entries})
}
