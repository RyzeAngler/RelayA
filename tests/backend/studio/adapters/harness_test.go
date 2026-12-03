package adapters_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const protocol = "suxuan.adapter.v1"
const manifestFile = "suxuan-adapter.json"
const cleanupBudget = 20 * time.Second

var management = []string{"SUXUAN_STUDIO_API_TOKEN", "SUXUAN_API_TOKEN", "SUXUAN_DEV_API_TOKEN", "VITE_SUXUAN_STUDIO_API_TOKEN", "VITE_SUXUAN_API_TOKEN"}

type obj = map[string]any

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func dir(t *testing.T, path string) string {
	t.Helper()
	check(t, os.MkdirAll(path, 0700))
	return path
}
func put(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".stage-")
	check(t, err)
	_, err = tmp.Write(data)
	closeErr := tmp.Close()
	check(t, errors.Join(err, closeErr))
	check(t, os.Chmod(tmp.Name(), mode))
	check(t, os.Rename(tmp.Name(), path))
}
func file(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	check(t, err)
	return data
}
func encode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	check(t, err)
	return data
}
func unique() string {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(data[:])
}
func eventually(t *testing.T, what string, limit time.Duration, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		if predicate() {
			return
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("%s: not observed within %s", what, limit)
		}
		time.Sleep(75 * time.Millisecond)
	}
}
func repo(t *testing.T) string {
	t.Helper()
	path, err := os.Getwd()
	check(t, err)
	if value := os.Getenv("SUXUAN_STEP03_REPO"); value != "" {
		path = value
	}
	for {
		if _, err := os.Stat(filepath.Join(path, "src/backend/cmd/suxuan-studio/main.go")); err == nil {
			return path
		}
		parent := filepath.Dir(path)
		if parent == path {
			t.Fatal("Studio source not found; staged tests require SUXUAN_STEP03_REPO")
		}
		path = parent
	}
}

var buildOnce sync.Once
var buildPath, buildDir string
var buildErr error

func TestMain(main *testing.M) {
	code := main.Run()
	if buildDir != "" {
		if err := os.RemoveAll(buildDir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
		}
	}
	os.Exit(code)
}
func studioBinary(t *testing.T) string {
	t.Helper()
	root := repo(t)
	buildOnce.Do(func() {
		buildDir, buildErr = os.MkdirTemp("", "step03-bin-")
		if buildErr != nil {
			return
		}
		buildPath = filepath.Join(buildDir, "suxuan-studio")
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-buildvcs=false", "-o", buildPath, "./src/backend/cmd/suxuan-studio")
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GO111MODULE=on", "GOWORK=off")
		output, err := cmd.CombinedOutput()
		if err != nil {
			buildErr = fmt.Errorf("build Studio: %w: %s", err, output)
		}
	})
	check(t, buildErr)
	return buildPath
}

type lab struct{ base, root, project, tools, token string }

func newLab(t *testing.T) *lab {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("direct Node shebang entrypoint requires Unix")
	}
	base := t.TempDir()
	testLab := &lab{base: base, root: dir(t, filepath.Join(base, "adapters")), project: dir(t, filepath.Join(base, "ordinary project")), tools: dir(t, filepath.Join(base, "tools")), token: unique()}
	for _, name := range []string{"node", "git"} {
		path, err := exec.LookPath(name)
		check(t, err)
		check(t, os.Symlink(path, filepath.Join(testLab.tools, name)))
	}
	return testLab
}
func (lab *lab) env(t *testing.T, roots []string) []string {
	t.Helper()
	env := []string{"HOME=" + dir(t, filepath.Join(lab.base, "home")), "TMPDIR=" + dir(t, filepath.Join(lab.base, "tmp")), "XDG_CONFIG_HOME=" + dir(t, filepath.Join(lab.base, "config")), "XDG_DATA_HOME=" + dir(t, filepath.Join(lab.base, "data")), "PATH=" + lab.tools, "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CEILING_DIRECTORIES=" + lab.base, "SUXUAN_ADAPTER_DIRS=" + strings.Join(roots, string(os.PathListSeparator)), "STEP03_CONTROL=present"}
	for _, name := range management {
		env = append(env, name+"=synthetic-"+name)
	}
	return env
}

type daemon struct {
	*lab
	url     string
	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error
	stopped bool
	client  *http.Client
}

func (lab *lab) start(t *testing.T, roots ...string) *daemon {
	t.Helper()
	binary := studioBinary(t)
	if len(roots) == 0 {
		roots = []string{lab.root}
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	check(t, err)
	address := listener.Addr().String()
	check(t, listener.Close())
	logPath := filepath.Join(lab.base, "studio-"+unique()+".log")
	log, err := os.Create(logPath)
	check(t, err)
	cmd := exec.Command(binary, "-http", address, "-db", filepath.Join(lab.base, "studio.db"), "-ipc", "studio.sock", "-api-token-stdin")
	cmd.Dir = lab.base
	cmd.Env = lab.env(t, roots)
	cmd.Stdin = strings.NewReader(lab.token + "\n")
	cmd.Stdout = log
	cmd.Stderr = log
	err = cmd.Start()
	check(t, log.Close())
	check(t, err)
	transport := &http.Transport{Proxy: nil}
	server := &daemon{lab: lab, url: "http://" + address + "/api/studio/v1", cmd: cmd, done: make(chan struct{}), client: &http.Client{Transport: transport, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}
	go func() { server.waitErr = cmd.Wait(); close(server.done) }()
	t.Cleanup(func() { server.stop(t); transport.CloseIdleConnections() })
	eventually(t, "authenticated Studio health on "+address, 45*time.Second, func() bool {
		select {
		case <-server.done:
			t.Fatalf("Studio exited: %v; %s", server.waitErr, tail(file(t, logPath), 2048))
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		resp, err := server.raw(ctx, "GET", "/health", nil, true)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == 200
	})
	return server
}
func (server *daemon) stop(t *testing.T) {
	t.Helper()
	if server.stopped {
		return
	}
	server.stopped = true
	err := server.cmd.Process.Signal(os.Interrupt)
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Error(err)
	}
	select {
	case <-server.done:
		if server.waitErr != nil {
			t.Errorf("Studio exit: %v", server.waitErr)
		}
	case <-time.After(25 * time.Second):
		t.Error("Studio did not stop gracefully in 25s")
		_ = server.cmd.Process.Kill()
		select {
		case <-server.done:
		case <-time.After(5 * time.Second):
			t.Error("Studio was not reaped")
		}
	}
}
func tail(data []byte, size int) string {
	if len(data) > size {
		data = data[len(data)-size:]
	}
	return string(data)
}
func (server *daemon) raw(ctx context.Context, method, path string, payload []byte, auth bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, server.url+path, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+server.token)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return server.client.Do(req)
}
func api[T any](t *testing.T, server *daemon, method, path string, input any, status int) T {
	t.Helper()
	var body []byte
	if input != nil {
		body = encode(t, input)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := server.raw(ctx, method, path, body, true)
	check(t, err)
	defer resp.Body.Close()
	var envelope struct {
		Code    *int
		Message string
		Data    json.RawMessage
	}
	check(t, json.NewDecoder(io.LimitReader(resp.Body, 40<<20)).Decode(&envelope))
	if resp.StatusCode != status || envelope.Code == nil || *envelope.Code != 0 {
		t.Fatalf("%s %s: HTTP %d: %.400s", method, path, resp.StatusCode, envelope.Message)
	}
	var out T
	check(t, json.Unmarshal(envelope.Data, &out))
	return out
}

func caps() obj {
	return obj{"studio_chat": true, "read_only": false, "native_tui": false, "hub_task": false, "project_register": true, "list_models": true}
}
func manifest(id, version string) obj {
	override := "SUXUAN_ADAPTER_" + strings.ReplaceAll(strings.ToUpper(id), "-", "_") + "_PATH"
	return obj{"schema_version": 1, "id": id, "display_name": "Contract " + id, "version": version, "protocol": protocol, "entrypoint": "entry.cjs", "description": "Step03 controlled adapter", "capabilities": caps(), "cli": obj{"default_executables": []string{"node"}, "env_override": override, "native_storage_hint": "", "visibility_boundary": "Temporary test project only"}}
}
func install(t *testing.T, root, id, mode, version string) string {
	t.Helper()
	path := dir(t, filepath.Join(root, id))
	put(t, filepath.Join(path, manifestFile), encode(t, manifest(id, version)), 0600)
	put(t, filepath.Join(path, "settings.json"), encode(t, obj{"mode": mode, "version": version}), 0600)
	source := file(t, "testdata/contract-channel.cjs")
	put(t, filepath.Join(path, "entry.cjs"), source, 0700)
	return path
}
