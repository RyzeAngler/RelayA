package localrpc

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
)

// ServicePipe isolates each Windows service by its absolute user data root.
// Electron uses the same ASCII case fold and UTF-8 SHA256 prefix. Unicode
// remains unchanged because JavaScript and Go lowercase mappings can differ.
func ServicePipe(dataRoot, service string) (string, error) {
	if service != "hub" && service != "studio" {
		return "", fmt.Errorf("unknown local service %q", service)
	}
	root, err := filepath.Abs(dataRoot)
	if err != nil {
		return "", fmt.Errorf("resolve service data root: %w", err)
	}
	canonical := strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, root)
	digest := sha256.Sum256([]byte(canonical))
	return `\\.\pipe\suxuan-` + service + "-" + hex.EncodeToString(digest[:8]), nil
}
