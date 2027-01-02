package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	wlDisplayID  uint32 = 1
	wlRegistryID uint32 = 2
	wlSyncCBID   uint32 = 3

	// wl_display requests
	opDisplaySync        uint16 = 0
	opDisplayGetRegistry uint16 = 1

	// wl_display events
	evDisplayError    uint16 = 0
	evDisplayDeleteID uint16 = 1

	// wl_registry requests & events
	opRegistryBind   uint16 = 0
	evRegistryGlobal uint16 = 0

	// wl_callback events
	evCallbackDone uint16 = 0

	// ext_data_control_manager_v1 and zwlr_data_control_manager_v1 share identical opcodes.
	opDCMCreateDataSource uint16 = 0
	opDCMGetDataDevice    uint16 = 1
	opDCMDestroy          uint16 = 2

	// ext_data_control_device_v1 (v1) and zwlr_data_control_device_v1 (v2) share identical opcodes.
	opDCDSetSelection        uint16 = 0
	opDCDDestroy             uint16 = 1
	opDCDSetPrimarySelection uint16 = 2
	evDCDDataOffer           uint16 = 0
	evDCDSelection           uint16 = 1
	evDCDFinished            uint16 = 2
	evDCDPrimarySelection    uint16 = 3

	// ext_data_control_source_v1 and zwlr_data_control_source_v1 share identical opcodes.
	opDCSOffer     uint16 = 0
	opDCSDestroy   uint16 = 1
	evDCSSend      uint16 = 0
	evDCSCancelled uint16 = 1

	// ext_data_control_offer_v1 and zwlr_data_control_offer_v1 share identical opcodes.
	opDCOReceive uint16 = 0
	opDCODestroy uint16 = 1
	evDCOOffer   uint16 = 0

	ifaceExtDataControl = "ext_data_control_manager_v1"
	ifaceWlrDataControl = "zwlr_data_control_manager_v1"
	ifaceWlSeat         = "wl_seat"

	waylandTransferTimeout = 3 * time.Second
)

var errWaylandUnsupported = errors.New("compositor does not expose ext_data_control_manager_v1 or zwlr_data_control_manager_v1")

type wlGlobal struct {
	name    uint32
	iface   string
	version uint32
}

type wlSourceData struct {
	mime string
	data []byte
}

type waylandClient struct {
	conn            *net.UnixConn
	protocol        string
	supportsPrimary bool
	log             *slog.Logger
	onCopy          func(mime string, data []byte)

	writeMu   sync.Mutex
	nextID    uint32
	managerID uint32
	seatID    uint32
	deviceID  uint32

	// Wire reader state
	readBuf []byte
	oobFDs  []int

	// Active offers and owned sources
	offers    map[uint32][]string
	sourcesMu sync.Mutex
	sources   map[uint32]wlSourceData
}

func waylandSocketPath() (string, error) {
	display := os.Getenv("WAYLAND_DISPLAY")
	if display == "" {
		return "", errors.New("WAYLAND_DISPLAY is not set")
	}
	if filepath.IsAbs(display) {
		return display, nil
	}
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	return filepath.Join(runtimeDir, display), nil
}

// connectWaylandDataControl connects to the Wayland compositor and binds
// ext_data_control_manager_v1 (preferred) or zwlr_data_control_manager_v1.
// Returns errWaylandUnsupported on compositors like GNOME Mutter that omit both.
func connectWaylandDataControl(socketPath string, log *slog.Logger, onCopy func(mime string, data []byte)) (*waylandClient, error) {
	addr := &net.UnixAddr{Name: socketPath, Net: "unix"}
	conn, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		return nil, fmt.Errorf("dialing wayland socket %s: %w", socketPath, err)
	}

	c := &waylandClient{
		conn:    conn,
		log:     log,
		onCopy:  onCopy,
		nextID:  4,
		offers:  make(map[uint32][]string),
		sources: make(map[uint32]wlSourceData),
	}

	// Request registry and round-trip with sync to discover all globals.
	if err := c.sendMsg(wlDisplayID, opDisplayGetRegistry, encodeUint32(wlRegistryID), nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := c.sendMsg(wlDisplayID, opDisplaySync, encodeUint32(wlSyncCBID), nil); err != nil {
		_ = conn.Close()
		return nil, err
	}

	var globals []wlGlobal
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		objID, opcode, body, err := c.readMsg()
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("wayland registry handshake: %w", err)
		}
		if objID == wlDisplayID && opcode == evDisplayError {
			_ = conn.Close()
			return nil, parseDisplayError(body)
		}
		if objID == wlRegistryID && opcode == evRegistryGlobal {
			if g, ok := parseRegistryGlobal(body); ok {
				globals = append(globals, g)
			}
		}
		if objID == wlSyncCBID && opcode == evCallbackDone {
			break
		}
	}
	_ = conn.SetReadDeadline(time.Time{})

	var seat, extMgr, wlrMgr *wlGlobal
	for i := range globals {
		g := &globals[i]
		switch g.iface {
		case ifaceWlSeat:
			if seat == nil {
				seat = g
			}
		case ifaceExtDataControl:
			extMgr = g
		case ifaceWlrDataControl:
			wlrMgr = g
		}
	}

	chosen := extMgr
	if chosen == nil {
		chosen = wlrMgr
	}
	if chosen == nil || seat == nil {
		_ = conn.Close()
		return nil, errWaylandUnsupported
	}

	bindVer := uint32(1)
	if chosen.iface == ifaceExtDataControl {
		c.supportsPrimary = true
	} else if chosen.version >= 2 {
		bindVer = 2
		c.supportsPrimary = true
	}

	c.protocol = chosen.iface
	c.seatID = c.allocID()
	c.managerID = c.allocID()
	c.deviceID = c.allocID()

	if err := c.sendMsg(wlRegistryID, opRegistryBind, encodeRegistryBind(seat.name, seat.iface, 1, c.seatID), nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := c.sendMsg(wlRegistryID, opRegistryBind, encodeRegistryBind(chosen.name, chosen.iface, bindVer, c.managerID), nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	deviceArgs := append(encodeUint32(c.deviceID), encodeUint32(c.seatID)...)
	if err := c.sendMsg(c.managerID, opDCMGetDataDevice, deviceArgs, nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return c, nil
}

func (c *waylandClient) Name() string {
	return "wayland:" + c.protocol
}

func (c *waylandClient) Close() error {
	return c.conn.Close()
}

func (c *waylandClient) allocID() uint32 {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	id := c.nextID
	c.nextID++
	return id
}

func (c *waylandClient) run(ctx context.Context) error {
	go func() {
		<-ctx.Done()
		_ = c.conn.Close()
	}()

	defer func() {
		closeFDs(c.oobFDs)
		c.oobFDs = nil
	}()

	for {
		objID, opcode, body, err := c.readMsg()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}

		switch {
		case objID == wlDisplayID && opcode == evDisplayError:
			return parseDisplayError(body)

		case objID == wlDisplayID && opcode == evDisplayDeleteID:

		case objID == c.deviceID && opcode == evDCDDataOffer:
			if len(body) >= 4 {
				offerID := binary.LittleEndian.Uint32(body[:4])
				c.offers[offerID] = nil
			}

		case objID == c.deviceID && opcode == evDCDSelection:
			if len(body) >= 4 {
				offerID := binary.LittleEndian.Uint32(body[:4])
				c.handleSelection(offerID)
			}

		case objID == c.deviceID && opcode == evDCDFinished:
			return errors.New("wayland data device finished")

		case objID == c.deviceID && opcode == evDCDPrimarySelection:
			if len(body) >= 4 {
				offerID := binary.LittleEndian.Uint32(body[:4])
				c.discardOffer(offerID)
			}

		default:
			if mimes, isOffer := c.offers[objID]; isOffer && opcode == evDCOOffer {
				if mime, _, ok := decodeString(body); ok {
					c.offers[objID] = append(mimes, mime)
				}
				continue
			}

			c.sourcesMu.Lock()
			src, isSource := c.sources[objID]
			c.sourcesMu.Unlock()
			if isSource {
				switch opcode {
				case evDCSSend:
					c.handleSourceSend(src, body, c.popFD())
				case evDCSCancelled:
					c.sourcesMu.Lock()
					delete(c.sources, objID)
					c.sourcesMu.Unlock()
					_ = c.sendMsg(objID, opDCSDestroy, nil, nil)
				}
				continue
			}
		}
	}
}

func (c *waylandClient) discardOffer(offerID uint32) {
	if offerID == 0 {
		return
	}
	delete(c.offers, offerID)
	_ = c.sendMsg(offerID, opDCODestroy, nil, nil)
}

func (c *waylandClient) handleSelection(offerID uint32) {
	if offerID == 0 {
		return
	}
	mimes := c.offers[offerID]
	delete(c.offers, offerID)

	if isSensitiveMimeTypes(mimes) {
		_ = c.sendMsg(offerID, opDCODestroy, nil, nil)
		return
	}

	mime, ok := selectPreferredMime(mimes)
	if !ok {
		_ = c.sendMsg(offerID, opDCODestroy, nil, nil)
		return
	}

	r, w, err := os.Pipe()
	if err != nil {
		_ = c.sendMsg(offerID, opDCODestroy, nil, nil)
		return
	}

	err = c.sendMsg(offerID, opDCOReceive, encodeString(mime), []int{int(w.Fd())})
	_ = w.Close()
	_ = c.sendMsg(offerID, opDCODestroy, nil, nil)
	if err != nil {
		_ = r.Close()
		return
	}

	limit := int64(maxTextBytes)
	if strings.EqualFold(mime, mimeImagePNG) {
		limit = maxImageBytes
	}

	go func() {
		defer r.Close()
		_ = r.SetReadDeadline(time.Now().Add(waylandTransferTimeout))
		data, readErr := io.ReadAll(io.LimitReader(r, limit+1))
		if readErr != nil || len(data) == 0 || int64(len(data)) > limit {
			return
		}
		if c.onCopy != nil {
			c.onCopy(mime, data)
		}
	}()
}

func (c *waylandClient) handleSourceSend(src wlSourceData, body []byte, fd int) {
	if fd < 0 {
		return
	}
	_, _, _ = decodeString(body)

	payload := bytes.Clone(src.data)
	go func() {
		f := os.NewFile(uintptr(fd), "wl-send-pipe")
		defer f.Close()
		_ = f.SetWriteDeadline(time.Now().Add(waylandTransferTimeout))
		_, _ = f.Write(payload)
	}()
}

func (c *waylandClient) popFD() int {
	if len(c.oobFDs) == 0 {
		return -1
	}
	fd := c.oobFDs[0]
	c.oobFDs = c.oobFDs[1:]
	return fd
}

func (c *waylandClient) createDataSource(mime string, data []byte, offers []string) (uint32, error) {
	srcID := c.allocID()

	c.sourcesMu.Lock()
	c.sources[srcID] = wlSourceData{mime: mime, data: data}
	c.sourcesMu.Unlock()

	if err := c.sendMsg(c.managerID, opDCMCreateDataSource, encodeUint32(srcID), nil); err != nil {
		c.sourcesMu.Lock()
		delete(c.sources, srcID)
		c.sourcesMu.Unlock()
		return 0, err
	}

	for _, m := range offers {
		if err := c.sendMsg(srcID, opDCSOffer, encodeString(m), nil); err != nil {
			c.sourcesMu.Lock()
			delete(c.sources, srcID)
			c.sourcesMu.Unlock()
			return 0, err
		}
	}
	return srcID, nil
}

func (c *waylandClient) SetClipboard(mime string, data []byte, paste bool) error {
	cloned := bytes.Clone(data)

	isImage := strings.EqualFold(mime, mimeImagePNG)
	var offers []string
	if isImage {
		offers = []string{mimeImagePNG}
	} else {
		offers = []string{mimeTextUTF8, "text/plain", "UTF8_STRING"}
	}

	clipboardSrcID, err := c.createDataSource(mime, cloned, offers)
	if err != nil {
		return err
	}
	if err := c.sendMsg(c.deviceID, opDCDSetSelection, encodeUint32(clipboardSrcID), nil); err != nil {
		return err
	}

	// Also update PRIMARY so Shift+Insert pastes into terminal emulators.
	// Use a separate data source because reusing a source triggers a used_source protocol error.
	if !isImage && c.supportsPrimary {
		primarySrcID, err := c.createDataSource(mime, cloned, offers)
		if err != nil {
			return err
		}
		if err := c.sendMsg(c.deviceID, opDCDSetPrimarySelection, encodeUint32(primarySrcID), nil); err != nil {
			return err
		}
	}

	if paste {
		go triggerWaylandPaste(isImage, c.log)
	}
	return nil
}

// waylandPasteArgs returns wtype arguments for pasting.
// Press the modifier key before -M so compositors like cosmic-comp that apply
// virtual keyboard keymaps lazily on the first key event do not wipe out the
// modifier mask before the paste key arrives.
func waylandPasteArgs(isImage bool) []string {
	if isImage {
		return []string{"-P", "Control_L", "-M", "ctrl", "-k", "v", "-m", "ctrl", "-p", "Control_L"}
	}
	return []string{"-P", "Shift_L", "-M", "shift", "-k", "Insert", "-m", "shift", "-p", "Shift_L"}
}

// triggerWaylandPaste sends a paste chord via wtype when available on Wayland
// compositors like COSMIC. Missing wtype is logged and ignored so copying still succeeds.
func triggerWaylandPaste(isImage bool, log *slog.Logger) {
	wtypeBin, err := exec.LookPath("wtype")
	if err != nil {
		if log != nil {
			log.Warn("wtype not found; skipping paste", "err", err)
		}
		return
	}
	// Wait briefly for the Ghostty popup window to close and return focus.
	time.Sleep(150 * time.Millisecond)
	args := waylandPasteArgs(isImage)
	if out, err := exec.Command(wtypeBin, args...).CombinedOutput(); err != nil && log != nil {
		log.Warn("wtype paste failed", "err", err, "output", strings.TrimSpace(string(out)))
	}
}

func (c *waylandClient) sendMsg(objID uint32, opcode uint16, args []byte, fds []int) error {
	msgLen := 8 + len(args)
	if msgLen > 0xffff {
		return errors.New("wayland message too large")
	}
	msg := make([]byte, msgLen)
	binary.LittleEndian.PutUint32(msg[0:4], objID)
	binary.LittleEndian.PutUint32(msg[4:8], (uint32(msgLen)<<16)|uint32(opcode))
	copy(msg[8:], args)

	var oob []byte
	if len(fds) > 0 {
		oob = syscall.UnixRights(fds...)
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, _, err := c.conn.WriteMsgUnix(msg, oob, nil)
	return err
}

func (c *waylandClient) readMsg() (objID uint32, opcode uint16, body []byte, err error) {
	for len(c.readBuf) < 8 {
		if err := c.fillBuf(); err != nil {
			return 0, 0, nil, err
		}
	}
	objID = binary.LittleEndian.Uint32(c.readBuf[0:4])
	sizeOp := binary.LittleEndian.Uint32(c.readBuf[4:8])
	msgLen := int(sizeOp >> 16)
	opcode = uint16(sizeOp & 0xffff)
	if msgLen < 8 {
		return 0, 0, nil, fmt.Errorf("invalid wayland message length %d", msgLen)
	}
	for len(c.readBuf) < msgLen {
		if err := c.fillBuf(); err != nil {
			return 0, 0, nil, err
		}
	}
	body = bytes.Clone(c.readBuf[8:msgLen])
	c.readBuf = c.readBuf[msgLen:]
	return objID, opcode, body, nil
}

func (c *waylandClient) fillBuf() error {
	var data [4096]byte
	var oob [256]byte
	n, oobn, _, _, err := c.conn.ReadMsgUnix(data[:], oob[:])
	if err != nil {
		return err
	}
	if n == 0 && oobn == 0 {
		return io.EOF
	}
	c.readBuf = append(c.readBuf, data[:n]...)
	if oobn > 0 {
		msgs, parseErr := syscall.ParseSocketControlMessage(oob[:oobn])
		if parseErr == nil {
			for _, m := range msgs {
				if parsedFDs, fdErr := syscall.ParseUnixRights(&m); fdErr == nil {
					c.oobFDs = append(c.oobFDs, parsedFDs...)
				}
			}
		}
	}
	return nil
}

func closeFDs(fds []int) {
	for _, fd := range fds {
		_ = syscall.Close(fd)
	}
}

func encodeUint32(v uint32) []byte {
	var b [4]byte
	binary.LittleEndian.PutUint32(b[:], v)
	return b[:]
}

func encodeString(s string) []byte {
	rawLen := len(s) + 1
	padded := (rawLen + 3) &^ 3
	buf := make([]byte, 4+padded)
	binary.LittleEndian.PutUint32(buf[0:4], uint32(rawLen))
	copy(buf[4:], s)
	return buf
}

func decodeString(b []byte) (string, int, bool) {
	if len(b) < 4 {
		return "", 0, false
	}
	rawLen := int(binary.LittleEndian.Uint32(b[0:4]))
	padded := (rawLen + 3) &^ 3
	if rawLen == 0 || 4+padded > len(b) {
		return "", 0, false
	}
	s := string(b[4 : 4+rawLen-1])
	return s, 4 + padded, true
}

func encodeRegistryBind(name uint32, iface string, version, newID uint32) []byte {
	var buf []byte
	buf = append(buf, encodeUint32(name)...)
	buf = append(buf, encodeString(iface)...)
	buf = append(buf, encodeUint32(version)...)
	buf = append(buf, encodeUint32(newID)...)
	return buf
}

func parseRegistryGlobal(body []byte) (wlGlobal, bool) {
	if len(body) < 8 {
		return wlGlobal{}, false
	}
	name := binary.LittleEndian.Uint32(body[0:4])
	iface, n, ok := decodeString(body[4:])
	if !ok || 4+n+4 > len(body) {
		return wlGlobal{}, false
	}
	version := binary.LittleEndian.Uint32(body[4+n : 4+n+4])
	return wlGlobal{name: name, iface: iface, version: version}, true
}

func parseDisplayError(body []byte) error {
	if len(body) < 8 {
		return errors.New("wayland display error")
	}
	objID := binary.LittleEndian.Uint32(body[0:4])
	code := binary.LittleEndian.Uint32(body[4:8])
	msg, _, _ := decodeString(body[8:])
	return fmt.Errorf("wayland display error (object=%d code=%d): %s", objID, code, msg)
}
