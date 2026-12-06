package application

import (
	"context"
	"errors"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

const streamFlushInterval = 75 * time.Millisecond
const streamFlushBytes = 4096

func (o *TurnRunner) captureSession(job *roomJob, agent *chatroom.RoomAgent, event agentruntime.NormalizedStreamEvent) error {
	candidate := *agent
	changed := false
	if event.ProviderSessionID != "" {
		if candidate.ProviderSessionID != "" && candidate.ProviderSessionID != event.ProviderSessionID {
			return errors.New("provider replaced the fixed room session identity")
		}
		changed = candidate.ProviderSessionID != event.ProviderSessionID
		candidate.ProviderSessionID = event.ProviderSessionID
	}
	if event.NativeStorageHint != "" && event.NativeStorageHint != candidate.NativeStorageHint {
		candidate.NativeStorageHint, changed = event.NativeStorageHint, true
	}
	if changed {
		if err := o.saveAgent(job.context, job, candidate); err != nil {
			return err
		}
		*agent = candidate
	}
	return nil
}

type streamEdit struct {
	apply  func() error
	result chan error
}

// The stream owner serializes provider deltas, timer flushes and peer conflict
// notices. After it stops, peer edits are obsolete and the runner owns the reply.
func (job *roomJob) useStream(apply func() error) error {
	edit := streamEdit{apply: apply, result: make(chan error, 1)}
	select {
	case job.streamEdits <- edit:
		return <-edit.result
	case <-job.streamDone:
		return nil
	}
}
func (o *TurnRunner) startStreamFlusher(job *roomJob) func() error {
	timer := time.NewTimer(streamFlushInterval)
	timer.Stop()
	job.flushTimer = timer
	job.streamEdits = make(chan streamEdit)
	job.streamDone = make(chan struct{})
	stop := make(chan struct{})
	var failure error
	go func() {
		defer close(job.streamDone)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case edit := <-job.streamEdits:
				edit.result <- edit.apply()
			case <-timer.C:
				if job.pendingText.Len() > 0 {
					if failure = o.saveTextBatch(job, nil); failure != nil {
						job.cancel()
						return
					}
				}
			}
		}
	}()
	return func() error { close(stop); <-job.streamDone; return failure }
}

// recordStream runs on the stream owner. Text uses builders and bounded batches;
// provider JSON is retained for nontext events rather than every output token.
func (o *TurnRunner) recordStream(job *roomJob, event agentruntime.NormalizedStreamEvent, files []string) error {
	job.message.TouchedFiles = mergeStrings(job.message.TouchedFiles, files)
	if event.Type == agentruntime.TextDelta {
		firstPending := job.pendingText.Len() == 0
		job.text.WriteString(event.Text)
		job.pendingText.WriteString(event.Text)
		now := o.config.Clock.Now()
		if job.message.ContentMarkdown != "" && len(files) == 0 && !job.lastFlush.IsZero() && job.pendingText.Len() < streamFlushBytes && now.Sub(job.lastFlush) < streamFlushInterval {
			if firstPending && job.pendingText.Len() != 0 {
				job.flushTimer.Reset(streamFlushInterval - now.Sub(job.lastFlush))
			}
			return nil
		}
		job.flushTimer.Stop()
		return o.saveTextBatch(job, files)
	}
	job.flushTimer.Stop()
	flushText(job)
	job.message.TraceSteps = append(job.message.TraceSteps, event)
	job.lastFlush = o.config.Clock.Now()
	return o.saveMessage(job.context, job, "stream.event", &event)
}

// saveTextBatch runs on the stream owner.
func (o *TurnRunner) saveTextBatch(job *roomJob, files []string) error {
	event := flushText(job)
	event.TouchedFiles = files
	job.lastFlush = o.config.Clock.Now()
	return o.saveMessage(job.context, job, "stream.event", &event)
}

func flushText(job *roomJob) agentruntime.NormalizedStreamEvent {
	event := agentruntime.NormalizedStreamEvent{Type: agentruntime.TextDelta, Text: job.pendingText.String()}
	if job.pendingText.Len() != 0 {
		job.message.TraceSteps = append(job.message.TraceSteps, event)
		job.message.ContentMarkdown = job.text.String()
		job.pendingText.Reset()
	}
	return event
}

// A cancellation joined with a repository, provider or Git failure is an error.
func onlyCancellation(err error) bool {
	if err == nil {
		return false
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, cause := range joined.Unwrap() {
			if !onlyCancellation(cause) {
				return false
			}
		}
		return true
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return onlyCancellation(wrapped.Unwrap())
	}
	return errors.Is(err, context.Canceled)
}
