// cosmic-panel-spacer draws a minimal separator or blank spacer surface as a
// COSMIC panel applet using only the Go standard library and core Wayland
// protocols (wl_compositor, wl_shm, xdg_wm_base).
//
// Sunset criteria: remove this package once upstream cosmic-applets ships a
// built-in panel separator or spacer applet.
package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
)

const (
	wlDisplayID, wlRegistryID           uint32 = 1, 2
	opDisplaySync, opDisplayGetRegistry uint16 = 0, 1
	evDisplayError, evCallbackDone      uint16 = 0, 0
	opRegistryBind, evRegistryGlobal    uint16 = 0, 0
	opCompositorCreateSurface           uint16 = 0
	opShmCreatePool                     uint16 = 0
	shmFormatARGB8888                   uint32 = 0
	opShmPoolCreateBuffer               uint16 = 0
	opShmPoolDestroy                    uint16 = 1
	opSurfaceAttach, opSurfaceDamage    uint16 = 1, 2
	opSurfaceCommit, opBufferDestroy    uint16 = 6, 0
	opXdgWmBaseGetXdgSurface            uint16 = 2
	opXdgWmBasePong, evXdgWmBasePing    uint16 = 3, 0
	opXdgSurfaceGetToplevel             uint16 = 1
	opXdgSurfaceAckConfigure            uint16 = 4
	evXdgSurfaceConfigure               uint16 = 0
	opXdgToplevelSetAppID               uint16 = 3
	evXdgToplevelConfigure              uint16 = 0
	evXdgToplevelClose                  uint16 = 1
	defaultLineColorARGB                uint32 = 0x70383838
	maxSpacerDimension                  int32  = 512
	wlHeaderSize                               = 8
)

type config struct {
	appID  string
	width  int32
	height int32
	style  string
}

type wlGlobal struct {
	name    uint32
	iface   string
	version uint32
}

type spacerClient struct {
	conn                                          *net.UnixConn
	readBuf                                       []byte
	nextID                                        uint32
	cfg                                           config
	compositorID, shmID, xdgWmBaseID              uint32
	surfaceID, xdgSurfaceID, toplevelID, bufferID uint32
	pendingHeight, drawnWidth, drawnHeight        int32
}

func main() {
	if err := run(os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "cosmic-panel-spacer: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, stderr io.Writer) error {
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	conn, err := openWaylandConn()
	if err != nil {
		return err
	}
	defer conn.Close()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() {
		<-sigCh
		_ = conn.Close()
	}()

	return newSpacerClient(conn, cfg).serve()
}

func parseFlags(args []string, stderr io.Writer) (config, error) {
	fs := flag.NewFlagSet("cosmic-panel-spacer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	appID := fs.String("app-id", "dev.kachick.CosmicPanelSpacer1", "Wayland xdg_toplevel app_id")
	width := fs.Int("width", 9, "spacer width in pixels")
	height := fs.Int("height", 24, "default spacer height in pixels")
	style := fs.String("style", "line", "visual style: line or blank")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: cosmic-panel-spacer [--app-id <id>] [--width <px>] [--height <px>] [--style line|blank]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() > 0 {
		return config{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	if *appID == "" {
		return config{}, errors.New("--app-id must not be empty")
	}
	if *width < 1 || *width > int(maxSpacerDimension) || *height < 1 || *height > int(maxSpacerDimension) {
		return config{}, fmt.Errorf("--width and --height must be between 1 and %d", maxSpacerDimension)
	}
	if *style != "line" && *style != "blank" {
		return config{}, fmt.Errorf("--style must be line or blank, got %q", *style)
	}
	return config{appID: *appID, width: int32(*width), height: int32(*height), style: *style}, nil
}

func openWaylandConn() (*net.UnixConn, error) {
	if rawFD := os.Getenv("WAYLAND_SOCKET"); rawFD != "" {
		fd, err := strconv.Atoi(rawFD)
		if err != nil || fd < 0 {
			return nil, fmt.Errorf("invalid WAYLAND_SOCKET %q", rawFD)
		}
		f := os.NewFile(uintptr(fd), "wayland-socket")
		if f == nil {
			return nil, fmt.Errorf("invalid WAYLAND_SOCKET fd %d", fd)
		}
		_ = os.Unsetenv("WAYLAND_SOCKET")
		conn, err := net.FileConn(f)
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("attaching WAYLAND_SOCKET fd %d: %w", fd, err)
		}
		unixConn, ok := conn.(*net.UnixConn)
		if !ok {
			_ = conn.Close()
			return nil, errors.New("WAYLAND_SOCKET is not a unix socket")
		}
		return unixConn, nil
	}
	display := os.Getenv("WAYLAND_DISPLAY")
	if display == "" {
		return nil, errors.New("neither WAYLAND_SOCKET nor WAYLAND_DISPLAY is set")
	}
	socketPath := display
	if !filepath.IsAbs(socketPath) {
		runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
		if runtimeDir == "" {
			return nil, errors.New("XDG_RUNTIME_DIR is not set")
		}
		socketPath = filepath.Join(runtimeDir, display)
	}
	return net.DialUnix("unix", nil, &net.UnixAddr{Name: socketPath, Net: "unix"})
}

func newSpacerClient(conn *net.UnixConn, cfg config) *spacerClient {
	return &spacerClient{conn: conn, nextID: 3, cfg: cfg, pendingHeight: cfg.height}
}

func (c *spacerClient) allocID() uint32 {
	id := c.nextID
	c.nextID++
	return id
}

func (c *spacerClient) serve() error {
	if err := c.bindGlobals(); err != nil {
		return err
	}
	if err := c.createToplevel(); err != nil {
		return err
	}
	for {
		objID, op, payload, err := c.readMessage()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		done, err := c.handleEvent(objID, op, payload)
		if err != nil || done {
			return err
		}
	}
}

func (c *spacerClient) bindGlobals() error {
	if err := c.sendMsg(wlDisplayID, opDisplayGetRegistry, encodeU32(wlRegistryID)); err != nil {
		return err
	}
	syncID := c.allocID()
	if err := c.sendMsg(wlDisplayID, opDisplaySync, encodeU32(syncID)); err != nil {
		return err
	}
	var globals []wlGlobal
	for {
		objID, op, payload, err := c.readMessage()
		if err != nil {
			return err
		}
		if objID == wlDisplayID && op == evDisplayError {
			return parseDisplayError(payload)
		}
		if objID == wlRegistryID && op == evRegistryGlobal {
			g, err := parseRegistryGlobal(payload)
			if err != nil {
				return err
			}
			globals = append(globals, g)
		}
		if objID == syncID && op == evCallbackDone {
			break
		}
	}
	for _, g := range globals {
		var bindErr error
		switch g.iface {
		case "wl_compositor":
			c.compositorID = c.allocID()
			bindErr = c.bindGlobal(g.name, g.iface, min(g.version, 4), c.compositorID)
		case "wl_shm":
			c.shmID = c.allocID()
			bindErr = c.bindGlobal(g.name, g.iface, 1, c.shmID)
		case "xdg_wm_base":
			c.xdgWmBaseID = c.allocID()
			bindErr = c.bindGlobal(g.name, g.iface, 1, c.xdgWmBaseID)
		}
		if bindErr != nil {
			return bindErr
		}
	}
	if c.compositorID == 0 || c.shmID == 0 || c.xdgWmBaseID == 0 {
		return errors.New("compositor missing wl_compositor, wl_shm, or xdg_wm_base")
	}
	return nil
}

func (c *spacerClient) createToplevel() error {
	c.surfaceID = c.allocID()
	c.xdgSurfaceID = c.allocID()
	c.toplevelID = c.allocID()
	for _, req := range []struct {
		obj uint32
		op  uint16
		pl  []byte
	}{
		{c.compositorID, opCompositorCreateSurface, encodeU32(c.surfaceID)},
		{c.xdgWmBaseID, opXdgWmBaseGetXdgSurface, encodeU32(c.xdgSurfaceID, c.surfaceID)},
		{c.xdgSurfaceID, opXdgSurfaceGetToplevel, encodeU32(c.toplevelID)},
		{c.toplevelID, opXdgToplevelSetAppID, encodeString(c.cfg.appID)},
		{c.surfaceID, opSurfaceCommit, nil},
	} {
		if err := c.sendMsg(req.obj, req.op, req.pl); err != nil {
			return err
		}
	}
	return nil
}

func (c *spacerClient) handleEvent(objID uint32, op uint16, payload []byte) (bool, error) {
	switch objID {
	case wlDisplayID:
		if op == evDisplayError {
			return false, parseDisplayError(payload)
		}
	case c.xdgWmBaseID:
		if op == evXdgWmBasePing && len(payload) >= 4 {
			return false, c.sendMsg(c.xdgWmBaseID, opXdgWmBasePong, payload[:4])
		}
	case c.toplevelID:
		if op == evXdgToplevelConfigure && len(payload) >= 8 {
			if h := int32(binary.LittleEndian.Uint32(payload[4:8])); h > 0 && h <= maxSpacerDimension {
				c.pendingHeight = h
			}
		} else if op == evXdgToplevelClose {
			return true, nil
		}
	case c.xdgSurfaceID:
		if op == evXdgSurfaceConfigure && len(payload) >= 4 {
			if err := c.sendMsg(c.xdgSurfaceID, opXdgSurfaceAckConfigure, payload[:4]); err != nil {
				return false, err
			}
			return false, c.drawIfNeeded()
		}
	}
	return false, nil
}

func (c *spacerClient) drawIfNeeded() error {
	w, h := c.cfg.width, c.pendingHeight
	if h <= 0 {
		h = c.cfg.height
	}
	if c.bufferID != 0 && c.drawnWidth == w && c.drawnHeight == h {
		return nil
	}
	pixels := renderPixels(w, h, c.cfg.style)
	f, err := createShmFile(pixels)
	if err != nil {
		return err
	}
	defer f.Close()

	poolID := c.allocID()
	if err := c.sendMsgWithFD(c.shmID, opShmCreatePool, encodeU32(poolID, uint32(len(pixels))), int(f.Fd())); err != nil {
		return err
	}
	newBufferID := c.allocID()
	for _, req := range []struct {
		obj uint32
		op  uint16
		pl  []byte
	}{
		{poolID, opShmPoolCreateBuffer, encodeU32(newBufferID, 0, uint32(w), uint32(h), uint32(w*4), shmFormatARGB8888)},
		{poolID, opShmPoolDestroy, nil},
		{c.surfaceID, opSurfaceAttach, encodeU32(newBufferID, 0, 0)},
		{c.surfaceID, opSurfaceDamage, encodeU32(0, 0, uint32(w), uint32(h))},
		{c.surfaceID, opSurfaceCommit, nil},
	} {
		if err := c.sendMsg(req.obj, req.op, req.pl); err != nil {
			return err
		}
	}
	if c.bufferID != 0 {
		if err := c.sendMsg(c.bufferID, opBufferDestroy, nil); err != nil {
			return err
		}
	}
	c.bufferID, c.drawnWidth, c.drawnHeight = newBufferID, w, h
	return nil
}

func renderPixels(width, height int32, style string) []byte {
	buf := make([]byte, int(width)*int(height)*4)
	if style != "line" {
		return buf
	}
	x := width / 2
	margin := max(height/5, 2)
	if margin*2 >= height {
		margin = 0
	}
	for y := margin; y < height-margin; y++ {
		off := int(y*width+x) * 4
		binary.LittleEndian.PutUint32(buf[off:off+4], defaultLineColorARGB)
	}
	return buf
}

func createShmFile(data []byte) (*os.File, error) {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	f, err := os.CreateTemp(dir, "cosmic-panel-spacer-*")
	if err != nil {
		return nil, fmt.Errorf("creating shm file: %w", err)
	}
	_ = os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("writing shm buffer: %w", err)
	}
	return f, nil
}

func (c *spacerClient) bindGlobal(name uint32, iface string, version, newID uint32) error {
	var buf bytes.Buffer
	buf.Write(encodeU32(name))
	buf.Write(encodeString(iface))
	buf.Write(encodeU32(version, newID))
	return c.sendMsg(wlRegistryID, opRegistryBind, buf.Bytes())
}

func (c *spacerClient) sendMsg(objID uint32, op uint16, payload []byte) error {
	_, err := c.conn.Write(buildPacket(objID, op, payload))
	return err
}

func (c *spacerClient) sendMsgWithFD(objID uint32, op uint16, payload []byte, fd int) error {
	_, _, err := c.conn.WriteMsgUnix(buildPacket(objID, op, payload), syscall.UnixRights(fd), nil)
	return err
}

func buildPacket(objID uint32, op uint16, payload []byte) []byte {
	total := wlHeaderSize + len(payload)
	pkt := make([]byte, total)
	binary.LittleEndian.PutUint32(pkt[0:4], objID)
	binary.LittleEndian.PutUint32(pkt[4:8], (uint32(total)<<16)|uint32(op))
	copy(pkt[8:], payload)
	return pkt
}

func (c *spacerClient) readMessage() (uint32, uint16, []byte, error) {
	for {
		if len(c.readBuf) >= wlHeaderSize {
			objID := binary.LittleEndian.Uint32(c.readBuf[0:4])
			word := binary.LittleEndian.Uint32(c.readBuf[4:8])
			size, op := int(word>>16), uint16(word&0xffff)
			if size < wlHeaderSize {
				return 0, 0, nil, fmt.Errorf("invalid wayland message size %d", size)
			}
			if len(c.readBuf) >= size {
				payload := append([]byte(nil), c.readBuf[wlHeaderSize:size]...)
				c.readBuf = c.readBuf[size:]
				return objID, op, payload, nil
			}
		}
		tmp, oob := make([]byte, 4096), make([]byte, 1024)
		n, _, _, _, err := c.conn.ReadMsgUnix(tmp, oob)
		if n > 0 {
			c.readBuf = append(c.readBuf, tmp[:n]...)
		}
		if err != nil {
			return 0, 0, nil, err
		}
		if n == 0 {
			return 0, 0, nil, io.EOF
		}
	}
}

func encodeU32(vals ...uint32) []byte {
	buf := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(buf[i*4:i*4+4], v)
	}
	return buf
}

func encodeString(s string) []byte {
	rawLen := len(s) + 1
	padded := (rawLen + 3) &^ 3
	buf := make([]byte, 4+padded)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(rawLen))
	copy(buf[4:], s)
	return buf
}

func parseString(b []byte) (string, int, error) {
	if len(b) < 4 {
		return "", 0, errors.New("truncated wayland string")
	}
	n := int(binary.LittleEndian.Uint32(b[0:4]))
	padded := (n + 3) &^ 3
	if len(b) < 4+padded {
		return "", 0, errors.New("truncated wayland string payload")
	}
	s := string(b[4 : 4+n])
	if len(s) > 0 && s[len(s)-1] == 0 {
		s = s[:len(s)-1]
	}
	return s, 4 + padded, nil
}

func parseRegistryGlobal(payload []byte) (wlGlobal, error) {
	if len(payload) < 8 {
		return wlGlobal{}, errors.New("truncated registry global")
	}
	name := binary.LittleEndian.Uint32(payload[0:4])
	iface, consumed, err := parseString(payload[4:])
	if err != nil || len(payload) < 4+consumed+4 {
		return wlGlobal{}, errors.New("truncated registry global")
	}
	return wlGlobal{name: name, iface: iface, version: binary.LittleEndian.Uint32(payload[4+consumed : 4+consumed+4])}, nil
}

func parseDisplayError(payload []byte) error {
	if len(payload) < 12 {
		return errors.New("wayland display error")
	}
	objID := binary.LittleEndian.Uint32(payload[0:4])
	code := binary.LittleEndian.Uint32(payload[4:8])
	msg, _, _ := parseString(payload[8:])
	return fmt.Errorf("wayland error on object %d (code %d): %s", objID, code, msg)
}
