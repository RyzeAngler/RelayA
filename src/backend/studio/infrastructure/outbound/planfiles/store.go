// Package planfiles confines collaboration artifacts to their owning session.
package planfiles

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
	"go.yaml.in/yaml/v3"
)

type Store struct{}

const maxArtifactBytes = 8 << 20

// OpenSessionDirectory returns a directory handle confined to the current project and session.
func OpenSessionDirectory(projectRoot, sessionID string, create bool) (*os.Root, error) {
	if !filepath.IsLocal(sessionID) || strings.ContainsAny(sessionID, "/\\") || sessionID == "." {
		return nil, fmt.Errorf("%w: invalid session directory", chatroom.ErrInvalidArgument)
	}
	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		return nil, err
	}
	for _, segment := range []string{"docs", ".suxuan", sessionID} {
		child, err := openDirectory(root, segment, create)
		root.Close()
		if err != nil {
			return nil, err
		}
		root = child
	}
	return root, nil
}

func artifactName(sessionID, filename string) (string, error) {
	name := path.Base(filename)
	if !filepath.IsLocal(name) || strings.ContainsAny(name, "\\:\r\n") || !strings.EqualFold(path.Ext(name), ".md") || filename != path.Join("docs", ".suxuan", sessionID, name) {
		return "", fmt.Errorf("%w: invalid session artifact path %q", chatroom.ErrInvalidArgument, filename)
	}
	return name, nil
}

func readArtifact(directory *os.Root, filename string) ([]byte, error) {
	info, err := directory.Lstat(filename)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected regular artifact file %q", filename)
	}
	file, err := openRegular(directory, filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("artifact identity changed: %s", filename)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxArtifactBytes+1))
	if len(data) > maxArtifactBytes {
		return nil, fmt.Errorf("artifact exceeds %d bytes", maxArtifactBytes)
	}
	return data, err
}

// Write into a new file and rename it so readers never see partial Markdown or JSON.
func writeArtifact(directory *os.Root, name string, content []byte) error {
	temp := ".pending-" + uuid.NewString()
	file, err := directory.OpenFile(temp, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0644)
	if err != nil {
		return err
	}
	defer directory.Remove(temp)
	_, err = file.Write(content)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := directory.Rename(temp, name); err != nil {
		return err
	}
	return syncDirectory(directory)
}

// EnsureSnapshot records the first confirmed graph. Resume also calls this
// after crash recovery in case the process stopped immediately after the SQL commit.
func (s Store) EnsureSnapshot(projectRoot string, plan chatroom.ExecutionPlan) error {
	if chatroom.IsFileSession(plan.SessionID) {
		return s.SyncGraph(projectRoot, []chatroom.ExecutionPlan{plan})
	}
	directory, err := OpenSessionDirectory(projectRoot, plan.SessionID, true)
	if err != nil {
		return err
	}
	defer directory.Close()
	name := fmt.Sprintf("plan-%02d.json", plan.PlanSeq)
	info, err := directory.Lstat(name)
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected regular plan snapshot %q", name)
		}
		stored, err := readArtifact(directory, name)
		if err != nil {
			return err
		}
		var header struct {
			ID        string `json:"id"`
			SessionID string `json:"session_id"`
			PlanSeq   int    `json:"plan_seq"`
		}
		if err := json.Unmarshal(stored, &header); err != nil {
			return err
		}
		if header.ID != plan.ID || header.SessionID != plan.SessionID || header.PlanSeq != plan.PlanSeq {
			return fmt.Errorf("snapshot %q belongs to a different plan", name)
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	return writeArtifact(directory, name, append(data, '\n'))
}

// ReadPlanArtifact serves only the explicitly assigned output of a node.
func (s Store) ReadPlanArtifact(projectRoot string, plan chatroom.ExecutionPlan, nodeID string) (string, error) {
	var outputFile string
	for _, node := range plan.Nodes {
		if node.ID == nodeID {
			if chatroom.IsFileSession(plan.SessionID) {
				if len(node.Deliveries) > 0 {
					return s.ReadDelivery(projectRoot, plan.SessionID, node.Deliveries[0])
				}
				if node.OutputSHA256 == "" {
					return "", chatroom.ErrNotFound
				}
				return s.ReadDelivery(projectRoot, plan.SessionID, chatroom.DeliveryRef{Path: node.OutputFile, SHA256: node.OutputSHA256, Bytes: node.OutputBytes})
			}
			outputFile = node.OutputFile
			break
		}
	}
	if outputFile == "" {
		return "", chatroom.ErrNotFound
	}
	name, err := artifactName(plan.SessionID, outputFile)
	if err != nil {
		return "", err
	}
	directory, err := OpenSessionDirectory(projectRoot, plan.SessionID, false)
	if err != nil {
		return "", err
	}
	defer directory.Close()
	data, err := readArtifact(directory, name)
	if errors.Is(err, fs.ErrNotExist) {
		return "", chatroom.ErrNotFound
	}
	return string(data), err
}

type artifactHeader struct {
	SessionID string               `yaml:"session_id"`
	PlanSeq   int                  `yaml:"plan_seq"`
	NodeID    string               `yaml:"node_id"`
	Agent     string               `yaml:"agent"`
	Role      string               `yaml:"role"`
	Verdict   chatroom.NodeVerdict `yaml:"verdict"`
	Inputs    []string             `yaml:"inputs,omitempty"`
}

func (s Store) Capture(projectRoot string, plan chatroom.ExecutionPlan, node chatroom.PlanNode, reply string) (chatroom.NodeVerdict, error) {
	if chatroom.IsFileSession(plan.SessionID) {
		if _, err := s.InspectDelivery(projectRoot, plan.SessionID, node.OutputFile, node.OutputFormat); err != nil {
			return "", err
		}
		return chatroom.VerdictDone, nil
	}
	directory, err := OpenSessionDirectory(projectRoot, plan.SessionID, false)
	if err != nil {
		return "", err
	}
	defer directory.Close()
	name, err := artifactName(plan.SessionID, node.OutputFile)
	if err != nil {
		return "", err
	}
	info, err := directory.Lstat(name)
	if err == nil && !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected regular artifact file %q", name)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if len(reply) > maxArtifactBytes || strings.TrimSpace(reply) == "" {
		return "", errors.New("empty or oversized node artifact")
	}
	data := bytes.TrimSpace(bytes.ReplaceAll([]byte(reply), []byte("\r\n"), []byte("\n")))
	header := artifactHeader{SessionID: plan.SessionID, PlanSeq: plan.PlanSeq, NodeID: node.ID, Agent: node.AgentID, Role: node.Role, Verdict: chatroom.VerdictDone, Inputs: node.InputFiles}
	if node.Role == "verifier" {
		header.Verdict = ""
	}
	body := data
	if bytes.HasPrefix(data, []byte("---\n")) {
		fields, content, found := bytes.Cut(data[4:], []byte("\n---\n"))
		if !found {
			return "", errors.New("invalid artifact frontmatter")
		}
		var supplied artifactHeader
		if err := yaml.Unmarshal(fields, &supplied); err != nil {
			return "", fmt.Errorf("invalid artifact frontmatter: %w", err)
		}
		if supplied.SessionID != "" && supplied.SessionID != plan.SessionID || supplied.PlanSeq != 0 && supplied.PlanSeq != plan.PlanSeq || supplied.NodeID != "" && supplied.NodeID != node.ID {
			return "", errors.New("artifact belongs to another session, plan or node")
		}
		if supplied.Verdict != "" {
			header.Verdict = supplied.Verdict
		}
		body = content
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return "", errors.New("empty artifact body")
	}
	switch header.Verdict {
	case chatroom.VerdictDone:
		if node.Role == "verifier" {
			return "", errors.New("verifier must return pass, needs_fix or blocked")
		}
	case chatroom.VerdictPass, chatroom.VerdictNeedsFix, chatroom.VerdictBlocked:
	default:
		return "", fmt.Errorf("unknown artifact verdict %q", header.Verdict)
	}
	fields, err := yaml.Marshal(header)
	if err != nil {
		return "", err
	}
	content := append([]byte("---\n"), fields...)
	content = append(content, []byte("---\n\n")...)
	content = append(content, bytes.TrimSpace(body)...)
	return header.Verdict, writeArtifact(directory, name, append(content, '\n'))
}

func (s Store) RequireNewOutput(projectRoot, sessionID, outputFile string) error {
	if chatroom.IsFileSession(sessionID) {
		return s.requireFreshFile(projectRoot, sessionID, outputFile)
	}
	name, err := artifactName(sessionID, outputFile)
	if err != nil {
		return err
	}
	directory, err := OpenSessionDirectory(projectRoot, sessionID, false)
	if err != nil {
		return err
	}
	defer directory.Close()
	if _, err = directory.Lstat(name); err == nil {
		return fmt.Errorf("artifact already exists: %s", outputFile)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
