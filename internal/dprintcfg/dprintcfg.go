package dprintcfg

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var pinnedNpmPluginRe = regexp.MustCompile(`^npm:(@[^/@\s]+/)?[^/@\s]+@[^/@\s]+$`)

type Config struct {
	Gofumpt struct {
		LangVersion string `json:"langVersion"`
	} `json:"gofumpt"`
	Plugins []string `json:"plugins"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return cfg, nil
}

func Parse(data []byte) (*Config, error) {
	var cfg Config
	if err := json.Unmarshal(StripJSONCComments(data), &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// NpmTarballURL validates that spec is a version-pinned npm: plugin specifier
// and returns its registry tarball URL.
func NpmTarballURL(spec string) (string, error) {
	if !pinnedNpmPluginRe.MatchString(spec) {
		return "", fmt.Errorf("plugin %q must be a version-pinned npm: specifier (e.g. npm:@dprint/json@0.26.0)", spec)
	}
	withoutPrefix := strings.TrimPrefix(spec, "npm:")
	idx := strings.LastIndex(withoutPrefix, "@")
	pkgName := withoutPrefix[:idx]
	version := withoutPrefix[idx+1:]
	unscopedName := pkgName
	if slash := strings.LastIndex(pkgName, "/"); slash >= 0 {
		unscopedName = pkgName[slash+1:]
	}
	return fmt.Sprintf("https://registry.npmjs.org/%s/-/%s-%s.tgz", pkgName, unscopedName, version), nil
}

func StripJSONCComments(src []byte) []byte {
	var out bytes.Buffer
	out.Grow(len(src))

	inString := false
	escaped := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inString {
			out.WriteByte(c)
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
			}
			continue
		}

		if c == '"' {
			inString = true
			out.WriteByte(c)
			continue
		}
		if c == '/' && i+1 < len(src) {
			if src[i+1] == '/' {
				i += 2
				for i < len(src) && src[i] != '\n' {
					i++
				}
				if i < len(src) {
					out.WriteByte('\n')
				}
				continue
			}
			if src[i+1] == '*' {
				i += 2
				for i+1 < len(src) && !(src[i] == '*' && src[i+1] == '/') {
					i++
				}
				i++
				continue
			}
		}
		out.WriteByte(c)
	}
	return out.Bytes()
}
