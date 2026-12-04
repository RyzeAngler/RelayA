package planfiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type CanvasNode = chatroom.CanvasNode
type CanvasEdge = chatroom.CanvasEdge
type Canvas = chatroom.Canvas

// OpenMemoryFile opens the session journal for reading, or for append and repair
// when create is true. The caller holds the session lock during mutations.
func OpenMemoryFile(dir *os.Root, create bool) (*os.File, error) {
	const name = "memory.jsonl"
	if create {
		file, err := openMemoryHandle(dir, name, os.O_CREATE|os.O_EXCL|os.O_RDWR)
		if err == nil {
			if err = errors.Join(file.Sync(), syncDirectory(dir)); err != nil {
				file.Close()
				return nil, err
			}
			return file, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	before, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("共享记忆不是普通文件")
	}
	flag := os.O_RDONLY
	if create {
		flag = os.O_RDWR
	}
	file, err := openMemoryHandle(dir, name, flag)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) || !singleLink(file, after) {
		file.Close()
		return nil, errors.Join(errors.New("共享记忆文件已被替换或包含硬链接"), err)
	}
	return file, nil
}

func initializeMemory(dir *os.Root) error {
	f, err := OpenMemoryFile(dir, true)
	if err != nil {
		return err
	}
	return f.Close()
}

// SyncGraph accepts either a full session or an updated execution. Older
// revisions cannot undo a newer projection when workers finish concurrently.
func (Store) SyncGraph(projectRoot string, plans []chatroom.ExecutionPlan) (err error) {
	if len(plans) == 0 {
		return nil
	}
	id := plans[0].SessionID
	if !chatroom.IsFileSession(id) {
		return nil
	}
	dir, err := OpenSessionDirectory(projectRoot, id, true)
	if err != nil {
		return err
	}
	defer dir.Close()
	unlock, err := lockFile(projectRoot, id, "canvas", false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	if err := initializeMemory(dir); err != nil {
		return err
	}
	g := Canvas{SessionID: id, Revisions: map[string]int64{}, Nodes: []CanvasNode{}, Edges: []CanvasEdge{}}
	if raw, e := readArtifact(dir, "dag.json"); e == nil {
		if err := json.Unmarshal(raw, &g); err != nil {
			return fmt.Errorf("读取 dag.json: %w", err)
		}
		if g.SessionID != id || g.Revisions == nil {
			return errors.New("dag.json 与会话不匹配")
		}
	} else if !errors.Is(e, fs.ErrNotExist) {
		return e
	}
	updates := make(map[string]chatroom.ExecutionPlan)
	for _, p := range plans {
		if p.SessionID != id {
			return errors.New("画布包含多个会话")
		}
		if rev, ok := g.Revisions[p.ID]; !ok || p.Revision >= rev {
			updates[p.ID] = p
		}
	}
	if len(updates) == 0 {
		return nil
	}
	kept := make([]CanvasNode, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		if _, replaced := updates[n.Execution]; !replaced {
			kept = append(kept, n)
		}
	}
	for _, p := range updates {
		g.Revisions[p.ID] = p.Revision
		for _, n := range p.Nodes {
			refs := append([]chatroom.DeliveryRef{}, n.Deliveries...)
			if len(refs) == 0 && n.OutputSHA256 != "" {
				refs = append(refs, chatroom.DeliveryRef{Path: n.OutputFile, SHA256: n.OutputSHA256, Bytes: n.OutputBytes})
			}
			kept = append(kept, CanvasNode{
				ID: p.ID + "/" + n.ID, Execution: p.ID, MemberID: n.AgentID, Title: n.Title, Status: n.Status,
				Deliveries: refs, Inputs: append([]string{}, n.InputFiles...), Received: n.NativeCompleted || (n.MessageID != "" && n.Status == chatroom.NodeStatusCompleted),
			})
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].ID < kept[j].ID })
	g.Nodes = kept
	g.Edges = []CanvasEdge{}
	owners := make(map[string]string)
	for _, n := range g.Nodes {
		for _, ref := range n.Deliveries {
			owners[ref.Path] = n.ID
		}
	}
	for _, n := range g.Nodes {
		if !n.Received {
			continue
		}
		for _, input := range n.Inputs {
			if owner := owners[input]; owner != "" && owner != n.ID {
				g.Edges = append(g.Edges, CanvasEdge{From: owner, To: n.ID, Path: input})
			}
		}
	}
	raw, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	if len(raw)+1 > maxArtifactBytes {
		return errors.New("dag.json 超过 8 MiB")
	}
	return writeArtifact(dir, "dag.json", append(raw, '\n'))
}

func (Store) ReadCanvas(projectRoot, sessionID string) (Canvas, error) {
	var g Canvas
	dir, err := OpenSessionDirectory(projectRoot, sessionID, false)
	if err != nil {
		return g, err
	}
	defer dir.Close()
	raw, err := readArtifact(dir, "dag.json")
	if err != nil {
		return g, err
	}
	if err = json.Unmarshal(raw, &g); err != nil {
		return g, err
	}
	if g.SessionID != sessionID {
		return Canvas{}, errors.New("dag.json 与会话不匹配")
	}
	return g, nil
}
