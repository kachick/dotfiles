package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kachick/dotfiles/internal/plamocache"
)

const (
	ansiCyan             = "\033[36m"
	ansiDim              = "\033[90m"
	ansiYellow           = "\033[33m"
	ansiReset            = "\033[0m"
	ansiClearLine        = "\033[2K\r"
	sideBySideMinColumns = 100
)

var (
	diffHeaderRegex      = regexp.MustCompile(`^(\x1b\[[0-9;]*m)?diff --git`)
	hyphenTrailerRegex   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*(?:-[A-Za-z0-9]+)+:\s+\S`)
	keywordTrailerRegex  = regexp.MustCompile(`^(?i)(?:fix(?:e[sd])?|close[sd]?|resolve[sd]?|refs?|see|link|bug|issue|upstream|revert):\s+\S`)
	issueRefLineRegex    = regexp.MustCompile(`^(?i)(?:fix(?:e[sd])?|close[sd]?|resolve[sd]?|refs?|see)\s+#\d+`)
	standaloneURLRegex   = regexp.MustCompile(`^https?://\S+$`)
	orderedListLineRegex = regexp.MustCompile(`^\d+[.)] +\S`)
)

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
}

type chatChoice struct {
	Message chatMessage `json:"message"`
}

type chatResponse struct {
	Choices []chatChoice `json:"choices"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type parsedShowArgs struct {
	ja          bool
	ref         string
	placeholder string
	columns     int
	gitArgs     []string
}

func showFlags() []cliFlagSpec {
	// Omit internal --placeholder and --columns used only by `git-x log-fzf` preview workers.
	return []cliFlagSpec{
		{
			name:        "ja",
			description: "Translate commit message to Japanese via local llama-server",
		},
	}
}

func parseShowArgs(args []string) parsedShowArgs {
	var parsed parsedShowArgs
	parsed.ref = "HEAD"
	var refFound bool

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--ja" {
			parsed.ja = true
			continue
		}
		if arg == "--placeholder" && i+1 < len(args) {
			parsed.placeholder = args[i+1]
			i++
			continue
		}
		if after, ok := strings.CutPrefix(arg, "--placeholder="); ok {
			parsed.placeholder = after
			continue
		}
		if arg == "--columns" && i+1 < len(args) {
			if n, err := strconv.Atoi(args[i+1]); err == nil && n > 0 {
				parsed.columns = n
			}
			i++
			continue
		}
		if after, ok := strings.CutPrefix(arg, "--columns="); ok {
			if n, err := strconv.Atoi(after); err == nil && n > 0 {
				parsed.columns = n
			}
			continue
		}
		if !strings.HasPrefix(arg, "-") && !refFound {
			parsed.ref = arg
			refFound = true
		}
		parsed.gitArgs = append(parsed.gitArgs, arg)
	}

	return parsed
}

func extractShowRef(args []string) string {
	return parseShowArgs(args).ref
}

func formatTranslationBlock(text string) string {
	lines := strings.Split(text, "\n")
	var b strings.Builder
	b.WriteString(ansiCyan + "<ja>" + ansiReset + "\n")
	for _, line := range lines {
		if len(line) > 0 {
			b.WriteString(ansiCyan + line + ansiReset + "\n")
		} else {
			b.WriteString("\n")
		}
	}
	b.WriteString(ansiCyan + "</ja>" + ansiReset)
	return b.String()
}

func injectTranslation(gitShowOutput, formattedBlock string) string {
	lines := strings.Split(gitShowOutput, "\n")
	var result []string
	inHeader := true
	inserted := false

	for _, line := range lines {
		if inHeader && line == "" {
			inHeader = false
			result = append(result, line)
			continue
		}

		if !inHeader && !inserted && diffHeaderRegex.MatchString(line) {
			result = append(result, formattedBlock, "")
			inserted = true
		}

		result = append(result, line)
	}

	if !inserted {
		result = append(result, "", formattedBlock)
	}

	return strings.Join(result, "\n")
}

func runeDisplayWidth(r rune) int {
	if r == 0 || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	switch {
	case r >= 0x1100 && r <= 0x115F,
		r >= 0x2E80 && r <= 0x303E,
		r >= 0x3041 && r <= 0x33FF,
		r >= 0x3400 && r <= 0x4DBF,
		r >= 0x4E00 && r <= 0xA4CF,
		r >= 0xAC00 && r <= 0xD7A3,
		r >= 0xF900 && r <= 0xFAFF,
		r >= 0xFE10 && r <= 0xFE19,
		r >= 0xFE30 && r <= 0xFE6F,
		r >= 0xFF01 && r <= 0xFF60,
		r >= 0xFFE0 && r <= 0xFFE6,
		r >= 0x1F300 && r <= 0x1FAFF,
		r >= 0x20000 && r <= 0x3FFFF:
		return 2
	default:
		return 1
	}
}

func displayWidth(s string) int {
	w := 0
	for _, r := range s {
		w += runeDisplayWidth(r)
	}
	return w
}

func wrapLineToWidth(line string, maxWidth int) []string {
	if maxWidth <= 0 {
		return []string{line}
	}
	line = strings.ReplaceAll(line, "\t", "    ")
	if line == "" {
		return []string{""}
	}

	runes := []rune(line)
	var out []string
	start := 0
	for start < len(runes) {
		width := 0
		end := start
		lastSpace := -1
		for end < len(runes) {
			rw := runeDisplayWidth(runes[end])
			if width+rw > maxWidth {
				break
			}
			if runes[end] == ' ' {
				lastSpace = end
			}
			width += rw
			end++
		}
		if end == start {
			// Ensure progress even if a single rune is wider than maxWidth.
			end++
		} else if end < len(runes) && lastSpace > start && width >= maxWidth/2 {
			out = append(out, string(runes[start:lastSpace]))
			start = lastSpace + 1
			continue
		}
		out = append(out, string(runes[start:end]))
		start = end
	}
	return out
}

func wrapLinesToWidth(lines []string, maxWidth int) []string {
	var out []string
	for _, line := range lines {
		out = append(out, wrapLineToWidth(line, maxWidth)...)
	}
	return out
}

func splitGitShowSections(gitShowOutput string) (header, message, diff []string) {
	lines := strings.Split(gitShowOutput, "\n")
	inHeader := true
	inDiff := false

	for _, line := range lines {
		if inHeader {
			if line == "" {
				inHeader = false
				continue
			}
			header = append(header, line)
			continue
		}
		if !inDiff && diffHeaderRegex.MatchString(line) {
			inDiff = true
		}
		if inDiff {
			diff = append(diff, line)
		} else {
			message = append(message, line)
		}
	}

	for len(message) > 0 && strings.TrimSpace(message[len(message)-1]) == "" {
		message = message[:len(message)-1]
	}
	return header, message, diff
}

type logicalLineKind int

const (
	logicalLineStandalone logicalLineKind = iota
	logicalLineProse
	logicalLineListItem
)

type logicalLineGroup struct {
	lines             []string
	kind              logicalLineKind
	listItemIndent    int
	listContentIndent int
	isBlankSeparator  bool
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han) {
			return true
		}
	}
	return false
}

func leadingSpaces(s string) (count int, hasTab bool) {
	for i := range len(s) {
		switch s[i] {
		case ' ':
			count++
		case '\t':
			return count, true
		default:
			return count, false
		}
	}
	return count, false
}

func fenceMarker(trimmed string) (byte, bool) {
	if strings.HasPrefix(trimmed, "```") {
		return '`', true
	}
	if strings.HasPrefix(trimmed, "~~~") {
		return '~', true
	}
	return 0, false
}

func isClosingFence(trimmed string, marker byte) bool {
	if len(trimmed) < 3 {
		return false
	}
	for i := range len(trimmed) {
		if trimmed[i] != marker {
			return false
		}
	}
	return true
}

func isHeadingLine(trimmed string) bool {
	i := 0
	for i < len(trimmed) && i < 6 && trimmed[i] == '#' {
		i++
	}
	return i > 0 && i < len(trimmed) && trimmed[i] == ' '
}

func isTrailerLine(trimmed string) bool {
	return hyphenTrailerRegex.MatchString(trimmed) ||
		keywordTrailerRegex.MatchString(trimmed) ||
		issueRefLineRegex.MatchString(trimmed) ||
		standaloneURLRegex.MatchString(trimmed)
}

func listMarkerInfo(line string) (itemIndent, contentIndent int, ok bool) {
	lead, hasTab := leadingSpaces(line)
	if hasTab {
		return 0, 0, false
	}
	rest := line[lead:]
	if len(rest) >= 3 && (rest[0] == '-' || rest[0] == '*' || rest[0] == '+') && rest[1] == ' ' {
		i := 1
		for i < len(rest) && rest[i] == ' ' {
			i++
		}
		if i < len(rest) {
			return lead, lead + i, true
		}
	}
	if orderedListLineRegex.MatchString(rest) {
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		i++ // '.' or ')'
		for i < len(rest) && rest[i] == ' ' {
			i++
		}
		if i < len(rest) {
			return lead, lead + i, true
		}
	}
	return 0, 0, false
}

// groupCommitMessageLines groups 50/72 hard-wrapped English prose and list-item
// continuation lines into logical lines while keeping structural lines intact.
func groupCommitMessageLines(lines []string) []logicalLineGroup {
	var groups []logicalLineGroup
	var activeFence byte

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)

		if activeFence != 0 {
			groups = append(groups, logicalLineGroup{lines: []string{line}})
			if isClosingFence(trimmed, activeFence) {
				activeFence = 0
			}
			continue
		}

		if marker, ok := fenceMarker(trimmed); ok {
			activeFence = marker
			groups = append(groups, logicalLineGroup{lines: []string{line}})
			continue
		}

		if trimmed == "" {
			groups = append(groups, logicalLineGroup{
				lines:            []string{""},
				isBlankSeparator: true,
			})
			continue
		}

		// Keep the commit subject line separate even if the body starts without a blank line.
		if i == 0 {
			groups = append(groups, logicalLineGroup{lines: []string{line}})
			continue
		}

		if strings.HasPrefix(trimmed, ">") || isHeadingLine(trimmed) || isTrailerLine(trimmed) {
			groups = append(groups, logicalLineGroup{lines: []string{line}})
			continue
		}

		if itemIndent, contentIndent, ok := listMarkerInfo(line); ok {
			kind := logicalLineStandalone
			if !containsCJK(line) {
				kind = logicalLineListItem
			}
			groups = append(groups, logicalLineGroup{
				lines:             []string{line},
				kind:              kind,
				listItemIndent:    itemIndent,
				listContentIndent: contentIndent,
			})
			continue
		}

		lead, hasTab := leadingSpaces(line)
		hasCJK := containsCJK(line)

		if lead > 0 || hasTab {
			// Join wrapped continuation lines of an English list item only when indented
			// to the list content column (deeper indents may be nested code blocks).
			if !hasTab && !hasCJK && len(groups) > 0 {
				prev := &groups[len(groups)-1]
				if prev.kind == logicalLineListItem && lead > prev.listItemIndent && lead <= prev.listContentIndent {
					prev.lines = append(prev.lines, line)
					continue
				}
			}
			groups = append(groups, logicalLineGroup{lines: []string{line}})
			continue
		}

		if hasCJK {
			groups = append(groups, logicalLineGroup{lines: []string{line}})
			continue
		}

		if len(groups) > 0 && groups[len(groups)-1].kind == logicalLineProse {
			groups[len(groups)-1].lines = append(groups[len(groups)-1].lines, line)
			continue
		}

		groups = append(groups, logicalLineGroup{
			lines: []string{line},
			kind:  logicalLineProse,
		})
	}

	return groups
}

func unwrapCommitMessageForTranslation(msg string) string {
	normalized := strings.ReplaceAll(msg, "\r\n", "\n")
	groups := groupCommitMessageLines(strings.Split(normalized, "\n"))
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		if len(g.lines) == 1 {
			out = append(out, g.lines[0])
			continue
		}
		var b strings.Builder
		b.WriteString(strings.TrimRight(g.lines[0], " \t"))
		for _, cont := range g.lines[1:] {
			b.WriteByte(' ')
			b.WriteString(strings.TrimSpace(cont))
		}
		out = append(out, b.String())
	}
	return strings.Join(out, "\n")
}

func splitCommitBlocks(groups []logicalLineGroup) [][]logicalLineGroup {
	var blocks [][]logicalLineGroup
	var current []logicalLineGroup
	for _, g := range groups {
		if g.isBlankSeparator {
			if len(current) > 0 {
				blocks = append(blocks, current)
				current = nil
			}
			continue
		}
		current = append(current, g)
	}
	if len(current) > 0 {
		blocks = append(blocks, current)
	}
	return blocks
}

func splitRawBlocks(lines []string) [][]string {
	var blocks [][]string
	var current []string
	var activeFence byte

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if activeFence != 0 {
			current = append(current, line)
			if isClosingFence(trimmed, activeFence) {
				activeFence = 0
			}
			continue
		}
		if marker, ok := fenceMarker(trimmed); ok {
			activeFence = marker
			current = append(current, line)
			continue
		}
		if trimmed == "" {
			if len(current) > 0 {
				blocks = append(blocks, current)
				current = nil
			}
			continue
		}
		current = append(current, line)
	}
	if len(current) > 0 {
		blocks = append(blocks, current)
	}
	return blocks
}

func appendAlignedRows(leftOut, rightOut *[]string, leftLines, rightLines []string) {
	n := max(len(leftLines), len(rightLines))
	for i := range n {
		var l, r string
		if i < len(leftLines) {
			l = leftLines[i]
		}
		if i < len(rightLines) {
			r = rightLines[i]
		}
		*leftOut = append(*leftOut, l)
		*rightOut = append(*rightOut, r)
	}
}

func alignSideBySideLines(origLines, rightLines []string, leftWidth, rightWidth int) (leftWrapped, rightWrapped []string) {
	leftBlocks := splitCommitBlocks(groupCommitMessageLines(origLines))
	rightBlocks := splitRawBlocks(rightLines)

	if len(leftBlocks) == 0 || len(leftBlocks) != len(rightBlocks) {
		return wrapLinesToWidth(origLines, leftWidth), wrapLinesToWidth(rightLines, rightWidth)
	}

	for bi := range leftBlocks {
		if bi > 0 {
			leftWrapped = append(leftWrapped, "")
			rightWrapped = append(rightWrapped, "")
		}
		lb := leftBlocks[bi]
		rb := rightBlocks[bi]

		if len(lb) == len(rb) {
			for gi := range lb {
				appendAlignedRows(
					&leftWrapped,
					&rightWrapped,
					wrapLinesToWidth(lb[gi].lines, leftWidth),
					wrapLineToWidth(rb[gi], rightWidth),
				)
			}
			continue
		}

		var flatLeft []string
		for _, g := range lb {
			flatLeft = append(flatLeft, g.lines...)
		}
		appendAlignedRows(
			&leftWrapped,
			&rightWrapped,
			wrapLinesToWidth(flatLeft, leftWidth),
			wrapLinesToWidth(rb, rightWidth),
		)
	}

	return leftWrapped, rightWrapped
}

func injectSideBySideTranslation(gitShowOutput, translationText string, columns int) string {
	header, rawMessage, diff := splitGitShowSections(gitShowOutput)

	origLines := make([]string, len(rawMessage))
	for i, line := range rawMessage {
		clean := ansiRegex.ReplaceAllString(line, "")
		origLines[i] = strings.TrimPrefix(clean, "    ")
	}

	// Keep a leading indent on message rows so riff and bat do not treat
	// words like "commit " or "--- " as git commit or diff headers.
	const (
		leftMargin = "  "
		sepWidth   = 3 // " │ "
	)
	usable := columns - len(leftMargin) - sepWidth
	leftWidth := usable / 2
	rightWidth := usable - leftWidth

	rightLines := strings.Split(strings.ReplaceAll(translationText, "\r\n", "\n"), "\n")
	leftWrapped, rightWrapped := alignSideBySideLines(origLines, rightLines, leftWidth, rightWidth)

	rowCount := max(len(leftWrapped), len(rightWrapped))
	var result []string
	result = append(result, header...)
	result = append(result, "")

	sep := " " + ansiDim + "│" + ansiReset + " "
	for i := range rowCount {
		var left, right string
		if i < len(leftWrapped) {
			left = leftWrapped[i]
		}
		if i < len(rightWrapped) {
			right = rightWrapped[i]
		}
		pad := max(leftWidth-displayWidth(left), 0)
		var row strings.Builder
		row.WriteString(leftMargin)
		row.WriteString(left)
		row.WriteString(strings.Repeat(" ", pad))
		row.WriteString(sep)
		if right != "" {
			row.WriteString(ansiCyan)
			row.WriteString(right)
			row.WriteString(ansiReset)
		}
		result = append(result, row.String())
	}

	if len(diff) > 0 {
		result = append(result, "")
		result = append(result, diff...)
	}

	return strings.Join(result, "\n")
}

func injectTranslationLayout(gitShowOutput, translationText string, columns int) string {
	if columns >= sideBySideMinColumns {
		return injectSideBySideTranslation(gitShowOutput, translationText, columns)
	}
	return injectTranslation(gitShowOutput, formatTranslationBlock(translationText))
}

func checkServerHealth(ctx context.Context, serverURL string) error {
	client := &http.Client{Timeout: 1 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serverURL+"/health", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}
	return nil
}

func buildSystemPrompt(surroundingContext string) string {
	prompt := "[plamo-translate]\ntarget_lang=ja\nform=plain"
	if surroundingContext != "" {
		prompt += "\n---\n" + surroundingContext
	}
	return prompt
}

func buildCommitContext(rev, workDir string) string {
	cmd := exec.Command("git", "diff-tree", "--no-commit-id", "--name-only", "-r", rev, "--")
	if workDir != "" {
		cmd.Dir = workDir
	}
	out, err := cmd.Output()
	if err != nil {
		return "Git commit message"
	}
	files := strings.TrimSpace(string(out))
	if files == "" {
		return "Git commit message"
	}

	lines := strings.Split(files, "\n")
	const maxFiles = 10
	if len(lines) > maxFiles {
		files = strings.Join(lines[:maxFiles], "\n") + "\n..."
	}

	return fmt.Sprintf("Git commit message\nChanged files:\n%s", files)
}

func translateMessage(ctx context.Context, serverURL, message, surroundingContext string) (string, error) {
	reqBody := chatRequest{
		Messages: []chatMessage{
			{
				Role:    "system",
				Content: buildSystemPrompt(surroundingContext),
			},
			{
				Role:    "user",
				Content: message,
			},
		},
		Temperature: 0,
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	client := &http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+"/v1/chat/completions", bytes.NewReader(jsonData))
	if err != nil {
		return "", fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("call completions API: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	var chatResp chatResponse
	if err := json.UnmarshalRead(resp.Body, &chatResp); err != nil {
		return "", fmt.Errorf("decode response: %w", err)
	}

	if chatResp.Error != nil && chatResp.Error.Message != "" {
		return "", fmt.Errorf("API returned error: %s", chatResp.Error.Message)
	}

	if len(chatResp.Choices) == 0 || chatResp.Choices[0].Message.Content == "" {
		return "", errors.New("empty translation returned from model")
	}

	return strings.TrimSpace(chatResp.Choices[0].Message.Content), nil
}

func loadCommitTranslationInput(rev, workDir string) (msg, commitContext, systemPrompt string, err error) {
	gitLogCmd := exec.Command("git", "log", "-1", "--format=%B", rev, "--")
	if workDir != "" {
		gitLogCmd.Dir = workDir
	}
	msgBytes, err := gitLogCmd.Output()
	if err != nil {
		return "", "", "", fmt.Errorf("failed to retrieve commit message for '%s': %w", rev, err)
	}
	msg = strings.TrimSpace(string(msgBytes))
	if msg == "" {
		return "", "", "", fmt.Errorf("commit message for '%s' is empty", rev)
	}
	msg = unwrapCommitMessageForTranslation(msg)

	commitContext = buildCommitContext(rev, workDir)
	systemPrompt = buildSystemPrompt(commitContext)
	return msg, commitContext, systemPrompt, nil
}

func runShow(args []string, workDir string, stdin io.Reader, stdout, stderr io.Writer) error {
	parsed := parseShowArgs(args)
	if !parsed.ja {
		cmd := exec.Command("git", append([]string{"show"}, parsed.gitArgs...)...)
		if workDir != "" {
			cmd.Dir = workDir
		}
		cmd.Stdin = stdin
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		return cmd.Run()
	}

	var translationText string
	if parsed.placeholder != "" {
		translationText = parsed.placeholder
	} else {
		rev := parsed.ref
		msg, commitContext, systemPrompt, err := loadCommitTranslationInput(rev, workDir)
		if err != nil {
			return err
		}

		cacheDir, _ := plamocache.Dir()
		cacheKey := plamocache.Key(systemPrompt, msg)

		// Check persistent cache before llama-server health so cached commits stay readable offline.
		translated, ok := plamocache.Read(cacheDir, cacheKey)
		if !ok {
			serverURL, err := plamoServerURL()
			if err != nil {
				return err
			}
			ctx := context.Background()
			if err := checkServerHealth(ctx, serverURL); err != nil {
				return fmt.Errorf("llama-server is not reachable at %s: %w\nStart the service with: plamo start", serverURL, err)
			}

			if isTerminal(stderr) {
				fmt.Fprint(stderr, ansiYellow+"Translating commit message with PLaMo-3..."+ansiReset+"\r")
			}

			translated, err = translateMessage(ctx, serverURL, msg, commitContext)
			if isTerminal(stderr) {
				fmt.Fprint(stderr, ansiClearLine)
			}
			if err != nil {
				return fmt.Errorf("translation failed: %w", err)
			}

			_ = plamocache.Write(cacheDir, cacheKey, translated)
		}

		translationText = translated
	}

	// Disable textconv and external diff drivers by default so encrypted repos
	// (such as passage stores with diff.age.textconv) do not run interactive
	// decryptors or expose plaintext in preview caches; explicit --textconv in
	// parsed.gitArgs still overrides this.
	gitShowArgs := append([]string{"show", "--no-textconv", "--no-ext-diff", "--color=always"}, parsed.gitArgs...)
	gitShowCmd := exec.Command("git", gitShowArgs...)
	if workDir != "" {
		gitShowCmd.Dir = workDir
	}
	showBytes, err := gitShowCmd.Output()
	if err != nil {
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			if msg := strings.TrimSpace(string(exitErr.Stderr)); msg != "" {
				return fmt.Errorf("git show failed: %w: %s", err, msg)
			}
		}
		return fmt.Errorf("git show failed: %w", err)
	}

	finalOutput := injectTranslationLayout(string(showBytes), translationText, parsed.columns)

	// If connected to a terminal and riff is available, stream into riff for diff highlighting and paging
	if isTerminal(stdout) {
		if riffPath, err := exec.LookPath("riff"); err == nil {
			riffCmd := exec.Command(riffPath)
			if workDir != "" {
				riffCmd.Dir = workDir
			}
			riffCmd.Stdin = strings.NewReader(finalOutput)
			riffCmd.Stdout = stdout
			riffCmd.Stderr = stderr
			return riffCmd.Run()
		}
	}

	_, err = fmt.Fprint(stdout, finalOutput)
	return err
}
