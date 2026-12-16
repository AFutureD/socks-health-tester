package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/proxypulse/healthcore/internal/config"
	"github.com/proxypulse/healthcore/internal/monitor"
	"github.com/proxypulse/healthcore/internal/probe"
	"github.com/proxypulse/healthcore/internal/types"
)

func (s *Server) handleMonitors(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "方法不支持")
		return
	}

	var req types.StartMonitorRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("请求体解析失败: %v", err))
		return
	}

	parsed, mappings, err := config.ParseRawConfig(req.RawYAML)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	filter := make(map[string]struct{}, len(req.NodeNames))
	for _, n := range req.NodeNames {
		filter[n] = struct{}{}
	}

	tasks := make([]probe.NodeTask, 0, len(parsed.Nodes))
	for i, node := range parsed.Nodes {
		if len(filter) > 0 {
			if _, ok := filter[node.Name]; !ok {
				continue
			}
		}
		tasks = append(tasks, probe.NodeTask{
			Node:    node,
			Mapping: mappings[i],
		})
	}
	if len(tasks) == 0 {
		writeError(w, http.StatusBadRequest, "没有匹配的待监控节点")
		return
	}

	monID := newID()
	sess, err := monitor.NewSession(monID, tasks, req.Config)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	// Stop any previous active monitor so resources stay gentle and clean
	s.mu.Lock()
	for id, old := range s.monitors {
		old.Stop()
		delete(s.monitors, id)
	}
	s.monitors[monID] = sess
	s.mu.Unlock()

	sess.Start()

	writeJSON(w, http.StatusAccepted, types.StartMonitorResponse{
		MonitorID:  monID,
		TotalNodes: sess.NodeCount(),
	})
}

func (s *Server) handleMonitorByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/monitors/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "监控会话不存在")
		return
	}
	monID := parts[0]

	s.mu.Lock()
	sess, ok := s.monitors[monID]
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "未找到该持续巡检会话")
		return
	}

	// GET /api/v1/monitors/{id}
	if len(parts) == 1 && r.Method == http.MethodGet {
		st, cycle, totalProbes, stats, incidents := sess.Snapshot()
		writeJSON(w, http.StatusOK, map[string]any{
			"monitorId":   sess.ID,
			"state":       st,
			"cycle":       cycle,
			"totalProbes": totalProbes,
			"nodes":       stats,
			"incidents":   incidents,
		})
		return
	}

	if len(parts) == 2 {
		switch parts[1] {
		case "pause":
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "方法不支持")
				return
			}
			sess.Pause()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": sess.StateString()})
			return
		case "resume":
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "方法不支持")
				return
			}
			sess.Resume()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": sess.StateString()})
			return
		case "stop":
			if r.Method != http.MethodPost {
				writeError(w, http.StatusMethodNotAllowed, "方法不支持")
				return
			}
			sess.Stop()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": sess.StateString()})
			return
		case "events":
			if r.Method != http.MethodGet {
				writeError(w, http.StatusMethodNotAllowed, "方法不支持")
				return
			}
			s.serveMonitorSSE(w, r, sess)
			return
		}
	}

	writeError(w, http.StatusNotFound, "未知监控接口路径")
}

func (s *Server) serveMonitorSSE(w http.ResponseWriter, r *http.Request, sess *monitor.Session) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "不支持流式推送")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	sendEvent := func(ev types.MonitorEvent) {
		b, err := json.Marshal(ev)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, string(b))
		flusher.Flush()
	}

	ch, done := sess.Subscribe()
	// Emit current snapshot of every node immediately upon connecting
	st, cycle, totalProbes, stats, _ := sess.Snapshot()
	for i := range stats {
		nodeCopy := stats[i]
		sendEvent(types.MonitorEvent{
			Type:        "monitor_sample",
			MonitorID:   sess.ID,
			State:       st,
			Cycle:       cycle,
			TotalProbes: totalProbes,
			NodeStats:   &nodeCopy,
		})
	}
	if done || ch == nil {
		return
	}
	defer sess.Unsubscribe(ch)

	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepAlive.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			sendEvent(ev)
			if ev.Type == "monitor_stopped" {
				return
			}
		}
	}
}
