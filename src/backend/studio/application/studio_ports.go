package application

import (
	"context"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

type ProjectStore interface {
	ListProjects(context.Context) ([]chatroom.Project, error)
	GetProject(context.Context, string) (chatroom.Project, error)
	CreateProject(context.Context, chatroom.Project) (chatroom.Project, error)
	UpdateProject(context.Context, chatroom.Project) (chatroom.Project, error)
	DeleteProject(context.Context, string) error
}

type RoomStore interface {
	ResetRoomSession(context.Context, string, string) (chatroom.Room, error)
	ListRooms(context.Context, string) ([]chatroom.Room, error)
	GetRoom(context.Context, string) (chatroom.Room, error)
	CreateRoom(context.Context, chatroom.Room) (chatroom.Room, error)
	CreateRoomWithAgents(context.Context, chatroom.Room, []chatroom.RoomAgent) (chatroom.Room, error)
	RenameRoom(context.Context, string, string) (chatroom.Room, error)
	DeleteRoom(context.Context, string) error
	ListRoomAgents(context.Context, string) ([]chatroom.RoomAgent, error)
	GetRoomAgent(context.Context, string) (chatroom.RoomAgent, error)
	CreateRoomAgent(context.Context, chatroom.RoomAgent) (chatroom.RoomAgent, error)
	UpdateRoomAgent(context.Context, chatroom.RoomAgent) error
	DeleteRoomAgent(context.Context, string) error
}

type MessageStore interface {
	MessageByID(context.Context, string, string) (chatroom.RoomMessage, error)
	AppendMessages(context.Context, []chatroom.RoomMessage) ([]chatroom.RoomMessage, error)
	AppendMessage(context.Context, chatroom.RoomMessage) (chatroom.RoomMessage, error)
	UpdateMessage(context.Context, chatroom.RoomMessage) (chatroom.RoomMessage, error)
	MessagesAfter(context.Context, string, int64) ([]chatroom.RoomMessage, error)
	MaxMessageSeq(context.Context, string) (int64, error)
}

type ConsensusStore interface {
	ListConsensus(context.Context, string) ([]chatroom.ConsensusItem, error)
	GetConsensus(context.Context, string) (chatroom.ConsensusItem, error)
	SaveConsensus(context.Context, chatroom.ConsensusItem) (chatroom.ConsensusItem, error)
	DeleteConsensus(context.Context, string) error
}

type CheckpointReader interface {
	GetCheckpoint(context.Context, string) (chatroom.RolloverCheckpoint, error)
}

type RolloverStore interface {
	CheckpointReader
	SnapshotRollover(context.Context, string) (chatroom.RolloverSnapshot, error)
	CommitRollover(context.Context, chatroom.RolloverSnapshot, chatroom.RolloverCheckpoint) error
}

type RoomAgentGate interface {
	Acquire(context.Context, string) (func(), error)
}

type SummaryRequest struct {
	Agent     chatroom.RoomAgent
	Project   chatroom.Project
	Room      chatroom.Room
	Messages  []chatroom.RoomMessage
	Consensus []chatroom.ConsensusItem
	CutoffSeq int64
}

type SummaryGenerator interface {
	GenerateSummary(context.Context, SummaryRequest) (string, error)
}

type ComposedContext struct {
	Prompt            string
	CutoffSeq         int64
	ConsensusDigest   string
	ConsensusIncluded bool
}
