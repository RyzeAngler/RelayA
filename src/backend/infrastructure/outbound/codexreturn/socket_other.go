//go:build !unix

package codexreturn

func trustedFile(string, bool) (string, error) {
	return "", &blockedError{reason: "unix_socket_unsupported"}
}
