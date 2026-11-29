package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
)

type avatarOptions struct {
	pickIndex func(n int) int
}

func defaultAvatarOptions() avatarOptions {
	return avatarOptions{
		pickIndex: rand.IntN,
	}
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func parseAccountsServiceIcon(content string) (icon string, hasEmptyIcon bool) {
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSuffix(line, "\r")
		if val, ok := strings.CutPrefix(trimmed, "Icon="); ok {
			if val != "" {
				return val, false
			}
			hasEmptyIcon = true
		}
	}
	return "", hasEmptyIcon
}

func patchAccountsServiceUserFile(existing string, iconPath string) string {
	lines := strings.Split(existing, "\n")
	for i, line := range lines {
		if strings.TrimSuffix(line, "\r") == "Icon=" {
			lines[i] = "Icon=" + iconPath
			return strings.Join(lines, "\n")
		}
	}
	for i, line := range lines {
		if strings.TrimSuffix(line, "\r") == "[User]" {
			out := make([]string, 0, len(lines)+1)
			out = append(out, lines[:i+1]...)
			out = append(out, "Icon="+iconPath)
			out = append(out, lines[i+1:]...)
			return strings.Join(out, "\n")
		}
	}
	return existing + fmt.Sprintf("\n[User]\nIcon=%s\n", iconPath)
}

func runAssignUserAvatars(args []string, opts avatarOptions) error {
	if len(args) < 3 {
		return nil
	}

	facesDir := args[0]
	accountsDir := args[1]
	users := args[2:]

	facesEntries, err := os.ReadDir(facesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("reading faces directory %s: %w", facesDir, err)
	}

	var faces []string
	for _, entry := range facesEntries {
		p := filepath.Join(facesDir, entry.Name())
		if isRegularFile(p) {
			faces = append(faces, p)
		}
	}
	if len(faces) == 0 {
		return nil
	}

	iconsDir := filepath.Join(accountsDir, "icons")
	usersDir := filepath.Join(accountsDir, "users")
	if err := os.MkdirAll(iconsDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(usersDir, 0o755); err != nil {
		return err
	}

	faceHash := make(map[string]string, len(faces))
	hashCount := make(map[string]int, len(faces))
	for _, face := range faces {
		sum, err := fileSHA256(face)
		if err != nil {
			return fmt.Errorf("hashing face %s: %w", face, err)
		}
		faceHash[face] = sum
		hashCount[sum] = 0
	}

	countedUsers := make(map[string]bool)
	userEntries, err := os.ReadDir(usersDir)
	if err != nil {
		return fmt.Errorf("reading users directory %s: %w", usersDir, err)
	}
	for _, entry := range userEntries {
		userFile := filepath.Join(usersDir, entry.Name())
		if !isRegularFile(userFile) {
			continue
		}
		data, err := os.ReadFile(userFile)
		if err != nil {
			continue
		}
		iconPath, _ := parseAccountsServiceIcon(string(data))
		if iconPath != "" && isRegularFile(iconPath) {
			if sum, err := fileSHA256(iconPath); err == nil {
				if _, known := hashCount[sum]; known {
					hashCount[sum]++
				}
			}
			countedUsers[entry.Name()] = true
		}
	}

	iconEntries, err := os.ReadDir(iconsDir)
	if err != nil {
		return fmt.Errorf("reading icons directory %s: %w", iconsDir, err)
	}
	for _, entry := range iconEntries {
		if countedUsers[entry.Name()] {
			continue
		}
		iconFile := filepath.Join(iconsDir, entry.Name())
		if !isRegularFile(iconFile) {
			continue
		}
		if sum, err := fileSHA256(iconFile); err == nil {
			if _, known := hashCount[sum]; known {
				hashCount[sum]++
			}
		}
	}

	pick := opts.pickIndex
	if pick == nil {
		pick = rand.IntN
	}

	for _, user := range users {
		iconFile := filepath.Join(iconsDir, user)
		userFile := filepath.Join(usersDir, user)

		if _, err := os.Lstat(iconFile); err == nil {
			continue
		}
		if isRegularFile(userFile) {
			data, err := os.ReadFile(userFile)
			if err == nil {
				if icon, _ := parseAccountsServiceIcon(string(data)); icon != "" {
					continue
				}
			}
		}

		minCount := -1
		for _, face := range faces {
			c := hashCount[faceHash[face]]
			if minCount == -1 || c < minCount {
				minCount = c
			}
		}

		var candidates []string
		for _, face := range faces {
			if hashCount[faceHash[face]] == minCount {
				candidates = append(candidates, face)
			}
		}

		chosen := candidates[pick(len(candidates))]
		chosenData, err := os.ReadFile(chosen)
		if err != nil {
			return fmt.Errorf("reading chosen avatar %s: %w", chosen, err)
		}
		if err := os.WriteFile(iconFile, chosenData, 0o644); err != nil {
			return fmt.Errorf("writing avatar icon %s: %w", iconFile, err)
		}

		if !isRegularFile(userFile) {
			content := fmt.Sprintf("[User]\nIcon=%s\nSystemAccount=false\n", iconFile)
			if err := os.WriteFile(userFile, []byte(content), 0o600); err != nil {
				return fmt.Errorf("creating user file %s: %w", userFile, err)
			}
		} else {
			info, err := os.Stat(userFile)
			if err != nil {
				return err
			}
			existing, err := os.ReadFile(userFile)
			if err != nil {
				return err
			}
			patched := patchAccountsServiceUserFile(string(existing), iconFile)
			if err := os.WriteFile(userFile, []byte(patched), info.Mode().Perm()); err != nil {
				return fmt.Errorf("updating user file %s: %w", userFile, err)
			}
		}

		hashCount[faceHash[chosen]]++
	}

	return nil
}
