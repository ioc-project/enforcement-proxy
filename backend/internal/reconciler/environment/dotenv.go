// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// Package environment reads protected literal dotenv input without shell expansion.
package environment

import (
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

var ErrInvalid = errors.New("invalid or unavailable installation environment")

var literalAssignment = regexp.MustCompile(`^(?:export\s+)?([A-Za-z_][A-Za-z0-9_]*)\s*[=:](.*)$`)

func Load(path string) (map[string]string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, ErrInvalid
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() > 1024*1024 {
		return nil, ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
	if err != nil || len(raw) > 1024*1024 || !utf8.Valid(raw) {
		return nil, ErrInvalid
	}
	return Parse(string(raw))
}

// Match scripts/lib/literal_dotenv.py: values are data, never shell or Compose
// interpolation. Unknown lines are ignored, later assignments win, quotes may
// span lines, and escapes are interpreted only for the matching quote syntax.
func Parse(raw string) (map[string]string, error) {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.NewReplacer("\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n").Replace(raw)
	lines := strings.Split(raw, "\n")
	if strings.HasSuffix(raw, "\n") {
		lines = lines[:len(lines)-1]
	}
	result := map[string]string{}
	for index := 0; index < len(lines); index++ {
		match := literalAssignment.FindStringSubmatch(strings.TrimSpace(lines[index]))
		if match == nil {
			continue
		}
		key, value := match[1], strings.TrimLeftFunc(match[2], unicode.IsSpace)
		if value == "" || value[0] != '\'' && value[0] != '"' {
			value = match[2]
			previousSpace := false
			for cursor, char := range value {
				if char == '#' && previousSpace {
					value = value[:cursor]
					break
				}
				previousSpace = unicode.IsSpace(char)
			}
			result[key] = strings.TrimSpace(value)
			continue
		}
		quote, cursor := value[0], 1
		var output strings.Builder
		for {
			if cursor == len(value) {
				index++
				if index == len(lines) {
					return nil, ErrInvalid
				}
				output.WriteByte('\n')
				value = lines[index]
				cursor = 0
				continue
			}
			char := value[cursor]
			cursor++
			if char == quote {
				tail := strings.TrimSpace(value[cursor:])
				if tail != "" && !strings.HasPrefix(tail, "#") {
					return nil, ErrInvalid
				}
				break
			}
			if char == '\\' && cursor < len(value) {
				following := value[cursor]
				escaped, known := map[byte]byte{'n': '\n', 'r': '\r', 't': '\t', '\\': '\\', '"': '"'}[following]
				if following == quote || quote == '"' && known {
					if !known {
						escaped = following
					}
					output.WriteByte(escaped)
					cursor++
					continue
				}
			}
			output.WriteByte(char)
		}
		result[key] = output.String()
	}
	return result, nil
}
