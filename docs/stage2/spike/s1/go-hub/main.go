// S1 最小 hub（Go 版）：HTTP + SSE + SQLite(WAL) + unix socket JSONL + 嵌入静态资源。
// 行为契约见 ../CONTRACT.md；与 node-hub/hub.js 保持行为一致，用于运行内存/体积/启动对比。
//
// 设计要点：
//   - 单文件入口，静态资源通过 go:embed 打进二进制，运行时不依赖外部文件；
//   - SQLite 用纯 Go 驱动 modernc.org/sqlite，CGO_ENABLED=0 即可静态编译、可交叉编译；
//   - 默认值对齐 Node 版：--data-dir ./spike-data、--http-port 18080、
//     --socket <data-dir>/hub.sock。
package main

import (
	"bufio"
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed assets/index.html assets/app.js
var embeddedAssets embed.FS

const (
	defaultDataDir  = "./spike-data"
	defaultHTTPPort = 18080

	createMessagesTable = `CREATE TABLE IF NOT EXISTS messages(id INTEGER PRIMARY KEY AUTOINCREMENT, text TEXT NOT NULL, ts TEXT NOT NULL)`
	defaultListLimit    = 100
	maxListLimit        = 1000

	ssePingInterval = 15 * time.Second
	sseBufferSize   = 1024

	shutdownTimeout = 3 * time.Second
)

type config struct {
	dataDir  string
	httpPort int
	socket   string
}

type message struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
	TS   string `json:"ts"`
}

type messagesResponse struct {
	Messages []message `json:"messages"`
}

type createMessageResponse struct {
	OK bool  `json:"ok"`
	ID int64 `json:"id"`
}

// resultFrame 是 hello_result / ready_result 的响应帧，字段顺序与 Node 版 JSON.stringify 一致。
type resultFrame struct {
	Type string `json:"type"`
	OK   bool   `json:"ok"`
}

// server 聚合 HTTP 与 unix socket 两侧的运行时状态。
type server struct {
	db        *sql.DB
	indexHTML []byte
	appJS     []byte

	// SSE 订阅者：每个连接一个带缓冲 channel，广播时非阻塞投递（缓冲满则丢弃该帧）。
	sseMu    sync.Mutex
	sseConns map[chan []byte]struct{}

	// unix socket 连接表，仅用于维护连接数并在退出时统一清理。
	agentCount atomic.Int32
	agentMu    sync.Mutex
	agentConns map[net.Conn]struct{}

	shutdownOnce sync.Once
	shutdownCh   chan struct{}
}

func newServer(db *sql.DB) (*server, error) {
	indexHTML, err := embeddedAssets.ReadFile("assets/index.html")
	if err != nil {
		return nil, fmt.Errorf("read embedded index.html: %w", err)
	}
	appJS, err := embeddedAssets.ReadFile("assets/app.js")
	if err != nil {
		return nil, fmt.Errorf("read embedded app.js: %w", err)
	}
	return &server{
		db:         db,
		indexHTML:  indexHTML,
		appJS:      appJS,
		sseConns:   make(map[chan []byte]struct{}),
		agentConns: make(map[net.Conn]struct{}),
		shutdownCh: make(chan struct{}),
	}, nil
}

// ---------------------------------------------------------------------------
// CLI 参数
// ---------------------------------------------------------------------------

// parseArgs 按 CONTRACT 解析 `--key value` / `--key=value`；未传的参数走与 Node 版一致的默认值。
func parseArgs(argv []string) (config, error) {
	raw := make(map[string]string, 4)
	for i := 0; i < len(argv); i++ {
		token := argv[i]
		if !strings.HasPrefix(token, "--") {
			continue
		}
		key := strings.TrimPrefix(token, "--")
		if eq := strings.IndexByte(key, '='); eq >= 0 {
			raw[key[:eq]] = key[eq+1:]
			continue
		}
		value := ""
		if i+1 < len(argv) && !strings.HasPrefix(argv[i+1], "--") {
			value = argv[i+1]
			i++
		}
		raw[key] = value
	}

	cfg := config{
		dataDir:  defaultDataDir,
		httpPort: defaultHTTPPort,
	}
	if v := raw["data-dir"]; v != "" {
		cfg.dataDir = v
	}
	if v := raw["http-port"]; v != "" {
		port, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return config{}, fmt.Errorf("invalid --http-port %q: %w", v, err)
		}
		cfg.httpPort = port
	}
	if cfg.httpPort < 1 || cfg.httpPort > 65535 {
		return config{}, fmt.Errorf("invalid --http-port %d: out of range 1..65535", cfg.httpPort)
	}

	dataDir, err := filepath.Abs(cfg.dataDir)
	if err != nil {
		return config{}, fmt.Errorf("resolve --data-dir %q: %w", cfg.dataDir, err)
	}
	cfg.dataDir = dataDir

	cfg.socket = filepath.Join(cfg.dataDir, "hub.sock")
	if v := raw["socket"]; v != "" {
		cfg.socket = v
	}
	socketPath, err := filepath.Abs(cfg.socket)
	if err != nil {
		return config{}, fmt.Errorf("resolve --socket %q: %w", cfg.socket, err)
	}
	cfg.socket = socketPath

	return cfg, nil
}

// ---------------------------------------------------------------------------
// HTTP
// ---------------------------------------------------------------------------

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/health":
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case "/api/messages":
		switch r.Method {
		case http.MethodGet:
			s.handleListMessages(w, r)
		case http.MethodPost:
			s.handleCreateMessage(w, r)
		default:
			writeJSON(w, http.StatusNotFound, map[string]bool{"ok": false})
		}
	case "/api/events":
		s.handleEvents(w, r)
	case "/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(s.indexHTML)
	case "/assets/app.js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(s.appJS)
	default:
		writeJSON(w, http.StatusNotFound, map[string]bool{"ok": false})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		body = []byte(`{"ok":false}`)
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// parseLimit 对齐 Node 版：默认 100；非法值回落 100；下限 1、上限 1000。
func parseLimit(raw string) int {
	limit := defaultListLimit
	if raw == "" {
		return limit
	}
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return limit
	}
	limit = int(math.Trunc(value))
	if limit < 1 {
		limit = 1
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	return limit
}

func (s *server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	limit := parseLimit(r.URL.Query().Get("limit"))
	rows, err := s.db.Query(`SELECT id, text, ts FROM messages ORDER BY id ASC LIMIT ?`, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]bool{"ok": false})
		return
	}
	defer rows.Close()

	messages := make([]message, 0, min(limit, 64))
	for rows.Next() {
		var item message
		if err := rows.Scan(&item.ID, &item.Text, &item.TS); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]bool{"ok": false})
			return
		}
		messages = append(messages, item)
	}
	if err := rows.Err(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]bool{"ok": false})
		return
	}
	writeJSON(w, http.StatusOK, messagesResponse{Messages: messages})
}

func (s *server) handleCreateMessage(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]bool{"ok": false})
		return
	}
	text := extractText(body)
	ts := nowTS()

	result, err := s.db.Exec(`INSERT INTO messages(text, ts) VALUES(?, ?)`, text, ts)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]bool{"ok": false})
		return
	}
	id, err := result.LastInsertId()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]bool{"ok": false})
		return
	}
	s.broadcast(id)
	writeJSON(w, http.StatusCreated, createMessageResponse{OK: true, ID: id})
}

// extractText 对齐 Node 版语义：body 非法或没有 text 字段时写入空字符串。
func extractText(body []byte) string {
	var payload struct {
		Text json.RawMessage `json:"text"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	raw := payload.Text
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '"':
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return ""
		}
		return text
	case 'n': // null
		return ""
	default: // number / bool 等按 JSON 字面量写入，与 JS String() 对简单标量的结果一致
		return string(raw)
	}
}

func nowTS() string {
	return time.Now().UTC().Format("2006-01-02T15:04:05.000") + "Z"
}

// ---------------------------------------------------------------------------
// SSE
// ---------------------------------------------------------------------------

func (s *server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]bool{"ok": false})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	flusher.Flush()

	events := s.subscribeEvents()
	defer s.unsubscribeEvents(events)

	ticker := time.NewTicker(ssePingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.shutdownCh:
			return
		case payload := <-events:
			if _, err := w.Write(payload); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *server) subscribeEvents() chan []byte {
	events := make(chan []byte, sseBufferSize)
	s.sseMu.Lock()
	s.sseConns[events] = struct{}{}
	s.sseMu.Unlock()
	return events
}

func (s *server) unsubscribeEvents(events chan []byte) {
	s.sseMu.Lock()
	delete(s.sseConns, events)
	s.sseMu.Unlock()
}

func (s *server) broadcast(id int64) {
	payload := []byte(`data: {"topic":"message","id":` + strconv.FormatInt(id, 10) + "}\n\n")
	s.sseMu.Lock()
	for events := range s.sseConns {
		select {
		case events <- payload:
		default: // 慢客户端：丢弃该帧，避免阻塞写入路径
		}
	}
	s.sseMu.Unlock()
}

// ---------------------------------------------------------------------------
// Unix socket（JSONL）
// ---------------------------------------------------------------------------

// listenUnix 先清理残留 socket 文件再监听，行为对齐 Node 版启动时的 unlink。
func listenUnix(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("remove stale socket %s: %w", path, err)
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("listen unix %s: %w", path, err)
	}
	return listener, nil
}

func (s *server) serveAgents(listener net.Listener) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go s.handleAgent(conn)
	}
}

func (s *server) handleAgent(conn net.Conn) {
	s.agentMu.Lock()
	s.agentConns[conn] = struct{}{}
	s.agentMu.Unlock()
	s.agentCount.Add(1)
	defer func() {
		s.agentMu.Lock()
		delete(s.agentConns, conn)
		s.agentMu.Unlock()
		s.agentCount.Add(-1)
		_ = conn.Close()
	}()

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	writer := bufio.NewWriter(conn)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var frame struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			continue // 非法帧忽略，与 Node 版一致
		}
		var reply *resultFrame
		switch frame.Type {
		case "hello":
			reply = &resultFrame{Type: "hello_result", OK: true}
		case "ready":
			reply = &resultFrame{Type: "ready_result", OK: true}
		}
		if reply == nil {
			continue // deliver_result 等帧按契约无需响应
		}
		payload, err := json.Marshal(reply)
		if err != nil {
			continue
		}
		if _, err := writer.Write(payload); err != nil {
			return
		}
		if err := writer.WriteByte('\n'); err != nil {
			return
		}
		if err := writer.Flush(); err != nil {
			return
		}
	}
}

// ---------------------------------------------------------------------------
// 生命周期
// ---------------------------------------------------------------------------

func main() {
	cfg, err := parseArgs(os.Args[1:])
	if err != nil {
		fatal(err)
	}
	if err := run(cfg); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "hub: %v\n", err)
	os.Exit(1)
}

func run(cfg config) error {
	if err := os.MkdirAll(cfg.dataDir, 0o755); err != nil {
		return fmt.Errorf("create data dir %s: %w", cfg.dataDir, err)
	}

	dbPath := filepath.Join(cfg.dataDir, "spike.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return fmt.Errorf("open sqlite %s: %w", dbPath, err)
	}
	// node:sqlite 是单连接同步访问；这里同样只保留一个连接，语义与内存占用都更接近。
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode = WAL`); err != nil {
		_ = db.Close()
		return fmt.Errorf("enable sqlite WAL %s: %w", dbPath, err)
	}
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000`); err != nil {
		_ = db.Close()
		return fmt.Errorf("set sqlite busy_timeout %s: %w", dbPath, err)
	}
	if _, err := db.Exec(createMessagesTable); err != nil {
		_ = db.Close()
		return fmt.Errorf("create messages table %s: %w", dbPath, err)
	}

	srv, err := newServer(db)
	if err != nil {
		_ = db.Close()
		return err
	}

	httpListener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", cfg.httpPort))
	if err != nil {
		_ = db.Close()
		return fmt.Errorf("listen http 127.0.0.1:%d: %w", cfg.httpPort, err)
	}
	agentListener, err := listenUnix(cfg.socket)
	if err != nil {
		_ = httpListener.Close()
		_ = db.Close()
		return err
	}

	httpServer := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(httpListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()
	go srv.serveAgents(agentListener)

	port := cfg.httpPort
	if tcpAddr, ok := httpListener.Addr().(*net.TCPAddr); ok {
		port = tcpAddr.Port
	}
	fmt.Fprintf(os.Stdout, "READY http://127.0.0.1:%d\n", port)

	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(signals)

	select {
	case <-signals:
	case err := <-serveErr:
		srv.shutdown(httpServer, agentListener, db, cfg.socket)
		return fmt.Errorf("http server: %w", err)
	}

	srv.shutdown(httpServer, agentListener, db, cfg.socket)
	return nil
}

// shutdown 对齐 Node 版优雅退出：停监听、断 SSE / agent 连接、关库、删 socket，最后退出码 0。
func (s *server) shutdown(httpServer *http.Server, agentListener net.Listener, db *sql.DB, socketPath string) {
	s.shutdownOnce.Do(func() { close(s.shutdownCh) })

	if agentListener != nil {
		_ = agentListener.Close()
	}
	s.agentMu.Lock()
	for conn := range s.agentConns {
		_ = conn.Close()
	}
	s.agentMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		_ = httpServer.Close()
	}

	_ = db.Close()
	_ = os.Remove(socketPath)
}
