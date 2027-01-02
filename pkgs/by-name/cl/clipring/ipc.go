package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// Allow up to 24 MiB JSON lines so 16 MiB base64-encoded PNGs fit cleanly.
	maxIPCMessageBytes = 24 << 20
	clientDialTimeout  = 2 * time.Second
	clientIOTimeout    = 5 * time.Second
)

type ipcRequest struct {
	Op            string   `json:"op"`
	ID            string   `json:"id,omitzero"`
	IncludePinned bool     `json:"include_pinned,omitzero"`
	Paste         bool     `json:"paste,omitzero"`
	Backend       string   `json:"backend,omitzero"`
	Mime          string   `json:"mime,omitzero"`
	Mimes         []string `json:"mimes,omitzero"`
	DataB64       string   `json:"data_b64,omitzero"`
}

type ipcResponse struct {
	OK      bool           `json:"ok"`
	Error   string         `json:"error,omitzero"`
	Entries []entrySummary `json:"entries,omitzero"`
	Entry   *entry         `json:"entry,omitzero"`
	DataB64 string         `json:"data_b64,omitzero"`
	Pinned  bool           `json:"pinned,omitzero"`
	Backend string         `json:"backend,omitzero"`
	Total   int            `json:"total,omitzero"`
	PinCnt  int            `json:"pinned_count,omitzero"`
}

type bridgeCommand struct {
	Op      string `json:"op"`
	Mime    string `json:"mime"`
	DataB64 string `json:"data_b64"`
	Paste   bool   `json:"paste,omitzero"`
}

func defaultSocketPath() (string, error) {
	if runtimeDir := os.Getenv("XDG_RUNTIME_DIR"); runtimeDir != "" {
		return filepath.Join(runtimeDir, "clipring", "daemon.sock"), nil
	}
	return "", errors.New("XDG_RUNTIME_DIR is not set")
}

type clipboardSetter interface {
	SetClipboard(mime string, data []byte, paste bool) error
	Name() string
}

type bridgeClient struct {
	name string
	conn net.Conn
	mu   sync.Mutex
}

func (b *bridgeClient) Name() string {
	return b.name
}

func (b *bridgeClient) SetClipboard(mime string, data []byte, paste bool) error {
	cmd := bridgeCommand{
		Op:      "set_clipboard",
		Mime:    mime,
		DataB64: base64.StdEncoding.EncodeToString(data),
		Paste:   paste,
	}
	payload, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')

	b.mu.Lock()
	defer b.mu.Unlock()
	_ = b.conn.SetWriteDeadline(time.Now().Add(clientIOTimeout))
	_, err = b.conn.Write(payload)
	return err
}

type daemon struct {
	store      *store
	socketPath string
	log        *slog.Logger

	mu      sync.RWMutex
	wayland clipboardSetter
	bridge  *bridgeClient
}

func newDaemon(st *store, socketPath string, log *slog.Logger) *daemon {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &daemon{
		store:      st,
		socketPath: socketPath,
		log:        log,
	}
}

func (d *daemon) setWaylandBackend(w clipboardSetter) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.wayland = w
}

func (d *daemon) setBridge(b *bridgeClient) {
	d.mu.Lock()
	old := d.bridge
	d.bridge = b
	d.mu.Unlock()

	if old != nil && old != b {
		_ = old.conn.Close()
	}
}

func (d *daemon) clearBridge(b *bridgeClient) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.bridge == b {
		d.bridge = nil
	}
}

func (d *daemon) activeBackend() clipboardSetter {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.wayland != nil {
		return d.wayland
	}
	if d.bridge != nil {
		return d.bridge
	}
	return nil
}

func (d *daemon) backendName() string {
	if b := d.activeBackend(); b != nil {
		return b.Name()
	}
	return "waiting"
}

func (d *daemon) listenAndServe(ctx context.Context) error {
	dir := filepath.Dir(d.socketPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating runtime directory %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("setting permissions on %s: %w", dir, err)
	}
	if err := os.Remove(d.socketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing stale socket %s: %w", d.socketPath, err)
	}

	ln, err := net.Listen("unix", d.socketPath)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", d.socketPath, err)
	}
	if err := os.Chmod(d.socketPath, 0o600); err != nil {
		_ = ln.Close()
		return fmt.Errorf("setting permissions on socket %s: %w", d.socketPath, err)
	}

	go func() {
		<-ctx.Done()
		_ = ln.Close()
		_ = os.Remove(d.socketPath)
	}()

	d.log.Info("listening", "socket", d.socketPath)

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accepting connection: %w", err)
		}
		go d.handleConn(ctx, conn)
	}
}

func (d *daemon) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	reader := bufio.NewReaderSize(conn, 64*1024)
	line, err := readBoundedLine(reader, maxIPCMessageBytes)
	if err != nil {
		return
	}

	var req ipcRequest
	if err := json.Unmarshal(line, &req); err != nil {
		_ = writeJSONLine(conn, ipcResponse{Error: fmt.Sprintf("invalid json: %v", err)})
		return
	}

	if req.Op == "bridge_hello" {
		d.handleBridge(ctx, conn, reader, req.Backend)
		return
	}

	resp := d.handleRequest(req)
	_ = writeJSONLine(conn, resp)
}

func (d *daemon) handleBridge(ctx context.Context, conn net.Conn, reader *bufio.Reader, name string) {
	if name == "" {
		name = "gnome-shell"
	}
	bc := &bridgeClient{
		name: "bridge:" + name,
		conn: conn,
	}
	d.setBridge(bc)
	defer d.clearBridge(bc)

	d.log.Info("bridge connected", "backend", bc.name)
	defer d.log.Info("bridge disconnected", "backend", bc.name)

	go func() {
		<-ctx.Done()
		_ = conn.Close()
	}()

	for {
		line, err := readBoundedLine(reader, maxIPCMessageBytes)
		if err != nil {
			return
		}
		var ev ipcRequest
		if err := json.Unmarshal(line, &ev); err != nil {
			d.log.Warn("ignoring malformed bridge message", "err", err)
			continue
		}
		if ev.Op != "bridge_event" {
			continue
		}
		if isSensitiveMimeTypes(ev.Mimes) {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(ev.DataB64)
		if err != nil {
			d.log.Warn("ignoring bridge event with invalid base64", "err", err)
			continue
		}
		d.store.add(ev.Mime, raw)
	}
}

func (d *daemon) handleRequest(req ipcRequest) ipcResponse {
	switch req.Op {
	case "list":
		return ipcResponse{
			OK:      true,
			Entries: d.store.list(),
		}
	case "get":
		e, raw, err := d.store.get(req.ID)
		if err != nil {
			return ipcResponse{Error: err.Error()}
		}
		return ipcResponse{
			OK:      true,
			Entry:   &e,
			DataB64: base64.StdEncoding.EncodeToString(raw),
		}
	case "select":
		e, raw, err := d.store.get(req.ID)
		if err != nil {
			return ipcResponse{Error: err.Error()}
		}
		backend := d.activeBackend()
		if backend == nil {
			return ipcResponse{Error: "no active clipboard backend (enable GNOME extension or Wayland data-control)"}
		}
		if err := backend.SetClipboard(e.MimeType, raw, req.Paste); err != nil {
			return ipcResponse{Error: fmt.Sprintf("setting clipboard via %s: %v", backend.Name(), err)}
		}
		d.store.add(e.MimeType, raw)
		return ipcResponse{OK: true}
	case "pin":
		pinned, err := d.store.setPinned(req.ID, true)
		if err != nil {
			return ipcResponse{Error: err.Error()}
		}
		return ipcResponse{OK: true, Pinned: pinned}
	case "unpin":
		pinned, err := d.store.setPinned(req.ID, false)
		if err != nil {
			return ipcResponse{Error: err.Error()}
		}
		return ipcResponse{OK: true, Pinned: pinned}
	case "toggle_pin":
		pinned, err := d.store.togglePinned(req.ID)
		if err != nil {
			return ipcResponse{Error: err.Error()}
		}
		return ipcResponse{OK: true, Pinned: pinned}
	case "delete":
		if err := d.store.delete(req.ID); err != nil {
			return ipcResponse{Error: err.Error()}
		}
		return ipcResponse{OK: true}
	case "clear":
		if err := d.store.clear(req.IncludePinned); err != nil {
			return ipcResponse{Error: err.Error()}
		}
		return ipcResponse{OK: true}
	case "status":
		total, pinned := d.store.counts()
		return ipcResponse{
			OK:      true,
			Backend: d.backendName(),
			Total:   total,
			PinCnt:  pinned,
		}
	default:
		return ipcResponse{Error: fmt.Sprintf("unknown op %q", req.Op)}
	}
}

func callDaemon(socketPath string, req ipcRequest) (ipcResponse, error) {
	conn, err := net.DialTimeout("unix", socketPath, clientDialTimeout)
	if err != nil {
		return ipcResponse{}, fmt.Errorf("connecting to clipring daemon (%s): %w", socketPath, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(clientIOTimeout))

	if err := writeJSONLine(conn, req); err != nil {
		return ipcResponse{}, err
	}
	reader := bufio.NewReaderSize(conn, 64*1024)
	line, err := readBoundedLine(reader, maxIPCMessageBytes)
	if err != nil {
		return ipcResponse{}, fmt.Errorf("reading daemon response: %w", err)
	}
	var resp ipcResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return ipcResponse{}, fmt.Errorf("decoding daemon response: %w", err)
	}
	if !resp.OK {
		if resp.Error == "" {
			return resp, errors.New("daemon returned error")
		}
		return resp, errors.New(resp.Error)
	}
	return resp, nil
}

func writeJSONLine(w io.Writer, v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	_, err = w.Write(payload)
	return err
}

func readBoundedLine(r *bufio.Reader, limit int) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		if len(buf)+len(chunk) > limit {
			return nil, errors.New("ipc message exceeds size limit")
		}
		buf = append(buf, chunk...)
		if !isPrefix {
			return buf, nil
		}
	}
}
