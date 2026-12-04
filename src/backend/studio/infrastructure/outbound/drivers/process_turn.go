package drivers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
)

type turnStream struct {
	initialized bool
	sessionID   string
	seenSession bool
	terminal    bool
	finalText   string
	terminalRaw json.RawMessage
	terminalErr error // A provider-reported failure in a well-formed terminal frame.
	nativeHint  string
	texts       map[string]string
	emit        func(agentruntime.NormalizedStreamEvent) error
}

func validateTurn(request agentruntime.TurnRequest, emit func(agentruntime.NormalizedStreamEvent) error) error {
	if emit == nil {
		return errors.New("studio stream event consumer is required")
	}
	if strings.TrimSpace(request.Prompt) == "" {
		return errors.New("studio turn prompt is required")
	}
	if !filepath.IsAbs(request.WorkingDir) {
		return errors.New("studio turn working directory must be absolute")
	}
	info, err := os.Stat(request.WorkingDir)
	if err != nil {
		return fmt.Errorf("studio turn working directory %q is unavailable: %w", request.WorkingDir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("studio turn working directory %q is not a directory", request.WorkingDir)
	}
	if request.ProviderSessionID != "" && !validSessionID(request.ProviderSessionID) {
		return errors.New("studio provider session ID is invalid")
	}
	if strings.HasPrefix(strings.TrimSpace(request.Model), "-") {
		return errors.New("studio model must not start with '-'")
	}
	return nil
}

func validSessionID(value string) bool {
	return len(value) > 0 && len(value) <= 256 && value[0] != '-' && strings.IndexFunc(value, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("._:-", r)
	}) == -1
}

func runStructuredTurn(ctx context.Context, request agentruntime.TurnRequest, command processRequest, nativeHint string, parse func(json.RawMessage, *turnStream) error, emit func(agentruntime.NormalizedStreamEvent) error) error {
	if err := validateTurn(request, emit); err != nil {
		return err
	}
	stream := &turnStream{
		sessionID: request.ProviderSessionID, nativeHint: nativeHint,
		texts: make(map[string]string), emit: emit,
	}
	processCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	var exitTimer *time.Timer
	var parseErr error
	err := runProcess(processCtx, command, func(raw json.RawMessage) error {
		if stream.terminal {
			return errors.New("studio driver emitted an event after its terminal result")
		}
		parseErr = parse(raw, stream)
		if parseErr == nil && stream.terminal {
			// Let the CLI close stdout normally after reporting its result.
			// Keep process-tree cleanup bounded if it never exits.
			grace := 10 * time.Second
			if stream.terminalErr != nil {
				grace = 2 * time.Second
			}
			exitTimer = time.AfterFunc(grace, func() { stop(errors.New("CLI did not exit after reporting its terminal result")) })
		}
		return parseErr
	})
	if exitTimer != nil {
		exitTimer.Stop()
	}
	err = errors.Join(stream.nativeError(ctx), err)
	if err == nil && (!stream.seenSession || !stream.terminal) {
		err = fmt.Errorf("%w: studio driver stream ended without a confirmed session and terminal result", agentruntime.ErrUnconfirmed)
	} else if err != nil && stream.terminalErr == nil && ctx.Err() == nil && (stream.terminal || stream.seenSession && parseErr == nil) {
		err = errors.Join(agentruntime.ErrUnconfirmed, err)
	}
	final := agentruntime.NormalizedStreamEvent{
		Type: agentruntime.Completed, ProviderSessionID: stream.sessionID, RawJSON: stream.terminalRaw,
	}
	if err != nil {
		final.Type, final.Error = terminalEventType(err), err.Error()
	} else {
		final.FinalText = stream.finalText
	}
	return errors.Join(err, emit(final))
}

func (s *turnStream) acceptSession(id string, raw json.RawMessage) error {
	if id == "" {
		return nil
	}
	if !validSessionID(id) {
		return errors.New("studio driver emitted an invalid native session ID")
	}
	if s.sessionID != "" && s.sessionID != id {
		return fmt.Errorf("studio native session drift: expected %q, got %q", s.sessionID, id)
	}
	s.sessionID = id
	if s.seenSession {
		return nil
	}
	s.seenSession = true
	return s.publish(agentruntime.NormalizedStreamEvent{
		Type: agentruntime.SessionStarted, NativeStorageHint: s.nativeHint, RawJSON: raw,
	})
}

func (s *turnStream) publish(event agentruntime.NormalizedStreamEvent) error {
	event.ProviderSessionID = s.sessionID
	return s.emit(event)
}

func (s *turnStream) publishText(itemID, text string, cumulative bool, raw json.RawMessage) error {
	if cumulative {
		previous := s.texts[itemID]
		s.texts[itemID] = text
		text = strings.TrimPrefix(text, previous)
	}
	if text == "" {
		return nil
	}
	return s.publish(agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: text, RawJSON: raw})
}

func terminalEventType(err error) agentruntime.EventType {
	switch {
	case errors.Is(err, agentruntime.ErrUnconfirmed), errors.Is(err, context.DeadlineExceeded):
		return agentruntime.Unconfirmed
	case errors.Is(err, agentruntime.ErrAwaitingInput):
		return agentruntime.WaitingForInput
	case errors.Is(err, agentruntime.ErrInterrupted):
		return agentruntime.Interrupted
	case errors.Is(err, agentruntime.ErrLimitReached):
		return agentruntime.LimitReached
	case errors.Is(err, context.Canceled):
		return agentruntime.Cancelled
	default:
		return agentruntime.Failed
	}
}

// A native interruption is a confirmed Studio cancellation only if Studio
// actually canceled this process. Keep unrelated exit or cleanup errors.
func (s *turnStream) nativeError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.Canceled) && errors.Is(s.terminalErr, agentruntime.ErrInterrupted) {
		return context.Canceled
	}
	return s.terminalErr
}
