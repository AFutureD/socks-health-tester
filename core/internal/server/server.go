package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/proxypulse/healthcore/internal/config"
	"github.com/proxypulse/healthcore/internal/monitor"
	"github.com/proxypulse/healthcore/internal/probe"
	"github.com/proxypulse/healthcore/internal/types"
)

const CoreVersion = "1.0.0"
const MihomoVersion = "1.19.29"

type runState struct {
	id         string
	cancel     context.CancelFunc
	totalNodes int
	mu         sync.Mutex
	done       bool
	events     []types.RunEvent
	reports    []types.NodeHealthReport
	subs       map[chan types.RunEvent]struct{}
}

func (rs *runState) publish(ev types.RunEvent) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	rs.events = append(rs.events, ev)
	if ev.Report != nil {
		rs.reports = append(rs.reports, *ev.Report)
	}
	if ev.Type == "run_completed" || ev.Type == "run_cancelled" || ev.Type == "error" {
		rs.done = true
	}
	for ch := range rs.subs {
		select {
		case ch <- ev:
		default:
			// Slow subscriber drop protection; buffered history retains all events
		}
	}
	if rs.done {
		for ch := range rs.subs {
			close(ch)
			delete(rs.subs, ch)
		}
	}
}

func (rs *runState) subscribe() ([]types.RunEvent, chan types.RunEvent, bool) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	history := make([]types.RunEvent, len(rs.events))
	copy(history, rs.events)
	if rs.done {
		return history, nil, true
	}
	ch := make(chan types.RunEvent, 128)
	rs.subs[ch] = struct{}{}
	return history, ch, false
}

func (rs *runState) unsubscribe(ch chan types.RunEvent) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if _, ok := rs.subs[ch]; ok {
		delete(rs.subs, ch)
		close(ch)
	}
}

// Server exposes the mihomo health testing engine over localhost HTTP + SSE.
type Server struct {
	token      string
	startedAt  time.Time
	shutdownFn func()
	mu         sync.Mutex
	runs       map[string]*runState
	monitors   map[string]*monitor.Session
}

// New creates a new authenticated core API server.
func New(token string, shutdownFn func()) *Server {
	return &Server{
		token:      token,
		startedAt:  time.Now(),
		shutdownFn: shutdownFn,
		runs:       make(map[string]*runState),
		monitors:   make(map[string]*monitor.Session),
	}
}

// Handler returns the HTTP handler with Bearer token authentication.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", s.handleHealth)
	mux.HandleFunc("/api/v1/profile/parse", s.handleParseProfile)
	mux.HandleFunc("/api/v1/runs", s.handleRuns)
	mux.HandleFunc("/api/v1/runs/", s.handleRunByID)
	mux.HandleFunc("/api/v1/monitors", s.handleMonitors)
	mux.HandleFunc("/api/v1/monitors/", s.handleMonitorByID)
	mux.HandleFunc("/api/v1/shutdown", s.handleShutdown)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			writeError(w, http.StatusUnauthorized, "未授权访问")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) authorized(r *http.Request) bool {
	if s.token == "" {
		return true
	}
	provided := ""
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		provided = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	} else if q := r.URL.Query().Get("token"); q != "" {
		provided = q
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) == 1
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "方法不支持")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"coreVersion":   CoreVersion,
		"mihomoVersion": MihomoVersion,
		"uptimeSec":     int64(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) handleParseProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "方法不支持")
		return
	}
	var req types.ParseProfileRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024*1024)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("请求体解析失败: %v", err))
		return
	}

	raw := req.Content
	sourceName := ""
	if strings.TrimSpace(req.URL) != "" {
		fetched, name, err := config.FetchSubscription(r.Context(), req.URL, req.UserAgent)
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		raw = fetched
		sourceName = name
	}

	parsed, _, err := config.ParseRawConfig(raw)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	parsed.SourceName = sourceName
	writeJSON(w, http.StatusOK, parsed)
}

func (s *Server) handleRuns(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "方法不支持")
		return
	}
	var req types.StartRunRequest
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
		writeError(w, http.StatusBadRequest, "没有匹配的待测节点")
		return
	}

	req.Config.Normalize()
	runID := newID()
	runCtx, cancel := context.WithCancel(context.Background())

	rs := &runState{
		id:         runID,
		cancel:     cancel,
		totalNodes: len(tasks),
		subs:       make(map[chan types.RunEvent]struct{}),
	}

	s.mu.Lock()
	// Keep memory bounded: retain at most last 10 runs
	if len(s.runs) >= 10 {
		for k, old := range s.runs {
			old.mu.Lock()
			isDone := old.done
			old.mu.Unlock()
			if isDone {
				delete(s.runs, k)
				break
			}
		}
	}
	s.runs[runID] = rs
	s.mu.Unlock()

	go func() {
		defer cancel()
		probe.RunAll(runCtx, runID, tasks, req.Config, rs.publish)
	}()

	writeJSON(w, http.StatusAccepted, types.StartRunResponse{
		RunID:      runID,
		TotalNodes: len(tasks),
	})
}

func (s *Server) handleRunByID(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/runs/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "任务不存在")
		return
	}
	runID := parts[0]

	s.mu.Lock()
	rs, ok := s.runs[runID]
	s.mu.Unlock()
	if !ok {
		writeError(w, http.StatusNotFound, "未找到该检测任务")
		return
	}

	// GET /api/v1/runs/{id}
	if len(parts) == 1 && r.Method == http.MethodGet {
		rs.mu.Lock()
		resp := map[string]any{
			"runId":      rs.id,
			"totalNodes": rs.totalNodes,
			"done":       rs.done,
			"reports":    rs.reports,
		}
		rs.mu.Unlock()
		writeJSON(w, http.StatusOK, resp)
		return
	}

	// POST /api/v1/runs/{id}/cancel
	if len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost {
		rs.cancel()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "runId": runID})
		return
	}

	// GET /api/v1/runs/{id}/events (SSE stream)
	if len(parts) == 2 && parts[1] == "events" && r.Method == http.MethodGet {
		s.serveSSE(w, r, rs)
		return
	}

	writeError(w, http.StatusNotFound, "未知接口路径")
}

func (s *Server) serveSSE(w http.ResponseWriter, r *http.Request, rs *runState) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "不支持流式推送")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	sendEvent := func(ev types.RunEvent) {
		b, err := json.Marshal(ev)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, string(b))
		flusher.Flush()
	}

	history, ch, done := rs.subscribe()
	for _, ev := range history {
		sendEvent(ev)
	}
	if done || ch == nil {
		return
	}
	defer rs.unsubscribe(ch)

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
			if ev.Type == "run_completed" || ev.Type == "run_cancelled" || ev.Type == "error" {
				return
			}
		}
	}
}

func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "方法不支持")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	if s.shutdownFn != nil {
		go func() {
			time.Sleep(100 * time.Millisecond)
			s.shutdownFn()
		}()
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
