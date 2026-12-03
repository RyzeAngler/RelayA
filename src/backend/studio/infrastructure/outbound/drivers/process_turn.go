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
	sessionID   string
	seenSession bool
	terminal    bool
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
	processCtx, stop := context.WithCancel(ctx)
	defer stop()
	var exitTimer *time.Timer
	err := runProcess(processCtx, command, func(raw json.RawMessage) error {
		if stream.terminal {
			return errors.New("studio driver emitted an event after its terminal result")
		}
		err := parse(raw, stream)
		if err == nil && stream.terminalErr != nil {
			// Let the CLI close stdout normally after reporting the failure.
			// Keep process-tree cleanup bounded if it never exits.
			exitTimer = time.AfterFunc(time.Second, stop)
		}
		return err
	})
	if exitTimer != nil {
		exitTimer.Stop()
	}
	err = errors.Join(stream.terminalErr, err)
	if err == nil && (!stream.seenSession || !stream.terminal) {
		err = errors.New("studio driver stream ended without a confirmed session and terminal result")
	}
	final := agentruntime.NormalizedStreamEvent{
		Type: agentruntime.Completed, ProviderSessionID: stream.sessionID, RawJSON: stream.terminalRaw,
	}
	if err != nil {
		final.Type, final.Error = agentruntime.Failed, err.Error()
		if ctx.Err() != nil {
			final.Type = agentruntime.Cancelled
		}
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
