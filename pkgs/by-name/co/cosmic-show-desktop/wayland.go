package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"
)

const (
	wlDisplayID  uint32 = 1
	wlRegistryID uint32 = 2

	// wl_display requests & events
	opDisplaySync        uint16 = 0
	opDisplayGetRegistry uint16 = 1
	evDisplayError       uint16 = 0
	evDisplayDeleteID    uint16 = 1

	// wl_registry requests & events
	opRegistryBind   uint16 = 0
	evRegistryGlobal uint16 = 0

	// wl_callback events
	evCallbackDone uint16 = 0

	// ext_foreign_toplevel_list_v1
	ifaceExtForeignToplevelList        = "ext_foreign_toplevel_list_v1"
	evForeignListToplevel       uint16 = 0
	evForeignHandleClosed       uint16 = 0
	evForeignHandleIdentifier   uint16 = 4

	// zcosmic_toplevel_info_v1
	ifaceCosmicToplevelInfo              = "zcosmic_toplevel_info_v1"
	opCosmicInfoGetCosmicToplevel uint16 = 1
	evCosmicInfoDone              uint16 = 2
	evCosmicHandleClosed          uint16 = 0
	evCosmicHandleWorkspaceEnter  uint16 = 6
	evCosmicHandleWorkspaceLeave  uint16 = 7
	evCosmicHandleState           uint16 = 8
	evCosmicHandleExtWorkspaceIn  uint16 = 10
	evCosmicHandleExtWorkspaceOut uint16 = 11
	cosmicToplevelStateMinimized  uint32 = 1
	cosmicToplevelStateSticky     uint32 = 4

	// zcosmic_toplevel_manager_v1
	ifaceCosmicToplevelManager          = "zcosmic_toplevel_manager_v1"
	evCosmicManagerCapabilities  uint16 = 0
	opCosmicManagerSetMinimized  uint16 = 5
	opCosmicManagerUnsetMinimize uint16 = 6
	cosmicManagerCapMinimize     uint32 = 4

	// ext_workspace_manager_v1 (paired with zcosmic_toplevel_info_v1 v3)
	ifaceExtWorkspaceManager        = "ext_workspace_manager_v1"
	evExtWorkspaceGroup      uint16 = 0
	evExtWorkspace           uint16 = 1
	evExtWorkspaceState      uint16 = 3
	evExtWorkspaceRemoved    uint16 = 5
	extWorkspaceStateActive  uint32 = 1

	// zcosmic_workspace_manager_v1 (fallback paired with zcosmic_toplevel_info_v1 v2)
	ifaceCosmicWorkspaceManager          = "zcosmic_workspace_manager_v1"
	evCosmicWorkspaceGroup        uint16 = 0
	evCosmicWorkspaceGroupNewWS   uint16 = 3
	evCosmicWorkspaceState        uint16 = 2
	evCosmicWorkspaceRemove       uint16 = 4
	cosmicWorkspaceStateActiveVal uint32 = 0

	waylandTimeout = 3 * time.Second
)

type wlGlobal struct {
	name    uint32
	iface   string
	version uint32
}

type waylandToplevel struct {
	foreignID  uint32
	cosmicID   uint32
	identifier string
	minimized  bool
	sticky     bool
	closed     bool
	workspaces map[uint32]struct{}
}

type cosmicWaylandClient struct {
	conn    *net.UnixConn
	readBuf []byte
	nextID  uint32

	foreignListID uint32
	infoID        uint32
	managerID     uint32
	workspaceID   uint32
	useExtWS      bool

	canMinimize      bool
	capsReceived     bool
	workspaceGroups  map[uint32]struct{}
	workspaces       map[uint32]bool // handleID -> active
	foreignToplevels map[uint32]*waylandToplevel
	cosmicToplevels  map[uint32]*waylandToplevel
	toplevelOrder    []uint32
}

func connectCosmicWayland(socketPath string) (*cosmicWaylandClient, error) {
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("dialing wayland socket %s: %w", socketPath, err)
	}

	c := &cosmicWaylandClient{
		conn:             conn,
		nextID:           3,
		workspaceGroups:  make(map[uint32]struct{}),
		workspaces:       make(map[uint32]bool),
		foreignToplevels: make(map[uint32]*waylandToplevel),
		cosmicToplevels:  make(map[uint32]*waylandToplevel),
	}

	if err := c.sendMsg(wlDisplayID, opDisplayGetRegistry, encodeUint32(wlRegistryID)); err != nil {
		c.close()
		return nil, err
	}

	globals := make(map[string]wlGlobal)
	if err := c.roundtrip(func(objID uint32, opcode uint16, body []byte) error {
		if objID == wlRegistryID && opcode == evRegistryGlobal {
			if g, ok := parseRegistryGlobal(body); ok {
				globals[g.iface] = g
			}
		}
		return nil
	}); err != nil {
		c.close()
		return nil, fmt.Errorf("wayland registry handshake: %w", err)
	}

	foreignG, ok := globals[ifaceExtForeignToplevelList]
	if !ok {
		c.close()
		return nil, errors.New("compositor does not expose ext_foreign_toplevel_list_v1")
	}
	infoG, ok := globals[ifaceCosmicToplevelInfo]
	if !ok || infoG.version < 2 {
		c.close()
		return nil, errors.New("compositor does not expose zcosmic_toplevel_info_v1 v2+")
	}
	managerG, ok := globals[ifaceCosmicToplevelManager]
	if !ok {
		c.close()
		return nil, errors.New("compositor does not expose zcosmic_toplevel_manager_v1")
	}

	var wsG wlGlobal
	var infoBindVer uint32
	if extWS, hasExt := globals[ifaceExtWorkspaceManager]; hasExt && infoG.version >= 3 {
		c.useExtWS = true
		wsG = extWS
		infoBindVer = 3
	} else if cosmicWS, hasCosmic := globals[ifaceCosmicWorkspaceManager]; hasCosmic {
		c.useExtWS = false
		wsG = cosmicWS
		infoBindVer = 2
	} else {
		c.close()
		return nil, errors.New("compositor does not expose ext_workspace_manager_v1 or zcosmic_workspace_manager_v1")
	}

	c.foreignListID = c.allocID()
	if err := c.bindGlobal(foreignG, 1, c.foreignListID); err != nil {
		c.close()
		return nil, err
	}
	c.infoID = c.allocID()
	if err := c.bindGlobal(infoG, infoBindVer, c.infoID); err != nil {
		c.close()
		return nil, err
	}
	c.managerID = c.allocID()
	if err := c.bindGlobal(managerG, 1, c.managerID); err != nil {
		c.close()
		return nil, err
	}
	c.workspaceID = c.allocID()
	wsVer := min(wsG.version, 2)
	if c.useExtWS {
		wsVer = 1
	}
	if err := c.bindGlobal(wsG, wsVer, c.workspaceID); err != nil {
		c.close()
		return nil, err
	}

	return c, nil
}

func (c *cosmicWaylandClient) close() {
	if c.conn != nil {
		_ = c.conn.Close()
	}
}

func (c *cosmicWaylandClient) allocID() uint32 {
	id := c.nextID
	c.nextID++
	return id
}

func (c *cosmicWaylandClient) bindGlobal(g wlGlobal, version, newID uint32) error {
	return c.sendMsg(wlRegistryID, opRegistryBind, encodeRegistryBind(g.name, g.iface, version, newID))
}

func (c *cosmicWaylandClient) snapshot() (compositorSnapshot, error) {
	// Roundtrip 1: collect workspaces, manager capabilities, and foreign toplevels.
	if err := c.roundtrip(c.handleEvent); err != nil {
		return compositorSnapshot{}, fmt.Errorf("collecting toplevels: %w", err)
	}
	if c.capsReceived && !c.canMinimize {
		return compositorSnapshot{}, errors.New("compositor does not advertise minimize capability")
	}

	// Request cosmic handle for each discovered foreign toplevel to get state and workspace.
	requested := 0
	for _, foreignID := range c.toplevelOrder {
		tl := c.foreignToplevels[foreignID]
		if tl == nil || tl.closed {
			continue
		}
		cosmicID := c.allocID()
		tl.cosmicID = cosmicID
		c.cosmicToplevels[cosmicID] = tl
		body := append(encodeUint32(cosmicID), encodeUint32(foreignID)...)
		if err := c.sendMsg(c.infoID, opCosmicInfoGetCosmicToplevel, body); err != nil {
			return compositorSnapshot{}, err
		}
		requested++
	}

	// Roundtrip 2: wait for both wl_display.sync and zcosmic_toplevel_info_v1.done.
	// cosmic-comp emits handle state and workspace events on its next refresh loop
	// after get_cosmic_toplevel rather than inline before wl_callback.done.
	if requested > 0 {
		if err := c.waitForInfoDone(c.handleEvent); err != nil {
			return compositorSnapshot{}, fmt.Errorf("collecting toplevel state: %w", err)
		}
	}

	activeWS := make(map[uint32]struct{})
	for wsID, active := range c.workspaces {
		if active {
			activeWS[wsID] = struct{}{}
		}
	}

	var toplevels []toplevelSnapshot
	for _, foreignID := range c.toplevelOrder {
		tl := c.foreignToplevels[foreignID]
		if tl == nil || tl.closed || tl.cosmicID == 0 {
			continue
		}
		wsCopy := make(map[uint32]struct{}, len(tl.workspaces))
		for wsID := range tl.workspaces {
			wsCopy[wsID] = struct{}{}
		}
		toplevels = append(toplevels, toplevelSnapshot{
			identifier:     tl.identifier,
			cosmicHandleID: tl.cosmicID,
			minimized:      tl.minimized,
			sticky:         tl.sticky,
			workspaces:     wsCopy,
		})
	}

	return compositorSnapshot{
		activeWorkspaces: activeWS,
		toplevels:        toplevels,
	}, nil
}

func (c *cosmicWaylandClient) setMinimized(handleIDs []uint32, minimized bool) error {
	op := opCosmicManagerUnsetMinimize
	if minimized {
		op = opCosmicManagerSetMinimized
	}
	for _, handleID := range handleIDs {
		if err := c.sendMsg(c.managerID, op, encodeUint32(handleID)); err != nil {
			return err
		}
	}
	// Roundtrip 3: ensure the compositor processes all minimize requests before disconnect.
	return c.roundtrip(c.handleEvent)
}

func (c *cosmicWaylandClient) handleEvent(objID uint32, opcode uint16, body []byte) error {
	switch objID {
	case c.managerID:
		if opcode == evCosmicManagerCapabilities {
			c.capsReceived = true
			c.canMinimize = arrayContainsUint32(body, cosmicManagerCapMinimize)
		}
		return nil

	case c.foreignListID:
		if opcode == evForeignListToplevel && len(body) >= 4 {
			foreignID := binary.LittleEndian.Uint32(body[0:4])
			c.foreignToplevels[foreignID] = &waylandToplevel{
				foreignID:  foreignID,
				workspaces: make(map[uint32]struct{}),
			}
			c.toplevelOrder = append(c.toplevelOrder, foreignID)
		}
		return nil

	case c.workspaceID:
		if c.useExtWS {
			switch opcode {
			case evExtWorkspaceGroup:
				if len(body) >= 4 {
					c.workspaceGroups[binary.LittleEndian.Uint32(body[0:4])] = struct{}{}
				}
			case evExtWorkspace:
				if len(body) >= 4 {
					c.workspaces[binary.LittleEndian.Uint32(body[0:4])] = false
				}
			}
		} else if opcode == evCosmicWorkspaceGroup && len(body) >= 4 {
			c.workspaceGroups[binary.LittleEndian.Uint32(body[0:4])] = struct{}{}
		}
		return nil
	}

	if _, isGroup := c.workspaceGroups[objID]; isGroup {
		if !c.useExtWS && opcode == evCosmicWorkspaceGroupNewWS && len(body) >= 4 {
			c.workspaces[binary.LittleEndian.Uint32(body[0:4])] = false
		}
		return nil
	}

	if _, isWS := c.workspaces[objID]; isWS {
		if c.useExtWS {
			switch opcode {
			case evExtWorkspaceState:
				if len(body) >= 4 {
					flags := binary.LittleEndian.Uint32(body[0:4])
					c.workspaces[objID] = (flags & extWorkspaceStateActive) != 0
				}
			case evExtWorkspaceRemoved:
				delete(c.workspaces, objID)
			}
		} else {
			switch opcode {
			case evCosmicWorkspaceState:
				c.workspaces[objID] = arrayContainsUint32(body, cosmicWorkspaceStateActiveVal)
			case evCosmicWorkspaceRemove:
				delete(c.workspaces, objID)
			}
		}
		return nil
	}

	if tl, isForeign := c.foreignToplevels[objID]; isForeign {
		switch opcode {
		case evForeignHandleClosed:
			tl.closed = true
		case evForeignHandleIdentifier:
			if id, _, ok := decodeString(body); ok {
				tl.identifier = id
			}
		}
		return nil
	}

	if tl, isCosmic := c.cosmicToplevels[objID]; isCosmic {
		switch opcode {
		case evCosmicHandleClosed:
			tl.closed = true
		case evCosmicHandleState:
			tl.minimized = arrayContainsUint32(body, cosmicToplevelStateMinimized)
			tl.sticky = arrayContainsUint32(body, cosmicToplevelStateSticky)
		case evCosmicHandleWorkspaceEnter, evCosmicHandleExtWorkspaceIn:
			if len(body) >= 4 {
				tl.workspaces[binary.LittleEndian.Uint32(body[0:4])] = struct{}{}
			}
		case evCosmicHandleWorkspaceLeave, evCosmicHandleExtWorkspaceOut:
			if len(body) >= 4 {
				delete(tl.workspaces, binary.LittleEndian.Uint32(body[0:4]))
			}
		}
		return nil
	}

	return nil
}

func (c *cosmicWaylandClient) roundtrip(onEvent func(objID uint32, opcode uint16, body []byte) error) error {
	return c.syncUntil(false, onEvent)
}

func (c *cosmicWaylandClient) waitForInfoDone(onEvent func(objID uint32, opcode uint16, body []byte) error) error {
	return c.syncUntil(true, onEvent)
}

func (c *cosmicWaylandClient) syncUntil(needInfoDone bool, onEvent func(objID uint32, opcode uint16, body []byte) error) error {
	cbID := c.allocID()
	if err := c.sendMsg(wlDisplayID, opDisplaySync, encodeUint32(cbID)); err != nil {
		return err
	}
	if err := c.conn.SetReadDeadline(time.Now().Add(waylandTimeout)); err != nil {
		return err
	}
	cbDone := false
	infoDone := !needInfoDone
	for !cbDone || !infoDone {
		objID, opcode, body, err := c.readMsg()
		if err != nil {
			return err
		}
		if objID == wlDisplayID {
			if opcode == evDisplayError {
				return parseDisplayError(body)
			}
			if opcode == evDisplayDeleteID {
				continue
			}
		}
		if objID == cbID && opcode == evCallbackDone {
			cbDone = true
			continue
		}
		if objID == c.infoID && opcode == evCosmicInfoDone {
			infoDone = true
			continue
		}
		if err := onEvent(objID, opcode, body); err != nil {
			return err
		}
	}
	return nil
}

func (c *cosmicWaylandClient) sendMsg(objID uint32, opcode uint16, body []byte) error {
	msgLen := 8 + len(body)
	pkt := make([]byte, msgLen)
	binary.LittleEndian.PutUint32(pkt[0:4], objID)
	binary.LittleEndian.PutUint32(pkt[4:8], uint32(msgLen)<<16|uint32(opcode))
	copy(pkt[8:], body)
	if err := c.conn.SetWriteDeadline(time.Now().Add(waylandTimeout)); err != nil {
		return err
	}
	_, err := c.conn.Write(pkt)
	return err
}

func (c *cosmicWaylandClient) readMsg() (objID uint32, opcode uint16, body []byte, err error) {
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

func (c *cosmicWaylandClient) fillBuf() error {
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
		if msgs, parseErr := syscall.ParseSocketControlMessage(oob[:oobn]); parseErr == nil {
			for _, m := range msgs {
				if fds, fdErr := syscall.ParseUnixRights(&m); fdErr == nil {
					for _, fd := range fds {
						_ = syscall.Close(fd)
					}
				}
			}
		}
	}
	return nil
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
	return string(b[4 : 4+rawLen-1]), 4 + padded, true
}

func arrayContainsUint32(body []byte, target uint32) bool {
	if len(body) < 4 {
		return false
	}
	byteLen := int(binary.LittleEndian.Uint32(body[0:4]))
	if byteLen%4 != 0 || 4+byteLen > len(body) {
		return false
	}
	for off := 4; off < 4+byteLen; off += 4 {
		if binary.LittleEndian.Uint32(body[off:off+4]) == target {
			return true
		}
	}
	return false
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
