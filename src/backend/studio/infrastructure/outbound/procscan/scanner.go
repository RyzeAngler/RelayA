// Package procscan inspects exact known executable identities for the current
// user. A display name alone never authorizes process termination.
package procscan

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

func knownToolNames() map[string]bool {
	names := map[string]bool{"pi": true}
	for _, kind := range agentruntime.AgentTypes() {
		metadata, _ := agentruntime.AgentInfo(kind)
		names[metadata.DefaultExecutable] = true
	}
	return names
}

type observation struct {
	PID, ParentPID, PGID                    int
	Owner, Executable, Script, Started, TTY string
	StartedAt                               time.Time
	Arguments                               []string
}
type issuedIdentity struct {
	process observation
	expires time.Time
}
type Scanner struct {
	paths    map[string]string
	aliases  map[string][]string
	runtimes map[string]bool
	secret   [32]byte
	mu       sync.Mutex
	issued   map[string]issuedIdentity
}

func NewDefault() (*Scanner, error) {
	paths := make(map[string]string)
	for name := range knownToolNames() {
		executable, err := exec.LookPath(name)
		if err == nil {
			paths[name] = executable
		} else if !errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("resolve scanner executable %s: %w", name, err)
		}
	}
	return New(paths)
}

func New(paths map[string]string) (*Scanner, error) {
	scanner := &Scanner{paths: make(map[string]string), aliases: make(map[string][]string), runtimes: make(map[string]bool), issued: make(map[string]issuedIdentity)}
	if _, err := rand.Read(scanner.secret[:]); err != nil {
		return nil, err
	}
	for name, executable := range paths {
		if !knownToolNames()[name] || !filepath.IsAbs(executable) {
			return nil, errors.New("scanner requires absolute paths for known tool names")
		}
		canonical, err := filepath.EvalSymlinks(executable)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("resolve scanner identity: %w", err)
		}
		scanner.paths[name] = canonical
		scanner.aliases[name] = []string{canonical}
	}
	if err := scanner.resolveScriptIdentities(); err != nil {
		return nil, err
	}
	return scanner, nil
}

func (s *Scanner) Scan(ctx context.Context) ([]agentruntime.DiscoveredProcess, error) {
	observations, owner, err := s.platformSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	ancestors := ancestorSet(observations, os.Getpid())
	result := make([]agentruntime.DiscoveredProcess, 0)
	now := time.Now()
	s.mu.Lock()
	for token, issued := range s.issued {
		if now.After(issued.expires) {
			delete(s.issued, token)
		}
	}
	s.mu.Unlock()
	for _, item := range observations {
		name := s.match(item)
		if name == "" || item.Owner != owner {
			continue
		}
		reason := protectionReason(item, ancestors)
		token := s.identity(item)
		s.mu.Lock()
		s.issued[token] = issuedIdentity{process: item, expires: now.Add(30 * time.Second)}
		s.mu.Unlock()
		ports, portErr := processPorts(ctx, item.PID)
		row := agentruntime.DiscoveredProcess{PID: item.PID, ParentPID: item.ParentPID, Name: name, Executable: item.Executable, ScriptPath: item.Script,
			Arguments: displayArguments(item.Arguments), ArgumentsKnown: len(item.Arguments) > 0,
			StartedAt: item.StartedAt, Identity: token, CanTerminate: reason == "", ProtectionReason: reason, Ports: ports, PortsKnown: portErr == nil,
			RuntimeSeconds: runtimeSeconds(now, item.StartedAt)}
		if portErr != nil {
			row.PortError = portErr.Error()
		}
		if !row.ArgumentsKnown {
			row.ArgumentsError = "OS process arguments are unavailable"
		}
		result = append(result, row)
	}
	return result, nil
}

func (s *Scanner) match(item observation) string {
	for name, identities := range s.aliases {
		for _, known := range identities {
			if samePath(item.Executable, known) || (s.isRuntime(item.Executable) && samePath(item.Script, known)) {
				return name
			}
		}
	}
	return ""
}
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
func (s *Scanner) isRuntime(executable string) bool {
	for known := range s.runtimes {
		if samePath(executable, known) {
			return true
		}
	}
	return false
}
func (s *Scanner) identity(item observation) string {
	hash := hmac.New(sha256.New, s.secret[:])
	fmt.Fprintf(hash, "%d\x00%s\x00%s\x00%s\x00%s", item.PID, item.Owner, item.Started, item.Executable, item.Script)
	return hex.EncodeToString(hash.Sum(nil))
}
func ancestorSet(items []observation, pid int) map[int]bool {
	parents := make(map[int]int, len(items))
	for _, item := range items {
		parents[item.PID] = item.ParentPID
	}
	ancestors := make(map[int]bool)
	for pid > 0 && !ancestors[pid] {
		ancestors[pid] = true
		pid = parents[pid]
	}
	return ancestors
}
func protectionReason(item observation, ancestors map[int]bool) string {
	if item.Started == "" {
		return "process creation identity is unavailable"
	}
	if ancestors[item.PID] {
		return "current process or ancestor"
	}
	if item.TTY != "" && item.TTY != "?" && item.TTY != "??" && item.TTY != "-" {
		return "interactive terminal process"
	}
	if item.ParentPID > 1 {
		return "active parent process; only detached orphan processes may be terminated"
	}
	if item.PGID != item.PID {
		return "process does not own an isolated process group"
	}
	return ""
}

func (s *Scanner) Terminate(ctx context.Context, pid int, identity string, confirmed bool) error {
	if !confirmed {
		return agentruntime.ErrProcessConfirmationRequired
	}
	s.mu.Lock()
	issued, ok := s.issued[identity]
	s.mu.Unlock()
	if !ok || issued.process.PID != pid || time.Now().After(issued.expires) {
		return agentruntime.ErrProcessIdentityChanged
	}
	observations, owner, err := s.platformSnapshot(ctx)
	if err != nil {
		return err
	}
	ancestors := ancestorSet(observations, os.Getpid())
	for _, item := range observations {
		if item.PID != pid {
			continue
		}
		if item.Owner != owner || s.identity(item) != identity || s.match(item) == "" || protectionReason(item, ancestors) != "" {
			return agentruntime.ErrProcessIdentityChanged
		}
		if err := platformTerminate(ctx, item); err != nil {
			return err
		}
		s.mu.Lock()
		delete(s.issued, identity)
		s.mu.Unlock()
		return nil
	}
	return agentruntime.ErrProcessIdentityChanged
}

func runtimeSeconds(now, started time.Time) int64 {
	if started.IsZero() || started.After(now) {
		return 0
	}
	return int64(now.Sub(started).Seconds())
}

// Paths reports the explicitly resolved executable identities for diagnosis.
func (s *Scanner) Paths() map[string]string {
	result := make(map[string]string, len(s.paths))
	for name, value := range s.paths {
		result[name] = strings.TrimSpace(value)
	}
	return result
}
