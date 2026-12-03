// Package serviceauth reads private service credentials before children start.
package serviceauth

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const maxTokenBytes = 4096

// Load consumes the selected development environment credential or a private
// stdin line. Both management credentials are removed before returning.
func Load(input io.Reader, environment string, fromStdin bool) (string, error) {
	token := os.Getenv(environment)
	var failures []error
	for _, name := range []string{"SUXUAN_API_TOKEN", "SUXUAN_STUDIO_API_TOKEN", "SUXUAN_DEV_API_TOKEN", "VITE_SUXUAN_API_TOKEN", "VITE_SUXUAN_STUDIO_API_TOKEN"} {
		failures = append(failures, os.Unsetenv(name))
	}
	if err := errors.Join(failures...); err != nil {
		return "", fmt.Errorf("clear service credentials: %w", err)
	}
	if fromStdin {
		line, err := bufio.NewReaderSize(input, maxTokenBytes+2).ReadSlice('\n')
		if err != nil {
			return "", errors.New("private service credential requires a bounded newline-terminated stdin line")
		}
		token = string(line[:len(line)-1])
	}
	if len(token) == 0 || len(token) > maxTokenBytes || strings.IndexFunc(token, func(r rune) bool { return r <= ' ' || r >= 127 }) >= 0 {
		return "", errors.New("service credential must contain 1 to 4096 printable non-space ASCII bytes")
	}
	return token, nil
}
