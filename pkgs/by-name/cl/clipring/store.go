package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kachick/dotfiles/internal/safeguard"
)

const (
	defaultMaxHistory = 100
	maxTextBytes      = 1 << 20  // 1 MiB
	maxImageBytes     = 16 << 20 // 16 MiB

	kindText  = "text"
	kindImage = "image"

	mimeTextUTF8 = "text/plain;charset=utf-8"
	mimeImagePNG = "image/png"
)

var errEntryNotFound = errors.New("clipboard entry not found")

type entry struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	MimeType  string    `json:"mime_type"`
	Text      string    `json:"text,omitzero"`
	ImageB64  string    `json:"image_b64,omitzero"`
	Width     int       `json:"width,omitzero"`
	Height    int       `json:"height,omitzero"`
	Size      int       `json:"size"`
	Pinned    bool      `json:"pinned,omitzero"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	rawImage []byte `json:"-"`
}

// entrySummary is the lightweight metadata returned by list requests so listing
// does not transfer megabytes of PNG payloads over the socket.
type entrySummary struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	MimeType  string    `json:"mime_type"`
	Preview   string    `json:"preview"`
	Width     int       `json:"width,omitzero"`
	Height    int       `json:"height,omitzero"`
	Size      int       `json:"size"`
	Pinned    bool      `json:"pinned,omitzero"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type pinnedFile struct {
	Version int     `json:"version"`
	Entries []entry `json:"entries"`
}

type store struct {
	mu         sync.RWMutex
	maxHistory int
	pinnedPath string
	entries    []entry
	now        func() time.Time
}

func newStore(maxHistory int, pinnedPath string) (*store, error) {
	if maxHistory <= 0 {
		maxHistory = defaultMaxHistory
	}
	s := &store{
		maxHistory: maxHistory,
		pinnedPath: pinnedPath,
		now:        time.Now,
	}
	if pinnedPath != "" {
		if err := s.loadPinned(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func defaultPinnedPath() (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolving home directory: %w", err)
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "clipring", "pinned.json"), nil
}

// isSensitiveMimeTypes reports whether the offered MIME types mark the payload
// as sensitive (e.g. password managers like Bitwarden or KeePassXC).
func isSensitiveMimeTypes(mimes []string) bool {
	for _, raw := range mimes {
		m := strings.ToLower(strings.TrimSpace(raw))
		switch m {
		case "x-kde-passwordmanagerhint",
			"application/x-nspasteboard-concealed-type",
			"application/x-nspasteboard-transient-type",
			"application/x-nspasteboard-auto-generated-type":
			return true
		}
	}
	return false
}

// selectPreferredMime chooses a single supported MIME type from offered types.
// Plain text takes precedence over PNG so rich-text copies with embedded images
// stay searchable; image-only copies (including browsers offering text/html + image/png)
// select image/png.
func selectPreferredMime(mimes []string) (string, bool) {
	has := func(target string) (string, bool) {
		for _, m := range mimes {
			if strings.EqualFold(strings.TrimSpace(m), target) {
				return strings.TrimSpace(m), true
			}
		}
		return "", false
	}

	for _, candidate := range []string{
		"text/plain;charset=utf-8",
		"text/plain; charset=utf-8",
		"text/plain",
		"UTF8_STRING",
	} {
		if m, ok := has(candidate); ok {
			return m, true
		}
	}
	if m, ok := has("image/png"); ok {
		return m, true
	}
	return "", false
}

func normalizeKind(mime string) (string, string, bool) {
	m := strings.ToLower(strings.TrimSpace(mime))
	switch {
	case m == "image/png":
		return kindImage, mimeImagePNG, true
	case m == "text/plain" || m == "utf8_string" || strings.HasPrefix(m, "text/plain;"):
		return kindText, mimeTextUTF8, true
	default:
		return "", "", false
	}
}

func computeEntryID(kind string, payload []byte) string {
	h := sha256.New()
	_, _ = h.Write([]byte(kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(payload)
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// add inserts or promotes a clipboard payload. Returns (entry, true) when stored,
// or (zero, false) when ignored (empty, oversized, unsupported MIME).
func (s *store) add(mime string, data []byte) (entry, bool) {
	kind, canonMime, ok := normalizeKind(mime)
	if !ok || len(data) == 0 {
		return entry{}, false
	}

	var (
		text   string
		width  int
		height int
		rawImg []byte
	)

	switch kind {
	case kindText:
		if len(data) > maxTextBytes {
			return entry{}, false
		}
		text = string(data)
		if strings.TrimSpace(text) == "" {
			return entry{}, false
		}
	case kindImage:
		if len(data) > maxImageBytes {
			return entry{}, false
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return entry{}, false
		}
		width = cfg.Width
		height = cfg.Height
		rawImg = bytes.Clone(data)
	default:
		return entry{}, false
	}

	id := computeEntryID(kind, data)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	for i, existing := range s.entries {
		if existing.ID == id {
			existing.UpdatedAt = now
			s.entries = slices.Delete(s.entries, i, i+1)
			s.entries = append([]entry{existing}, s.entries...)
			if existing.Pinned {
				_ = s.savePinnedLocked()
			}
			return existing, true
		}
	}

	e := entry{
		ID:        id,
		Kind:      kind,
		MimeType:  canonMime,
		Text:      text,
		Width:     width,
		Height:    height,
		Size:      len(data),
		CreatedAt: now,
		UpdatedAt: now,
		rawImage:  rawImg,
	}
	s.entries = append([]entry{e}, s.entries...)
	s.trimLocked()
	return e, true
}

// trimLocked enforces maxHistory on unpinned entries while never evicting pinned items.
func (s *store) trimLocked() {
	unpinned := 0
	kept := s.entries[:0]
	for _, e := range s.entries {
		if e.Pinned {
			kept = append(kept, e)
			continue
		}
		if unpinned < s.maxHistory {
			kept = append(kept, e)
			unpinned++
		}
	}
	s.entries = kept
}

// list returns pinned entries first, followed by unpinned entries, each in
// most-recently-updated order.
func (s *store) list() []entrySummary {
	s.mu.RLock()
	defer s.mu.RUnlock()

	pinned := make([]entrySummary, 0)
	regular := make([]entrySummary, 0, len(s.entries))
	for _, e := range s.entries {
		sum := e.summary()
		if e.Pinned {
			pinned = append(pinned, sum)
		} else {
			regular = append(regular, sum)
		}
	}
	return append(pinned, regular...)
}

func (e entry) summary() entrySummary {
	var preview string
	if e.Kind == kindImage {
		preview = fmt.Sprintf("[IMG %dx%d %s]", e.Width, e.Height, formatByteSize(e.Size))
	} else {
		preview = singleLinePreview(e.Text, 120)
	}
	return entrySummary{
		ID:        e.ID,
		Kind:      e.Kind,
		MimeType:  e.MimeType,
		Preview:   preview,
		Width:     e.Width,
		Height:    e.Height,
		Size:      e.Size,
		Pinned:    e.Pinned,
		CreatedAt: e.CreatedAt,
		UpdatedAt: e.UpdatedAt,
	}
}

func singleLinePreview(s string, maxRunes int) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ↵ ")
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}

func formatByteSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fKiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%dB", n)
	}
}

func (s *store) get(id string) (entry, []byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, e := range s.entries {
		if e.ID == id {
			if e.Kind == kindImage {
				return e, bytes.Clone(e.rawImage), nil
			}
			return e, []byte(e.Text), nil
		}
	}
	return entry{}, nil, errEntryNotFound
}

func (s *store) setPinned(id string, pinned bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.entries {
		if s.entries[i].ID == id {
			s.entries[i].Pinned = pinned
			if !pinned {
				s.trimLocked()
			}
			if err := s.savePinnedLocked(); err != nil {
				return false, err
			}
			return pinned, nil
		}
	}
	return false, errEntryNotFound
}

func (s *store) togglePinned(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.entries {
		if s.entries[i].ID == id {
			next := !s.entries[i].Pinned
			s.entries[i].Pinned = next
			if !next {
				s.trimLocked()
			}
			if err := s.savePinnedLocked(); err != nil {
				return false, err
			}
			return next, nil
		}
	}
	return false, errEntryNotFound
}

func (s *store) delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, e := range s.entries {
		if e.ID == id {
			wasPinned := e.Pinned
			s.entries = slices.Delete(s.entries, i, i+1)
			if wasPinned {
				return s.savePinnedLocked()
			}
			return nil
		}
	}
	return errEntryNotFound
}

func (s *store) clear(includePinned bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if includePinned {
		s.entries = nil
		return s.savePinnedLocked()
	}
	kept := s.entries[:0]
	for _, e := range s.entries {
		if e.Pinned {
			kept = append(kept, e)
		}
	}
	s.entries = kept
	return nil
}

func (s *store) counts() (total, pinned int) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	total = len(s.entries)
	for _, e := range s.entries {
		if e.Pinned {
			pinned++
		}
	}
	return total, pinned
}

func (s *store) loadPinned() error {
	raw, err := os.ReadFile(s.pinnedPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading pinned file %s: %w", s.pinnedPath, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}

	var pf pinnedFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		return fmt.Errorf("parsing pinned file %s: %w", s.pinnedPath, err)
	}

	for _, e := range pf.Entries {
		e.Pinned = true
		if e.Kind == kindImage {
			decoded, err := base64.StdEncoding.DecodeString(e.ImageB64)
			if err != nil || len(decoded) == 0 {
				continue
			}
			e.rawImage = decoded
			e.ImageB64 = ""
			e.Size = len(decoded)
		} else if e.Kind == kindText {
			if strings.TrimSpace(e.Text) == "" {
				continue
			}
			e.Size = len(e.Text)
		} else {
			continue
		}
		if e.ID == "" {
			if e.Kind == kindImage {
				e.ID = computeEntryID(kindImage, e.rawImage)
			} else {
				e.ID = computeEntryID(kindText, []byte(e.Text))
			}
		}
		s.entries = append(s.entries, e)
	}
	return nil
}

func (s *store) savePinnedLocked() error {
	if s.pinnedPath == "" {
		return nil
	}
	pf := pinnedFile{
		Version: 1,
		Entries: make([]entry, 0),
	}
	for _, e := range s.entries {
		if !e.Pinned {
			continue
		}
		copyEntry := e
		if copyEntry.Kind == kindImage {
			copyEntry.ImageB64 = base64.StdEncoding.EncodeToString(copyEntry.rawImage)
		}
		pf.Entries = append(pf.Entries, copyEntry)
	}
	data, err := json.Marshal(pf)
	if err != nil {
		return fmt.Errorf("encoding pinned entries: %w", err)
	}
	data = append(data, '\n')
	return safeguard.WriteFileAtomic(s.pinnedPath, data, 0o600, 0o700)
}
