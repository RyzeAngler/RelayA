package processcmd

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"
)

// Quoting follows cross-spawn 7.0.6 lib/util/escape.js (MIT, accompanying notice).
// A forwarding npm shim needs a second caret layer for its %* expansion.
func batchCommandLine(interpreter, executable string, args []string, doubleEscape bool) (string, error) {
	for _, value := range append([]string{interpreter, executable}, args...) {
		if strings.ContainsAny(value, "\x00\r\n") {
			return "", errors.New("Windows batch arguments cannot contain NUL, CR or LF; pass multiline input through stdin")
		}
	}
	if strings.ContainsRune(executable, '"') {
		return "", errors.New("Windows batch executable path cannot contain a quote")
	}
	parts := []string{escapeBatchMeta(executable)}
	for _, arg := range args {
		parts = append(parts, batchArgument(arg, doubleEscape))
	}
	line := windowsArgument(interpreter) + ` /d /s /v:off /c "` + strings.Join(parts, " ") + `"`
	if len(utf16.Encode([]rune(line))) > 8191 {
		return "", fmt.Errorf("Windows batch command exceeds the 8191-character cmd.exe limit")
	}
	return line, nil
}

func batchArgument(value string, doubleEscape bool) string {
	value = escapeBatchMeta(windowsArgument(value))
	if doubleEscape {
		value = escapeBatchMeta(value)
	}
	return value
}

func windowsArgument(value string) string {
	var result strings.Builder
	result.WriteByte('"')
	slashes := 0
	for _, char := range value {
		if char == '\\' {
			slashes++
			continue
		}
		if char == '"' {
			result.WriteString(strings.Repeat(`\`, 2*slashes+1))
		} else {
			result.WriteString(strings.Repeat(`\`, slashes))
		}
		slashes = 0
		result.WriteRune(char)
	}
	result.WriteString(strings.Repeat(`\`, 2*slashes))
	result.WriteByte('"')
	return result.String()
}

func escapeBatchMeta(value string) string {
	var result strings.Builder
	for _, char := range value {
		if strings.ContainsRune("()[]%!^\"`<>&|;, *?", char) {
			result.WriteByte('^')
		}
		result.WriteRune(char)
	}
	return result.String()
}

func isNpmShim(executable string, content []byte) bool {
	path := strings.ToLower(strings.ReplaceAll(executable, `\`, "/"))
	text := strings.ToLower(string(content))
	return strings.Contains(path, "/node_modules/.bin/") ||
		(strings.Contains(text, "%*") && strings.Contains(text, "node") && strings.Contains(text, "%~dp0"))
}
