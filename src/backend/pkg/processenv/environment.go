// Package processenv preserves native tool environments without management credentials.
package processenv

import (
	"os"
	"strings"
)

// WithoutManagementTokens returns an independent environment with Suxuan's
// management credentials removed. A nil environment inherits the current process.
func WithoutManagementTokens(environment []string) []string {
	if environment == nil {
		environment = os.Environ()
	}
	result := make([]string, 0, len(environment))
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if managementTokenName(name) {
			continue
		}
		result = append(result, entry)
	}
	return result
}

func managementTokenName(name string) bool {
	key := strings.TrimPrefix(strings.ToUpper(name), "VITE_")
	return strings.HasPrefix(key, "SUXUAN_") && strings.HasSuffix(key, "_API_TOKEN")
}
