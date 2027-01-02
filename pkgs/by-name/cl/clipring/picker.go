package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	pickerExpectKeys   = "ctrl-p,ctrl-d,ctrl-x"
	kittyChunkBase64Sz = 4096
)

type pickerChoice struct {
	Key string
	ID  string
}

func formatPickerLine(e entrySummary) string {
	var badge string
	switch {
	case e.Pinned && e.Kind == kindImage:
		badge = "[PIN][IMG]"
	case e.Pinned:
		badge = "[PIN]     "
	case e.Kind == kindImage:
		badge = "     [IMG]"
	default:
		badge = "          "
	}
	return fmt.Sprintf("%s\t%s %s", e.ID, badge, e.Preview)
}

func parseFzfPickerOutput(raw string) pickerChoice {
	trimmed := strings.TrimRight(raw, "\r\n")
	if trimmed == "" {
		return pickerChoice{}
	}
	lines := strings.Split(trimmed, "\n")
	choice := pickerChoice{
		Key: strings.TrimSpace(lines[0]),
	}
	if len(lines) >= 2 {
		fields := strings.SplitN(lines[1], "\t", 2)
		choice.ID = strings.TrimSpace(fields[0])
	}
	return choice
}

func isFzfCancel(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && (exitErr.ExitCode() == 1 || exitErr.ExitCode() == 130)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func runPicker(socketPath, selfExe string, stderr io.Writer) error {
	for {
		resp, err := callDaemon(socketPath, ipcRequest{Op: "list"})
		if err != nil {
			return err
		}
		if len(resp.Entries) == 0 {
			fmt.Fprintln(stderr, "Clipboard history is empty.")
			return nil
		}

		var buf strings.Builder
		for _, e := range resp.Entries {
			buf.WriteString(formatPickerLine(e))
			buf.WriteByte('\n')
		}

		previewCmd := fmt.Sprintf("%s _preview --socket %s {1}", shellQuote(selfExe), shellQuote(socketPath))
		args := []string{
			"--height=100%",
			"--layout=reverse",
			"--border",
			"--delimiter=\t",
			"--with-nth=2..",
			"--expect=" + pickerExpectKeys,
			"--header=Enter: copy | Ctrl-P: pin/unpin | Ctrl-D: delete | Ctrl-X: clear unpinned | Esc: quit",
			"--preview=" + previewCmd,
			"--preview-window=right:50%:wrap",
		}

		cmd := exec.Command("fzf", args...)
		cmd.Stdin = strings.NewReader(buf.String())
		cmd.Stderr = os.Stderr
		var out bytes.Buffer
		cmd.Stdout = &out

		err = cmd.Run()
		if err != nil {
			if isFzfCancel(err) {
				return nil
			}
			return fmt.Errorf("running fzf: %w", err)
		}

		choice := parseFzfPickerOutput(out.String())
		switch choice.Key {
		case "":
			if choice.ID == "" {
				return nil
			}
			_, err := callDaemon(socketPath, ipcRequest{Op: "select", ID: choice.ID})
			return err
		case "ctrl-p":
			if choice.ID != "" {
				if _, err := callDaemon(socketPath, ipcRequest{Op: "toggle_pin", ID: choice.ID}); err != nil {
					fmt.Fprintf(stderr, "clipring: %v\n", err)
				}
			}
		case "ctrl-d":
			if choice.ID != "" {
				if _, err := callDaemon(socketPath, ipcRequest{Op: "delete", ID: choice.ID}); err != nil {
					fmt.Fprintf(stderr, "clipring: %v\n", err)
				}
			}
		case "ctrl-x":
			if _, err := callDaemon(socketPath, ipcRequest{Op: "clear", IncludePinned: false}); err != nil {
				fmt.Fprintf(stderr, "clipring: %v\n", err)
			}
		default:
			return nil
		}
	}
}

func runPreview(socketPath, id string, stdout io.Writer) error {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	resp, err := callDaemon(socketPath, ipcRequest{Op: "get", ID: id})
	if err != nil {
		return err
	}
	if resp.Entry == nil {
		return errEntryNotFound
	}
	e := resp.Entry
	raw, err := base64.StdEncoding.DecodeString(resp.DataB64)
	if err != nil {
		return err
	}

	pinnedLabel := "no"
	if e.Pinned {
		pinnedLabel = "yes"
	}
	fmt.Fprintf(stdout, "ID: %s | Type: %s | Size: %s | Pinned: %s | Updated: %s\n",
		e.ID, e.MimeType, formatByteSize(e.Size), pinnedLabel, e.UpdatedAt.Local().Format(time.DateTime))
	fmt.Fprintln(stdout, strings.Repeat("-", 60))

	if e.Kind == kindImage {
		fmt.Fprintf(stdout, "PNG Image (%dx%d)\n\n", e.Width, e.Height)
		if supportsKittyGraphics() {
			writeKittyPNG(stdout, raw)
		}
		return nil
	}

	_, err = stdout.Write(raw)
	if err == nil && len(raw) > 0 && raw[len(raw)-1] != '\n' {
		_, err = stdout.Write([]byte{'\n'})
	}
	return err
}

func supportsKittyGraphics() bool {
	term := strings.ToLower(os.Getenv("TERM"))
	if strings.Contains(term, "ghostty") || strings.Contains(term, "kitty") {
		return true
	}
	return os.Getenv("GHOSTTY_RESOURCES_DIR") != ""
}

// writeKittyPNG emits a Kitty graphics protocol inline PNG using direct base64 chunks.
func writeKittyPNG(w io.Writer, pngData []byte) {
	encoded := base64.StdEncoding.EncodeToString(pngData)
	for offset := 0; offset < len(encoded); offset += kittyChunkBase64Sz {
		end := min(offset+kittyChunkBase64Sz, len(encoded))
		chunk := encoded[offset:end]
		more := 0
		if end < len(encoded) {
			more = 1
		}
		if offset == 0 {
			fmt.Fprintf(w, "\x1b_Ga=T,f=100,q=2,m=%d;%s\x1b\\", more, chunk)
		} else {
			fmt.Fprintf(w, "\x1b_Gm=%d;%s\x1b\\", more, chunk)
		}
	}
	fmt.Fprintln(w)
}

func runPopup(socketPath, selfExe string) error {
	ghosttyBin, err := exec.LookPath("ghostty")
	if err != nil {
		return fmt.Errorf("finding ghostty in PATH: %w", err)
	}
	args := []string{
		"--class=dev.kachick.clipring",
		"--title=clipring",
		"--window-width=110",
		"--window-height=30",
		"-e",
		selfExe,
		"pick",
		"--socket",
		socketPath,
	}
	cmd := exec.Command(ghosttyBin, args...)
	cmd.Stdin = nil
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
