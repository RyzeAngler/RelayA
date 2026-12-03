//go:build windows

package localrpc_test

import (
	"github.com/suxuan/suxuan/src/backend/pkg/localrpc"
	"testing"
)

func TestWindowsPipeUnicodeVectorsMatchElectron(t *testing.T) {
	for root, suffix := range map[string]string{
		`C:\Users\İΣABC\Suxuan\data`: "ec4374ee1591e2ba",
		`C:\Users\ΟΣ\Suxuan\data`:    "1081e30b19334c4d",
	} {
		got, err := localrpc.ServicePipe(root, "hub")
		if err != nil || got != `\\.\pipe\suxuan-hub-`+suffix {
			t.Fatalf("root=%q pipe=%q err=%v", root, got, err)
		}
	}
}
