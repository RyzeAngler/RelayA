package eventbus_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/studio/domain/agentruntime"
	"github.com/suxuan/suxuan/src/backend/studio/platform/eventbus"
)

func TestServiceEventsSnapshotIsolationAndUnsubscribe(t *testing.T) {
	bus, err := eventbus.New(2, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	left, closeLeft := bus.Subscribe()
	right, closeRight := bus.Subscribe()
	defer closeRight()
	now := time.Now()
	service := agentruntime.BackgroundService{ID: "service", Status: "running", Args: []string{"original"}, StartedAt: &now}
	if err := bus.PublishBackgroundService(t.Context(), service); err != nil {
		t.Fatal(err)
	}
	service.Args[0] = "caller mutation"
	a, b := <-left, <-right
	a.Service.Args[0] = "subscriber mutation"
	if b.Service.Args[0] != "original" || b.Service.Status != "running" || b.ID == "" || b.Type != "background_service.updated" {
		t.Fatalf("shared event=%+v", b)
	}
	closeLeft()
	closeLeft()
	if _, ok := <-left; ok {
		t.Fatal("unsubscribed channel remains open")
	}
}
func TestSlowEventConsumerGetsResetWithoutFailingServicePublish(t *testing.T) {
	bus, err := eventbus.New(1, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	stream, unsubscribe := bus.Subscribe()
	defer unsubscribe()
	if err := bus.PublishBackgroundService(t.Context(), agentruntime.BackgroundService{}); err != nil {
		t.Fatal(err)
	}
	if err := bus.PublishBackgroundService(t.Context(), agentruntime.BackgroundService{}); err != nil {
		t.Fatalf("slow viewer changed service outcome: %v", err)
	}
	<-stream
	if event := <-stream; event.Type != "stream_reset" {
		t.Fatalf("missing explicit reset: %+v", event)
	}
	if _, ok := <-stream; ok {
		t.Fatal("overflow did not disconnect slow subscriber")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := bus.PublishBackgroundService(ctx, agentruntime.BackgroundService{}); err != context.Canceled {
		t.Fatalf("cancelled publish=%v", err)
	}
	if _, err := eventbus.New(0, slog.Default()); err == nil {
		t.Fatal("zero buffer accepted")
	}
}
