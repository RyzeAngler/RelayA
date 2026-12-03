package application

import (
	"context"
	"io"
)

type TerminalCommand struct {
	Release     func() error
	Executable  string
	Args        []string
	Directory   string
	Environment []string
}

type TerminalSize struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

func (size TerminalSize) Valid() bool {
	return size.Cols >= 2 && size.Cols <= 500 && size.Rows >= 2 && size.Rows <= 300
}

type TerminalProcess interface {
	io.ReadWriter
	Resize(TerminalSize) error
	Wait() (int, error)
	Close() error
}

type TerminalCommandResolver interface {
	ResolveTerminal(context.Context, TerminalTarget) (TerminalCommand, error)
}

type TerminalLauncher interface {
	Start(TerminalCommand, TerminalSize) (TerminalProcess, error)
}

type TerminalLeaseSource interface {
	AcquireTerminal(context.Context, string) (TerminalTarget, func() error, error)
}
