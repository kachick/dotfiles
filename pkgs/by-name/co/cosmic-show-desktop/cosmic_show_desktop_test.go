package main

import (
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestPlanTogglePreservesPreviouslyMinimizedAndWorkspaceScope(t *testing.T) {
	activeWS := map[uint32]struct{}{100: {}}
	snap := compositorSnapshot{
		activeWorkspaces: activeWS,
		toplevels: []toplevelSnapshot{
			{identifier: "win-a", cosmicHandleID: 10, minimized: false, workspaces: map[uint32]struct{}{100: {}}},
			{identifier: "win-b", cosmicHandleID: 11, minimized: true, workspaces: map[uint32]struct{}{100: {}}},
			{identifier: "win-sticky", cosmicHandleID: 12, minimized: false, sticky: true, workspaces: map[uint32]struct{}{200: {}}},
			{identifier: "win-other-ws", cosmicHandleID: 13, minimized: false, workspaces: map[uint32]struct{}{200: {}}},
		},
	}

	// First press minimizes only visible windows on the active workspace (plus sticky).
	plan := planToggle(snap, nil)
	if plan.mode != modeMinimize {
		t.Fatalf("mode = %v, want modeMinimize", plan.mode)
	}
	if !slices.Equal(plan.handleIDs, []uint32{10, 12}) {
		t.Fatalf("handleIDs = %v, want [10 12]", plan.handleIDs)
	}
	if !slices.Equal(plan.nextSaved, []string{"win-a", "win-sticky"}) {
		t.Fatalf("nextSaved = %v, want [win-a win-sticky]", plan.nextSaved)
	}

	// Second press restores only previously hidden windows, leaving win-b minimized.
	snapAfterMinimize := compositorSnapshot{
		activeWorkspaces: activeWS,
		toplevels: []toplevelSnapshot{
			{identifier: "win-a", cosmicHandleID: 20, minimized: true, workspaces: map[uint32]struct{}{100: {}}},
			{identifier: "win-b", cosmicHandleID: 21, minimized: true, workspaces: map[uint32]struct{}{100: {}}},
			{identifier: "win-sticky", cosmicHandleID: 22, minimized: true, sticky: true, workspaces: map[uint32]struct{}{200: {}}},
			{identifier: "win-other-ws", cosmicHandleID: 23, minimized: false, workspaces: map[uint32]struct{}{200: {}}},
		},
	}
	restorePlan := planToggle(snapAfterMinimize, plan.nextSaved)
	if restorePlan.mode != modeRestore {
		t.Fatalf("mode = %v, want modeRestore", restorePlan.mode)
	}
	if !slices.Equal(restorePlan.handleIDs, []uint32{20, 22}) {
		t.Fatalf("handleIDs = %v, want [20 22]", restorePlan.handleIDs)
	}

	// When no saved state exists and all active-workspace windows are already minimized, do nothing.
	noopPlan := planToggle(snapAfterMinimize, nil)
	if noopPlan.mode != modeNoop {
		t.Fatalf("mode = %v, want modeNoop", noopPlan.mode)
	}
}

type fakeWindow struct {
	id        string
	wsIndex   int
	minimized bool
	sticky    bool
}

type fakeCosmicCompositor struct {
	useExtWS        bool
	omitCosmic      bool
	deferHandleInfo bool

	mu      sync.Mutex
	windows []*fakeWindow
}

func (s *fakeCosmicCompositor) start(t *testing.T) string {
	t.Helper()
	// Avoid t.TempDir() here because long subtest names can exceed Linux's 108-byte sun_path limit.
	dir, err := os.MkdirTemp("", "csd-*")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "w")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.AcceptUnix()
			if err != nil {
				return
			}
			go s.serveConn(conn)
		}
	}()
	return sockPath
}

func (s *fakeCosmicCompositor) serveConn(conn *net.UnixConn) {
	defer func() { _ = conn.Close() }()

	var (
		registryID    uint32
		foreignListID uint32
		infoID        uint32
		managerID     uint32
		workspaceID   uint32
	)
	foreignToWin := make(map[uint32]*fakeWindow)
	cosmicToWin := make(map[uint32]*fakeWindow)
	var pendingCosmic []uint32
	wsIDs := []uint32{0xff000100, 0xff000101}
	nextServerID := uint32(0xff000200)

	sendCosmicInfo := func(cosmicID uint32, w *fakeWindow) {
		s.mu.Lock()
		var states []uint32
		if w.minimized {
			states = append(states, cosmicToplevelStateMinimized)
		}
		if w.sticky {
			states = append(states, cosmicToplevelStateSticky)
		}
		wsHandle := wsIDs[w.wsIndex]
		s.mu.Unlock()

		sendWaylandMsg(conn, cosmicID, evCosmicHandleState, encodeUint32Array(states...))
		if s.useExtWS {
			sendWaylandMsg(conn, cosmicID, evCosmicHandleExtWorkspaceIn, encodeUint32(wsHandle))
		} else {
			sendWaylandMsg(conn, cosmicID, evCosmicHandleWorkspaceEnter, encodeUint32(wsHandle))
		}
	}

	for {
		objID, opcode, body, err := readWaylandMsg(conn)
		if err != nil {
			return
		}

		switch objID {
		case wlDisplayID:
			switch opcode {
			case opDisplayGetRegistry:
				registryID = binary.LittleEndian.Uint32(body[0:4])
				sendWaylandMsg(conn, registryID, evRegistryGlobal, encodeGlobal(1, ifaceExtForeignToplevelList, 1))
				if !s.omitCosmic {
					infoVer := uint32(2)
					if s.useExtWS {
						infoVer = 3
						sendWaylandMsg(conn, registryID, evRegistryGlobal, encodeGlobal(4, ifaceExtWorkspaceManager, 1))
					} else {
						sendWaylandMsg(conn, registryID, evRegistryGlobal, encodeGlobal(4, ifaceCosmicWorkspaceManager, 2))
					}
					sendWaylandMsg(conn, registryID, evRegistryGlobal, encodeGlobal(2, ifaceCosmicToplevelInfo, infoVer))
					sendWaylandMsg(conn, registryID, evRegistryGlobal, encodeGlobal(3, ifaceCosmicToplevelManager, 4))
				}
			case opDisplaySync:
				cbID := binary.LittleEndian.Uint32(body[0:4])
				sendWaylandMsg(conn, cbID, evCallbackDone, encodeUint32(0))
				// Match cosmic-comp: deliver get_cosmic_toplevel state/workspace events
				// asynchronously on the next compositor refresh after wl_display.sync,
				// terminated by zcosmic_toplevel_info_v1.done.
				if s.deferHandleInfo && len(pendingCosmic) > 0 {
					ids := append([]uint32(nil), pendingCosmic...)
					pendingCosmic = nil
					for _, cid := range ids {
						if w := cosmicToWin[cid]; w != nil {
							sendCosmicInfo(cid, w)
						}
					}
					sendWaylandMsg(conn, infoID, evCosmicInfoDone, nil)
				}
			}

		case registryID:
			if opcode != opRegistryBind {
				continue
			}
			_, iface, _, newID := parseBind(body)
			switch iface {
			case ifaceExtForeignToplevelList:
				foreignListID = newID
				s.mu.Lock()
				for _, w := range s.windows {
					fid := nextServerID
					nextServerID++
					foreignToWin[fid] = w
					sendWaylandMsg(conn, foreignListID, evForeignListToplevel, encodeUint32(fid))
					sendWaylandMsg(conn, fid, evForeignHandleIdentifier, encodeString(w.id))
				}
				s.mu.Unlock()

			case ifaceCosmicToplevelInfo:
				infoID = newID

			case ifaceCosmicToplevelManager:
				managerID = newID
				sendWaylandMsg(conn, managerID, evCosmicManagerCapabilities, encodeUint32Array(cosmicManagerCapMinimize))

			case ifaceExtWorkspaceManager:
				workspaceID = newID
				groupID := nextServerID
				nextServerID++
				sendWaylandMsg(conn, workspaceID, evExtWorkspaceGroup, encodeUint32(groupID))
				sendWaylandMsg(conn, workspaceID, evExtWorkspace, encodeUint32(wsIDs[0]))
				sendWaylandMsg(conn, wsIDs[0], evExtWorkspaceState, encodeUint32(extWorkspaceStateActive))
				sendWaylandMsg(conn, workspaceID, evExtWorkspace, encodeUint32(wsIDs[1]))
				sendWaylandMsg(conn, wsIDs[1], evExtWorkspaceState, encodeUint32(0))

			case ifaceCosmicWorkspaceManager:
				workspaceID = newID
				groupID := nextServerID
				nextServerID++
				sendWaylandMsg(conn, workspaceID, evCosmicWorkspaceGroup, encodeUint32(groupID))
				sendWaylandMsg(conn, groupID, evCosmicWorkspaceGroupNewWS, encodeUint32(wsIDs[0]))
				sendWaylandMsg(conn, wsIDs[0], evCosmicWorkspaceState, encodeUint32Array(cosmicWorkspaceStateActiveVal))
				sendWaylandMsg(conn, groupID, evCosmicWorkspaceGroupNewWS, encodeUint32(wsIDs[1]))
				sendWaylandMsg(conn, wsIDs[1], evCosmicWorkspaceState, encodeUint32Array())
			}

		case infoID:
			if opcode == opCosmicInfoGetCosmicToplevel && len(body) >= 8 {
				cosmicID := binary.LittleEndian.Uint32(body[0:4])
				foreignID := binary.LittleEndian.Uint32(body[4:8])
				w := foreignToWin[foreignID]
				if w == nil {
					continue
				}
				cosmicToWin[cosmicID] = w
				if s.deferHandleInfo {
					pendingCosmic = append(pendingCosmic, cosmicID)
				} else {
					sendCosmicInfo(cosmicID, w)
					sendWaylandMsg(conn, infoID, evCosmicInfoDone, nil)
				}
			}

		case managerID:
			if len(body) < 4 {
				continue
			}
			cosmicID := binary.LittleEndian.Uint32(body[0:4])
			w := cosmicToWin[cosmicID]
			if w == nil {
				continue
			}
			s.mu.Lock()
			switch opcode {
			case opCosmicManagerSetMinimized:
				w.minimized = true
			case opCosmicManagerUnsetMinimize:
				w.minimized = false
			}
			s.mu.Unlock()
		}
	}
}

func TestToggleDesktopWaylandRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name            string
		useExtWS        bool
		deferHandleInfo bool
	}{
		{name: "ext_workspace_v1_and_info_v3", useExtWS: true},
		{name: "ext_workspace_v1_and_info_v3_deferred", useExtWS: true, deferHandleInfo: true},
		{name: "zcosmic_workspace_v1_and_info_v2", useExtWS: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			comp := &fakeCosmicCompositor{
				useExtWS:        tc.useExtWS,
				deferHandleInfo: tc.deferHandleInfo,
				windows: []*fakeWindow{
					{id: "active-1", wsIndex: 0, minimized: false},
					{id: "active-premin", wsIndex: 0, minimized: true},
					{id: "other-ws", wsIndex: 1, minimized: false},
				},
			}
			sockPath := comp.start(t)
			statePath := filepath.Join(t.TempDir(), "state.json")

			if err := toggleDesktop(sockPath, statePath); err != nil {
				t.Fatalf("first toggle: %v", err)
			}
			if !comp.windows[0].minimized || !comp.windows[1].minimized || comp.windows[2].minimized {
				t.Fatalf("after minimize: got [%v %v %v], want [true true false]",
					comp.windows[0].minimized, comp.windows[1].minimized, comp.windows[2].minimized)
			}

			if err := toggleDesktop(sockPath, statePath); err != nil {
				t.Fatalf("second toggle: %v", err)
			}
			if comp.windows[0].minimized || !comp.windows[1].minimized || comp.windows[2].minimized {
				t.Fatalf("after restore: got [%v %v %v], want [false true false]",
					comp.windows[0].minimized, comp.windows[1].minimized, comp.windows[2].minimized)
			}
		})
	}
}

func TestToggleDesktopFailsClosedWithoutCosmicProtocols(t *testing.T) {
	comp := &fakeCosmicCompositor{omitCosmic: true}
	sockPath := comp.start(t)
	statePath := filepath.Join(t.TempDir(), "state.json")

	if err := toggleDesktop(sockPath, statePath); err == nil {
		t.Fatal("expected error when COSMIC toplevel protocols are unavailable")
	}
}

func readWaylandMsg(conn *net.UnixConn) (uint32, uint16, []byte, error) {
	var hdr [8]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return 0, 0, nil, err
	}
	objID := binary.LittleEndian.Uint32(hdr[0:4])
	sizeOp := binary.LittleEndian.Uint32(hdr[4:8])
	msgLen := int(sizeOp >> 16)
	opcode := uint16(sizeOp & 0xffff)
	body := make([]byte, msgLen-8)
	if _, err := io.ReadFull(conn, body); err != nil {
		return 0, 0, nil, err
	}
	return objID, opcode, body, nil
}

func sendWaylandMsg(conn *net.UnixConn, objID uint32, opcode uint16, body []byte) {
	msgLen := 8 + len(body)
	pkt := make([]byte, msgLen)
	binary.LittleEndian.PutUint32(pkt[0:4], objID)
	binary.LittleEndian.PutUint32(pkt[4:8], uint32(msgLen)<<16|uint32(opcode))
	copy(pkt[8:], body)
	_, _ = conn.Write(pkt)
}

func encodeGlobal(name uint32, iface string, version uint32) []byte {
	var b []byte
	b = append(b, encodeUint32(name)...)
	b = append(b, encodeString(iface)...)
	b = append(b, encodeUint32(version)...)
	return b
}

func encodeUint32Array(vals ...uint32) []byte {
	buf := make([]byte, 4+4*len(vals))
	binary.LittleEndian.PutUint32(buf[0:4], uint32(4*len(vals)))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(buf[4+4*i:8+4*i], v)
	}
	return buf
}

func parseBind(body []byte) (name uint32, iface string, version, newID uint32) {
	name = binary.LittleEndian.Uint32(body[0:4])
	var n int
	iface, n, _ = decodeString(body[4:])
	version = binary.LittleEndian.Uint32(body[4+n : 8+n])
	newID = binary.LittleEndian.Uint32(body[8+n : 12+n])
	return name, iface, version, newID
}
