package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encoding test png: %v", err)
	}
	return buf.Bytes()
}

func TestStoreDedupTrimAndPinnedPersistence(t *testing.T) {
	pinnedPath := filepath.Join(t.TempDir(), "pinned.json")
	st, err := newStore(2, pinnedPath)
	if err != nil {
		t.Fatalf("newStore: %v", err)
	}

	// Whitespace-only text is ignored.
	if _, ok := st.add(mimeTextUTF8, []byte("   \n\t ")); ok {
		t.Fatal("expected whitespace-only text to be ignored")
	}

	e1, ok := st.add(mimeTextUTF8, []byte("first"))
	if !ok {
		t.Fatal("expected first entry to be stored")
	}
	if _, err := st.setPinned(e1.ID, true); err != nil {
		t.Fatalf("setPinned: %v", err)
	}

	e2, _ := st.add(mimeTextUTF8, []byte("second"))
	e3, _ := st.add(mimeTextUTF8, []byte("third"))
	e4, _ := st.add(mimeTextUTF8, []byte("fourth"))

	// Unpinned cap is 2 (e4, e3), while pinned e1 is preserved and listed first.
	list := st.list()
	if len(list) != 3 {
		t.Fatalf("got %d entries, want 3", len(list))
	}
	if list[0].ID != e1.ID || !list[0].Pinned {
		t.Fatalf("list[0] = %+v, want pinned %s", list[0], e1.ID)
	}
	if list[1].ID != e4.ID || list[2].ID != e3.ID {
		t.Fatalf("unpinned order = [%s, %s], want [%s, %s]", list[1].ID, list[2].ID, e4.ID, e3.ID)
	}
	if _, _, err := st.get(e2.ID); err == nil {
		t.Fatalf("expected evicted entry %s to be missing", e2.ID)
	}

	// Re-adding pinned entry preserves pinned status.
	dup, ok := st.add(mimeTextUTF8, []byte("first"))
	if !ok || !dup.Pinned {
		t.Fatalf("re-adding pinned entry lost pin: %+v", dup)
	}

	// Image entry can also be pinned and reloaded from disk.
	imgBytes := makeTestPNG(t, 4, 3, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	imgEntry, ok := st.add(mimeImagePNG, imgBytes)
	if !ok || imgEntry.Width != 4 || imgEntry.Height != 3 {
		t.Fatalf("image entry = %+v, want 4x3", imgEntry)
	}
	if _, err := st.setPinned(imgEntry.ID, true); err != nil {
		t.Fatalf("pinning image: %v", err)
	}

	// Reload into a fresh store: only pinned entries persist.
	reloaded, err := newStore(10, pinnedPath)
	if err != nil {
		t.Fatalf("reloading store: %v", err)
	}
	reloadedList := reloaded.list()
	if len(reloadedList) != 2 {
		t.Fatalf("reloaded %d entries, want 2 pinned entries", len(reloadedList))
	}
	_, gotImg, err := reloaded.get(imgEntry.ID)
	if err != nil {
		t.Fatalf("getting reloaded image: %v", err)
	}
	if !bytes.Equal(gotImg, imgBytes) {
		t.Fatal("reloaded image bytes mismatch")
	}

	// File permissions must be 0600.
	info, err := os.Stat(pinnedPath)
	if err != nil {
		t.Fatalf("stat pinned file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("pinned file perm = %o, want 0600", perm)
	}
}

func TestSensitiveAndPreferredMime(t *testing.T) {
	if !isSensitiveMimeTypes([]string{"text/plain", "x-kde-passwordManagerHint"}) {
		t.Fatal("expected password manager hint to be flagged as sensitive")
	}
	if isSensitiveMimeTypes([]string{"text/plain;charset=utf-8", "text/html"}) {
		t.Fatal("unexpected sensitive flag for normal MIME types")
	}

	if got, ok := selectPreferredMime([]string{"text/html", "image/png"}); !ok || got != "image/png" {
		t.Fatalf("selectPreferredMime(html+png) = (%q, %v), want (image/png, true)", got, ok)
	}
	if got, ok := selectPreferredMime([]string{"text/plain", "text/plain;charset=utf-8", "image/png"}); !ok || got != "text/plain;charset=utf-8" {
		t.Fatalf("selectPreferredMime(utf8+png) = (%q, %v), want (text/plain;charset=utf-8, true)", got, ok)
	}
}

func TestDaemonBridgeRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	sockPath := filepath.Join(tmp, "daemon.sock")
	pinnedPath := filepath.Join(tmp, "pinned.json")

	st, err := newStore(10, pinnedPath)
	if err != nil {
		t.Fatalf("newStore: %v", err)
	}
	d := newDaemon(st, sockPath, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- d.listenAndServe(ctx)
	}()

	waitForSocket(t, sockPath)

	// Connect a mock GNOME bridge.
	bridgeConn, err := net.Dial("unix", sockPath)
	if err != nil {
		t.Fatalf("dialing bridge: %v", err)
	}
	defer bridgeConn.Close()

	if err := writeJSONLine(bridgeConn, ipcRequest{Op: "bridge_hello", Backend: "gnome-shell"}); err != nil {
		t.Fatalf("sending bridge_hello: %v", err)
	}

	// Sensitive copy should be ignored.
	if err := writeJSONLine(bridgeConn, ipcRequest{
		Op:      "bridge_event",
		Mime:    mimeTextUTF8,
		Mimes:   []string{mimeTextUTF8, "x-kde-passwordManagerHint"},
		DataB64: base64.StdEncoding.EncodeToString([]byte("super-secret")),
	}); err != nil {
		t.Fatalf("sending sensitive event: %v", err)
	}

	// Normal text copy should be recorded.
	if err := writeJSONLine(bridgeConn, ipcRequest{
		Op:      "bridge_event",
		Mime:    mimeTextUTF8,
		Mimes:   []string{mimeTextUTF8},
		DataB64: base64.StdEncoding.EncodeToString([]byte("hello bridge")),
	}); err != nil {
		t.Fatalf("sending text event: %v", err)
	}

	var entries []entrySummary
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := callDaemon(sockPath, ipcRequest{Op: "list"})
		if err == nil && len(resp.Entries) == 1 {
			entries = resp.Entries
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(entries) != 1 || entries[0].Preview != "hello bridge" {
		t.Fatalf("unexpected entries: %+v", entries)
	}

	statusResp, err := callDaemon(sockPath, ipcRequest{Op: "status"})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if statusResp.Backend != "bridge:gnome-shell" {
		t.Fatalf("backend = %q, want bridge:gnome-shell", statusResp.Backend)
	}

	// Selecting an entry with Paste=true forwards paste=true over the bridge.
	bridgeReader := bufio.NewReader(bridgeConn)
	if _, err := callDaemon(sockPath, ipcRequest{Op: "select", ID: entries[0].ID, Paste: true}); err != nil {
		t.Fatalf("select: %v", err)
	}

	_ = bridgeConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := readBoundedLine(bridgeReader, maxIPCMessageBytes)
	if err != nil {
		t.Fatalf("reading set_clipboard from bridge: %v", err)
	}
	var cmd bridgeCommand
	if err := json.Unmarshal(line, &cmd); err != nil {
		t.Fatalf("decoding bridgeCommand: %v", err)
	}
	gotBytes, _ := base64.StdEncoding.DecodeString(cmd.DataB64)
	if cmd.Op != "set_clipboard" || !cmd.Paste || string(gotBytes) != "hello bridge" {
		t.Fatalf("bridge command = %+v (data=%q)", cmd, string(gotBytes))
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("listenAndServe returned error: %v", err)
	}
}

func TestWaylandDataControlClient(t *testing.T) {
	tmp := t.TempDir()
	wlSock := filepath.Join(tmp, "wayland-test")

	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: wlSock, Net: "unix"})
	if err != nil {
		t.Fatalf("listen mock wayland: %v", err)
	}
	defer ln.Close()

	receivedCh := make(chan string, 2)
	type sentSelection struct {
		srcID uint32
		data  string
	}
	sentClipboardCh := make(chan sentSelection, 2)
	sentPrimaryCh := make(chan sentSelection, 2)
	destroyedPrimaryOfferCh := make(chan uint32, 1)

	// Minimal mock compositor speaking ext_data_control_manager_v1.
	go func() {
		srv, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer srv.Close()

		writeSrv := func(objID uint32, opcode uint16, args []byte, fds []int) {
			msg := make([]byte, 8+len(args))
			binary.LittleEndian.PutUint32(msg[0:4], objID)
			binary.LittleEndian.PutUint32(msg[4:8], (uint32(len(msg))<<16)|uint32(opcode))
			copy(msg[8:], args)
			var oob []byte
			if len(fds) > 0 {
				oob = syscall.UnixRights(fds...)
			}
			_, _, _ = srv.WriteMsgUnix(msg, oob, nil)
		}

		var readBuf []byte
		var oobFDs []int
		readSrv := func() (uint32, uint16, []byte, error) {
			for len(readBuf) < 8 {
				var d [4096]byte
				var o [256]byte
				n, oobn, _, _, err := srv.ReadMsgUnix(d[:], o[:])
				if err != nil {
					return 0, 0, nil, err
				}
				readBuf = append(readBuf, d[:n]...)
				if oobn > 0 {
					if msgs, err := syscall.ParseSocketControlMessage(o[:oobn]); err == nil {
						for _, m := range msgs {
							if fds, err := syscall.ParseUnixRights(&m); err == nil {
								oobFDs = append(oobFDs, fds...)
							}
						}
					}
				}
			}
			objID := binary.LittleEndian.Uint32(readBuf[0:4])
			sizeOp := binary.LittleEndian.Uint32(readBuf[4:8])
			msgLen := int(sizeOp >> 16)
			opcode := uint16(sizeOp & 0xffff)
			for len(readBuf) < msgLen {
				var d [4096]byte
				var o [256]byte
				n, _, _, _, err := srv.ReadMsgUnix(d[:], o[:])
				if err != nil {
					return 0, 0, nil, err
				}
				readBuf = append(readBuf, d[:n]...)
			}
			body := bytes.Clone(readBuf[8:msgLen])
			readBuf = readBuf[msgLen:]
			return objID, opcode, body, nil
		}

		var deviceID uint32
		const serverOfferID uint32 = 0xff000001
		const serverPrimaryOfferID uint32 = 0xff000002
		for {
			objID, opcode, body, err := readSrv()
			if err != nil {
				return
			}
			switch {
			case objID == wlDisplayID && opcode == opDisplayGetRegistry:
				// Advertise wl_seat and ext_data_control_manager_v1.
				var g1 []byte
				g1 = append(g1, encodeUint32(1)...)
				g1 = append(g1, encodeString(ifaceWlSeat)...)
				g1 = append(g1, encodeUint32(1)...)
				writeSrv(wlRegistryID, evRegistryGlobal, g1, nil)

				var g2 []byte
				g2 = append(g2, encodeUint32(2)...)
				g2 = append(g2, encodeString(ifaceExtDataControl)...)
				g2 = append(g2, encodeUint32(1)...)
				writeSrv(wlRegistryID, evRegistryGlobal, g2, nil)

			case objID == wlDisplayID && opcode == opDisplaySync:
				cbID := binary.LittleEndian.Uint32(body[:4])
				writeSrv(cbID, evCallbackDone, encodeUint32(1), nil)

			case opcode == opDCMGetDataDevice && len(body) >= 8:
				deviceID = binary.LittleEndian.Uint32(body[:4])
				// Push an incoming primary offer (must be discarded) and a clipboard offer.
				writeSrv(deviceID, evDCDDataOffer, encodeUint32(serverPrimaryOfferID), nil)
				writeSrv(serverPrimaryOfferID, evDCOOffer, encodeString(mimeTextUTF8), nil)
				writeSrv(deviceID, evDCDPrimarySelection, encodeUint32(serverPrimaryOfferID), nil)

				writeSrv(deviceID, evDCDDataOffer, encodeUint32(serverOfferID), nil)
				writeSrv(serverOfferID, evDCOOffer, encodeString(mimeTextUTF8), nil)
				writeSrv(deviceID, evDCDSelection, encodeUint32(serverOfferID), nil)

			case objID == serverPrimaryOfferID && opcode == opDCODestroy:
				destroyedPrimaryOfferCh <- objID

			case objID == serverOfferID && opcode == opDCOReceive:
				if len(oobFDs) > 0 {
					fd := oobFDs[0]
					oobFDs = oobFDs[1:]
					f := os.NewFile(uintptr(fd), "mock-write")
					_, _ = f.WriteString("from-cosmic-wayland")
					_ = f.Close()
				}

			case objID == deviceID && opcode == opDCDSetSelection:
				srcID := binary.LittleEndian.Uint32(body[:4])
				r, w, pipeErr := os.Pipe()
				if pipeErr == nil {
					writeSrv(srcID, evDCSSend, encodeString(mimeTextUTF8), []int{int(w.Fd())})
					_ = w.Close()
					data, _ := io.ReadAll(r)
					_ = r.Close()
					sentClipboardCh <- sentSelection{srcID: srcID, data: string(data)}
				}

			case objID == deviceID && opcode == opDCDSetPrimarySelection:
				srcID := binary.LittleEndian.Uint32(body[:4])
				r, w, pipeErr := os.Pipe()
				if pipeErr == nil {
					writeSrv(srcID, evDCSSend, encodeString(mimeTextUTF8), []int{int(w.Fd())})
					_ = w.Close()
					data, _ := io.ReadAll(r)
					_ = r.Close()
					sentPrimaryCh <- sentSelection{srcID: srcID, data: string(data)}
				}
			}
		}
	}()

	client, err := connectWaylandDataControl(wlSock, nil, func(mime string, data []byte) {
		receivedCh <- string(data)
	})
	if err != nil {
		t.Fatalf("connectWaylandDataControl: %v", err)
	}
	defer client.Close()

	if client.Name() != "wayland:ext_data_control_manager_v1" {
		t.Fatalf("protocol = %q, want wayland:ext_data_control_manager_v1", client.Name())
	}

	ctx := t.Context()
	go func() {
		_ = client.run(ctx)
	}()

	select {
	case got := <-destroyedPrimaryOfferCh:
		if got != 0xff000002 {
			t.Fatalf("destroyed primary offer = %#x, want 0xff000002", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for primary offer destroy")
	}

	select {
	case got := <-receivedCh:
		if got != "from-cosmic-wayland" {
			t.Fatalf("received %q, want from-cosmic-wayland", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for wayland clipboard offer")
	}

	if err := client.SetClipboard(mimeTextUTF8, []byte("restore-to-cosmic"), false); err != nil {
		t.Fatalf("SetClipboard: %v", err)
	}

	var clipSel, primSel sentSelection
	select {
	case clipSel = <-sentClipboardCh:
		if clipSel.data != "restore-to-cosmic" {
			t.Fatalf("compositor clipboard received %q, want restore-to-cosmic", clipSel.data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for wayland clipboard source send")
	}

	select {
	case primSel = <-sentPrimaryCh:
		if primSel.data != "restore-to-cosmic" {
			t.Fatalf("compositor primary received %q, want restore-to-cosmic", primSel.data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for wayland primary source send")
	}

	if clipSel.srcID == primSel.srcID {
		t.Fatalf("clipboard and primary reused the same source ID %d", clipSel.srcID)
	}
}

func TestWaylandUnsupportedOnMutterLikeCompositor(t *testing.T) {
	tmp := t.TempDir()
	wlSock := filepath.Join(tmp, "wayland-mutter")

	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: wlSock, Net: "unix"})
	if err != nil {
		t.Fatalf("listen mock mutter: %v", err)
	}
	defer ln.Close()

	go func() {
		srv, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer srv.Close()

		var buf [4096]byte
		n, _ := srv.Read(buf[:])
		_ = n
		// Send only wl_seat + wl_callback.done (no data-control global).
		send := func(objID uint32, opcode uint16, args []byte) {
			msg := make([]byte, 8+len(args))
			binary.LittleEndian.PutUint32(msg[0:4], objID)
			binary.LittleEndian.PutUint32(msg[4:8], (uint32(len(msg))<<16)|uint32(opcode))
			copy(msg[8:], args)
			_, _ = srv.Write(msg)
		}
		var g []byte
		g = append(g, encodeUint32(1)...)
		g = append(g, encodeString(ifaceWlSeat)...)
		g = append(g, encodeUint32(1)...)
		send(wlRegistryID, evRegistryGlobal, g)
		send(wlSyncCBID, evCallbackDone, encodeUint32(1))
	}()

	_, err = connectWaylandDataControl(wlSock, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "ext_data_control_manager_v1") {
		t.Fatalf("err = %v, want errWaylandUnsupported", err)
	}
}

func TestPickerFormattingAndParsing(t *testing.T) {
	line := formatPickerLine(entrySummary{
		ID:      "0123456789abcdef",
		Kind:    kindText,
		Pinned:  true,
		Preview: "hello world",
	})
	if !strings.HasPrefix(line, "0123456789abcdef\t[PIN]") {
		t.Fatalf("unexpected picker line: %q", line)
	}

	choice := parseFzfPickerOutput("ctrl-p\n0123456789abcdef\t[PIN]      hello world\n")
	if choice.Key != "ctrl-p" || choice.ID != "0123456789abcdef" {
		t.Fatalf("parsed choice = %+v", choice)
	}

	for _, hdr := range []string{pickerHeader, pickerEmptyHeader} {
		for line := range strings.SplitSeq(hdr, "\n") {
			if len(line) > 45 {
				t.Fatalf("header line too wide (%d chars): %q", len(line), line)
			}
		}
	}
}

func TestPreviewClearsKittyGraphicsOnTextEntry(t *testing.T) {
	t.Setenv("TERM", "xterm-ghostty")

	tmp := t.TempDir()
	sockPath := filepath.Join(tmp, "daemon.sock")
	st, err := newStore(10, filepath.Join(tmp, "pinned.json"))
	if err != nil {
		t.Fatalf("newStore: %v", err)
	}
	e, ok := st.add(mimeTextUTF8, []byte("plain text"))
	if !ok {
		t.Fatal("failed to add text entry")
	}

	d := newDaemon(st, sockPath, nil)
	ctx := t.Context()
	go func() {
		_ = d.listenAndServe(ctx)
	}()
	waitForSocket(t, sockPath)

	var out bytes.Buffer
	if err := runPreview(sockPath, e.ID, &out); err != nil {
		t.Fatalf("runPreview: %v", err)
	}
	if !strings.HasPrefix(out.String(), "\x1b_Ga=d,d=A,q=2\x1b\\") {
		t.Fatalf("expected text preview to clear previous Kitty graphics, got %q", out.String())
	}

	var helpOut bytes.Buffer
	if err := runHelp(&helpOut); err != nil {
		t.Fatalf("runHelp: %v", err)
	}
	if !strings.HasPrefix(helpOut.String(), "\x1b_Ga=d,d=A,q=2\x1b\\") {
		t.Fatalf("expected help output to clear previous Kitty graphics, got %q", helpOut.String())
	}
}

func TestKittyImageFitParamPreservesAspectRatio(t *testing.T) {
	// Wide image fits within height when constrained by columns.
	if got := kittyImageFitParam(1600, 400, 52, 25); got != ",c=50" {
		t.Fatalf("wide image param = %q, want ,c=50", got)
	}
	// Tall image overflows height if fitted to width, so constrain by rows only.
	if got := kittyImageFitParam(400, 1600, 52, 25); got != ",r=20" {
		t.Fatalf("tall image param = %q, want ,r=20", got)
	}
}

func TestWaylandPasteArgsPrimeKeymapBeforeModifier(t *testing.T) {
	for _, tc := range []struct {
		name    string
		isImage bool
		want    []string
	}{
		{
			name:    "text",
			isImage: false,
			want:    []string{"-P", "Shift_L", "-M", "shift", "-k", "Insert", "-m", "shift", "-p", "Shift_L"},
		},
		{
			name:    "image",
			isImage: true,
			want:    []string{"-P", "Control_L", "-M", "ctrl", "-k", "v", "-m", "ctrl", "-p", "Control_L"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := waylandPasteArgs(tc.isImage)
			if strings.Join(got, " ") != strings.Join(tc.want, " ") {
				t.Fatalf("waylandPasteArgs(%v) = %v, want %v", tc.isImage, got, tc.want)
			}
		})
	}
}

func waitForSocket(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("socket %s did not appear", path)
}
