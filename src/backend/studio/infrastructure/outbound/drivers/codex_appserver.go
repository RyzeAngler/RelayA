package drivers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/coder/websocket"
)

type CodexAppServers struct {
	mu      sync.Mutex
	members map[string]*codexApp
	closed  bool
	probes  sync.Map
}

func NewCodexAppServers() *CodexAppServers {
	return &CodexAppServers{members: make(map[string]*codexApp)}
}
func NewSharedCodex(config CommandConfig, servers *CodexAppServers) (*CodexDriver, error) {
	if servers == nil {
		return nil, errors.New("Codex app-server owner required")
	}
	d, err := NewCodex(config)
	if err == nil {
		d.servers = servers
	}
	return d, err
}

func (s *CodexAppServers) supports(ctx context.Context, config CommandConfig) (bool, error) {
	if runtime.GOOS == "windows" {
		return false, nil
	}
	exe, err := resolveExecutable(config)
	if err != nil {
		return false, err
	}
	info, err := os.Stat(exe)
	if err != nil {
		return false, err
	}
	key := fmt.Sprintf("%s:%d:%d", exe, info.Size(), info.ModTime().UnixNano())
	if v, ok := s.probes.Load(key); ok {
		return v.(bool), nil
	}
	for _, probe := range []struct{ cmd, flag string }{{"resume", "--remote"}, {"app-server", "--listen"}} {
		check, cancel := context.WithTimeout(ctx, 3*time.Second)
		var output []byte
		err := runCommand(check, processRequest{config: config, args: []string{probe.cmd, "--help"}, includeStderr: true}, func(r io.Reader) error { var e error; output, e = io.ReadAll(io.LimitReader(r, 256<<10)); return e })
		cancel()
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err != nil {
			detail, _, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
			if chars := []rune(detail); len(chars) > 300 {
				detail = string(chars[:300]) + "…"
			}
			if detail != "" {
				err = fmt.Errorf("%s (%w)", detail, err)
			}
			return false, fmt.Errorf("探测 Codex %s --help 失败，可重新扫描：%w", probe.cmd, err)
		}
		if !strings.Contains(string(output), probe.flag) {
			s.probes.Store(key, false)
			return false, nil
		}
	}
	s.probes.Store(key, true)
	return true, nil
}

type codexApp struct {
	config                   CommandConfig
	directory, socket, local string
	ctx                      context.Context
	cancel                   context.CancelFunc
	done                     chan struct{}
	exitErr                  error // published by closing done
	// Pool-owned under CodexAppServers.mu
	refs  int
	timer *time.Timer
	// A private TUI endpoint binds all writes to this room member.
	mu     sync.Mutex
	viewer *codexViewerEndpoint
}

func (s *CodexAppServers) acquire(ctx context.Context, id string, config CommandConfig, dir string) (*codexApp, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, errors.New("Codex app-server owner stopped")
	}
	app := s.members[id]
	if app != nil {
		select {
		case <-app.done:
			app = nil
		default:
		}
	}
	if app != nil && (app.directory != dir || app.config.Executable != config.Executable) {
		if app.refs != 0 {
			return nil, nil, errors.New("Codex executable changed while the session is active")
		}
		app.cancel()
		app = nil
	}
	if app == nil {
		// macOS TMPDIR frequently exceeds sockaddr_un's path limit.
		local, err := os.MkdirTemp("/tmp", "suxuan-codex-")
		if err != nil {
			return nil, nil, err
		}
		lifetime, cancel := context.WithCancel(context.Background())
		app = &codexApp{config: config, directory: dir, local: local, socket: filepath.Join(local, "server"), ctx: lifetime, cancel: cancel, done: make(chan struct{})}
		s.members[id] = app
		go app.serve()
	}
	if app.timer != nil {
		app.timer.Stop()
	}
	app.refs++
	return app, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		app.refs--
		if app.refs == 0 {
			app.timer = time.AfterFunc(time.Minute, func() {
				s.mu.Lock()
				defer s.mu.Unlock()
				if app.refs == 0 && s.members[id] == app {
					delete(s.members, id)
					app.cancel()
				}
			})
		}
	}, nil
}

func (app *codexApp) serve() {
	r, w, err := os.Pipe()
	if err == nil {
		err = runCommand(app.ctx, processRequest{config: app.config, args: []string{"app-server", "--listen", "unix://" + app.socket}, workingDir: app.directory, stdin: r}, func(r io.Reader) error { _, e := io.Copy(io.Discard, r); return e })
		_ = r.Close()
		_ = w.Close()
	}
	app.cancel()
	app.exitErr = errors.Join(err, os.RemoveAll(app.local))
	close(app.done)
}

func (s *CodexAppServers) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	apps := make([]*codexApp, 0, len(s.members))
	for _, a := range s.members {
		apps = append(apps, a)
		a.cancel()
		if a.timer != nil {
			a.timer.Stop()
		}
	}
	s.mu.Unlock()
	for _, app := range apps {
		select {
		case <-app.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

const codexStartupTimeout = time.Minute

func (app *codexApp) dial(ctx context.Context) (*websocket.Conn, error) {
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", app.socket)
	}}
	defer transport.CloseIdleConnections()
	// Codex loads the user's profile before it binds its private socket.
	timeoutErr := fmt.Errorf("等待 Codex app-server 就绪超时（%s）: %w", codexStartupTimeout, context.DeadlineExceeded)
	start, cancel := context.WithTimeoutCause(ctx, codexStartupTimeout, timeoutErr)
	defer cancel()
	retry := time.NewTicker(100 * time.Millisecond)
	defer retry.Stop()
	for {
		c, _, err := websocket.Dial(start, "ws://localhost/", &websocket.DialOptions{HTTPClient: &http.Client{Transport: transport}})
		if err == nil {
			c.SetReadLimit(16 << 20)
			return c, nil
		}
		if cause := context.Cause(start); cause != nil {
			return nil, cause
		}
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, fmt.Errorf("连接 Codex app-server: %w", err)
		}
		select {
		case <-app.done:
			if app.exitErr != nil {
				return nil, fmt.Errorf("Codex app-server 启动时退出: %w", app.exitErr)
			}
			return nil, errors.New("Codex app-server 已退出，未建立连接")
		case <-start.Done():
			return nil, context.Cause(start)
		case <-retry.C:
		}
	}
}
