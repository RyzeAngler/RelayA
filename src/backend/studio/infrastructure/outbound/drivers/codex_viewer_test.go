//go:build !windows

package drivers

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestCodexViewerPreservesPluginErrorsAndConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	// Use a short socket path, as the desktop does on macOS.
	dir, err := os.MkdirTemp("/tmp", "ra-view-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "up")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	const failure = `{ "id":1, "error":{"code":-32603,"message":"marketplace unavailable","data":{"retryable":true}}, "_meta":{"trace":"plugin"} }`
	// A plugin catalog can be larger than the limit used for Studio turn events.
	catalog := []byte(`{"id":2,"result":{"fixture":"` + strings.Repeat("a", (16<<20)+1) + `"}}`)
	upstream := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, e := websocket.Accept(w, r, nil)
		if e != nil {
			return
		}
		defer c.CloseNow()
		for _, exchange := range []struct {
			method   string
			response []byte
		}{
			{"plugin/list", []byte(failure)},
			{"app/installed", catalog},
			{"thread/list", []byte(`{"id":3,"result":{"data":[{"id":"other","preview":"private"},{"id":"bound","future":123}],"nextCursor":null}}`)},
		} {
			var f rpcFrame
			if err := wsjson.Read(ctx, c, &f); err != nil {
				t.Errorf("upstream read: %v", err)
				return
			}
			if f.Method != exchange.method {
				t.Errorf("got %s, want %s", f.Method, exchange.method)
				return
			}
			if err := c.Write(ctx, websocket.MessageText, exchange.response); err != nil {
				t.Errorf("upstream write: %v", err)
				return
			}
		}
		<-ctx.Done()
	})}
	go upstream.Serve(listener)
	defer upstream.Close()
	app := &codexApp{ctx: ctx, socket: socket, viewer: &codexViewerEndpoint{thread: "bound", clients: make(map[*websocket.Conn]bool)}}
	proxy := httptest.NewServer(http.HandlerFunc(app.serveViewer))
	defer proxy.Close()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(proxy.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	c.SetReadLimit(32 << 20)
	for i, method := range []string{"plugin/list", "app/installed", "thread/list", "thread/read", "thread/start"} {
		params := map[string]any{}
		if method == "thread/read" {
			params["threadId"] = "other"
		} else if method == "thread/start" {
			params["threadId"] = "bound"
		}
		if err := wsjson.Write(ctx, c, map[string]any{"id": i + 1, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		_, raw, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		switch i {
		case 0:
			if string(raw) != failure {
				t.Fatalf("plugin error changed: %s", raw)
			}
		case 1:
			if !bytes.Equal(raw, catalog) {
				t.Fatal("native catalog changed")
			}
		case 2:
			if bytes.Contains(raw, []byte("other")) || !bytes.Contains(raw, []byte(`"future":123`)) {
				t.Fatalf("thread scope: %s", raw)
			}
		default:
			var response rpcFrame
			if err := json.Unmarshal(raw, &response); err != nil || response.Error == nil {
				t.Fatalf("invalid rejection: %s", raw)
			}
		}
	}
}

func TestCodexViewerCatalogScope(t *testing.T) {
	for _, tc := range []struct{ name, method, result, want string }{
		{"loaded", "thread/loaded/list", `{"data":["other","bound"],"nextCursor":"more"}`, `{"data":["bound"],"nextCursor":null}`},
		{"older thread on later page", "thread/list", `{"data":[{"id":"other"}],"nextCursor":"more"}`, `{"data":[],"nextCursor":"more"}`},
		{"current section", "threadSection/list", `{"thread":{"id":"bound","section":{"id":"s","name":"Here"}}}`, `{"data":[{"id":"s","name":"Here"}],"nextCursor":null}`},
		{"unsectioned", "threadSection/list", `{"thread":{"id":"bound","section":null}}`, `{"data":[],"nextCursor":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := scopeViewerList([]byte(`{"id":"page","result":`+tc.result+`}`), tc.method, "bound")
			if err != nil {
				t.Fatal(err)
			}
			var frame rpcFrame
			if err := json.Unmarshal(got, &frame); err != nil {
				t.Fatal(err)
			}
			if string(frame.Result) != tc.want {
				t.Fatalf("result = %s; want %s", frame.Result, tc.want)
			}
		})
	}
}
