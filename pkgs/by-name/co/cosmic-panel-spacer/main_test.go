package main

import (
	"bytes"
	"encoding/binary"
	"net"
	"os"
	"syscall"
	"testing"
)

func TestParseFlags(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		var stderr bytes.Buffer
		cfg, err := parseFlags(nil, &stderr)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.appID != "dev.kachick.CosmicPanelSpacer1" || cfg.width != 9 || cfg.height != 24 || cfg.style != "line" {
			t.Fatalf("unexpected defaults: %+v", cfg)
		}
	})

	t.Run("invalid style", func(t *testing.T) {
		var stderr bytes.Buffer
		if _, err := parseFlags([]string{"--style", "dots"}, &stderr); err == nil {
			t.Fatal("expected error for invalid style")
		}
	})

	t.Run("out of range width", func(t *testing.T) {
		var stderr bytes.Buffer
		if _, err := parseFlags([]string{"--width", "0"}, &stderr); err == nil {
			t.Fatal("expected error for width 0")
		}
	})
}

func TestRenderPixels(t *testing.T) {
	t.Run("line draws centered vertical bar with margins", func(t *testing.T) {
		w, h := int32(9), int32(25)
		buf := renderPixels(w, h, "line")
		if len(buf) != int(w*h*4) {
			t.Fatalf("unexpected buffer length %d", len(buf))
		}
		// Top margin pixel must be transparent.
		if got := binary.LittleEndian.Uint32(buf[4*4 : 5*4]); got != 0 {
			t.Fatalf("expected transparent top margin, got 0x%08x", got)
		}
		// Center pixel must be drawn.
		centerOff := int((h/2)*w+(w/2)) * 4
		if got := binary.LittleEndian.Uint32(buf[centerOff : centerOff+4]); got != defaultLineColorARGB {
			t.Fatalf("expected line color 0x%08x at center, got 0x%08x", defaultLineColorARGB, got)
		}
	})

	t.Run("blank is fully transparent", func(t *testing.T) {
		buf := renderPixels(8, 24, "blank")
		for i, b := range buf {
			if b != 0 {
				t.Fatalf("expected zero byte at offset %d, got %d", i, b)
			}
		}
	})
}

func TestWaylandProtocolLifecycle(t *testing.T) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatalf("socketpair: %v", err)
	}
	serverFile := os.NewFile(uintptr(fds[0]), "server")
	clientFile := os.NewFile(uintptr(fds[1]), "client")
	serverRaw, err := net.FileConn(serverFile)
	_ = serverFile.Close()
	if err != nil {
		_ = clientFile.Close()
		t.Fatalf("server FileConn: %v", err)
	}
	clientRaw, err := net.FileConn(clientFile)
	_ = clientFile.Close()
	if err != nil {
		_ = serverRaw.Close()
		t.Fatalf("client FileConn: %v", err)
	}
	server := serverRaw.(*net.UnixConn)
	client := clientRaw.(*net.UnixConn)
	defer server.Close()
	defer client.Close()

	cfg := config{
		appID:  "dev.kachick.CosmicPanelSpacer1",
		width:  9,
		height: 24,
		style:  "line",
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- newSpacerClient(client, cfg).serve()
	}()

	var serverBuf []byte
	var pendingFDs []int
	defer func() {
		for _, fd := range pendingFDs {
			_ = syscall.Close(fd)
		}
	}()
	readMsg := func() (uint32, uint16, []byte) {
		t.Helper()
		for {
			if len(serverBuf) >= wlHeaderSize {
				objID := binary.LittleEndian.Uint32(serverBuf[0:4])
				word := binary.LittleEndian.Uint32(serverBuf[4:8])
				size := int(word >> 16)
				op := uint16(word & 0xffff)
				if len(serverBuf) >= size {
					payload := make([]byte, size-wlHeaderSize)
					copy(payload, serverBuf[wlHeaderSize:size])
					serverBuf = serverBuf[size:]
					return objID, op, payload
				}
			}
			tmp := make([]byte, 4096)
			oob := make([]byte, 1024)
			n, oobn, _, _, err := server.ReadMsgUnix(tmp, oob)
			if err != nil {
				t.Fatalf("server read: %v", err)
			}
			serverBuf = append(serverBuf, tmp[:n]...)
			if oobn > 0 {
				scms, err := syscall.ParseSocketControlMessage(oob[:oobn])
				if err != nil {
					t.Fatalf("ParseSocketControlMessage: %v", err)
				}
				for _, scm := range scms {
					parsed, err := syscall.ParseUnixRights(&scm)
					if err == nil {
						pendingFDs = append(pendingFDs, parsed...)
					}
				}
			}
		}
	}

	sendEvent := func(objID uint32, op uint16, payload []byte) {
		t.Helper()
		if _, err := server.Write(buildPacket(objID, op, payload)); err != nil {
			t.Fatalf("server write: %v", err)
		}
	}

	// Expect get_registry and sync.
	obj, op, payload := readMsg()
	if obj != wlDisplayID || op != opDisplayGetRegistry {
		t.Fatalf("expected get_registry, got obj=%d op=%d", obj, op)
	}
	obj, op, payload = readMsg()
	if obj != wlDisplayID || op != opDisplaySync {
		t.Fatalf("expected sync, got obj=%d op=%d", obj, op)
	}
	syncID := binary.LittleEndian.Uint32(payload[:4])

	// Advertise wl_compositor, wl_shm, xdg_wm_base, then finish sync.
	advertise := func(name uint32, iface string, ver uint32) {
		var b bytes.Buffer
		b.Write(encodeU32(name))
		b.Write(encodeString(iface))
		b.Write(encodeU32(ver))
		sendEvent(wlRegistryID, evRegistryGlobal, b.Bytes())
	}
	advertise(1, "wl_compositor", 4)
	advertise(2, "wl_shm", 1)
	advertise(3, "xdg_wm_base", 1)
	sendEvent(syncID, evCallbackDone, encodeU32(0))

	// Read 3 binds + create_surface + get_xdg_surface + get_toplevel + set_app_id + commit.
	var xdgWmBaseID, surfaceID, xdgSurfaceID, toplevelID, shmID uint32
	var gotAppID string
	for {
		obj, op, payload = readMsg()
		if obj == wlRegistryID && op == opRegistryBind {
			name := binary.LittleEndian.Uint32(payload[0:4])
			_, consumed, _ := parseString(payload[4:])
			newID := binary.LittleEndian.Uint32(payload[4+consumed+4 : 4+consumed+8])
			switch name {
			case 2:
				shmID = newID
			case 3:
				xdgWmBaseID = newID
			}
			continue
		}
		if op == opCompositorCreateSurface && surfaceID == 0 {
			surfaceID = binary.LittleEndian.Uint32(payload[:4])
			continue
		}
		if obj == xdgWmBaseID && op == opXdgWmBaseGetXdgSurface {
			xdgSurfaceID = binary.LittleEndian.Uint32(payload[:4])
			continue
		}
		if obj == xdgSurfaceID && op == opXdgSurfaceGetToplevel {
			toplevelID = binary.LittleEndian.Uint32(payload[:4])
			continue
		}
		if obj == toplevelID && op == opXdgToplevelSetAppID {
			gotAppID, _, _ = parseString(payload)
			continue
		}
		if obj == surfaceID && op == opSurfaceCommit {
			break
		}
	}
	if gotAppID != cfg.appID {
		t.Fatalf("expected app_id %q, got %q", cfg.appID, gotAppID)
	}

	// Send xdg_wm_base.ping and verify pong.
	sendEvent(xdgWmBaseID, evXdgWmBasePing, encodeU32(42))
	obj, op, payload = readMsg()
	if obj != xdgWmBaseID || op != opXdgWmBasePong || binary.LittleEndian.Uint32(payload[:4]) != 42 {
		t.Fatalf("expected pong 42, got obj=%d op=%d", obj, op)
	}

	// Send toplevel configure (height=28) + xdg_surface configure (serial=7).
	sendEvent(toplevelID, evXdgToplevelConfigure, encodeU32(0, 28, 0))
	sendEvent(xdgSurfaceID, evXdgSurfaceConfigure, encodeU32(7))

	var acked, createdPool, attached, committed bool
	for !committed {
		obj, op, payload = readMsg()
		switch {
		case obj == xdgSurfaceID && op == opXdgSurfaceAckConfigure:
			if binary.LittleEndian.Uint32(payload[:4]) == 7 {
				acked = true
			}
		case obj == shmID && op == opShmCreatePool:
			if len(pendingFDs) < 1 {
				t.Fatalf("expected shm fd in SCM_RIGHTS, got %d", len(pendingFDs))
			}
			_ = syscall.Close(pendingFDs[0])
			pendingFDs = pendingFDs[1:]
			createdPool = true
		case obj == surfaceID && op == opSurfaceAttach:
			attached = true
		case obj == surfaceID && op == opSurfaceCommit:
			committed = true
		}
	}
	if !acked || !createdPool || !attached {
		t.Fatalf("incomplete draw sequence: acked=%v pool=%v attached=%v", acked, createdPool, attached)
	}

	// Close the toplevel and verify clean shutdown.
	sendEvent(toplevelID, evXdgToplevelClose, nil)
	if err := <-errCh; err != nil {
		t.Fatalf("serve returned error: %v", err)
	}
}
