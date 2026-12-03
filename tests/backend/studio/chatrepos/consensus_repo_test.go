package chatrepos_test

import (
	"errors"
	"sync"
	"testing"

	"github.com/suxuan/suxuan/src/backend/studio/domain/chatroom"
)

func TestConsensusRevisionAndProjectOwnership(t *testing.T) {
	f := newFixture(t)
	item, err := f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{ProjectID: f.project.ID, Category: "constraint", Title: "Keep native sessions", Content: "No ephemeral mode", Pinned: true})
	must(t, err)
	if item.Revision != 1 {
		t.Fatalf("initial revision = %d", item.Revision)
	}
	item.Content = "Preserve fixed native session IDs"
	item, err = f.consensus.SaveConsensus(t.Context(), item)
	must(t, err)
	if item.Revision != 2 {
		t.Fatalf("updated revision = %d", item.Revision)
	}
	other, err := f.projects.CreateProject(t.Context(), chatroom.Project{RootPath: t.TempDir()})
	must(t, err)
	item.ProjectID = other.ID
	_, err = f.consensus.SaveConsensus(t.Context(), item)
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("consensus moved across projects: %v", err)
	}
	stored, err := f.consensus.GetConsensus(t.Context(), item.ID)
	must(t, err)
	if stored.ProjectID != f.project.ID || stored.Revision != 2 {
		t.Fatalf("failed write mutated consensus: %+v", stored)
	}
	items, err := f.consensus.ListConsensus(t.Context(), f.project.ID)
	must(t, err)
	if len(items) != 1 {
		t.Fatalf("consensus count = %d", len(items))
	}
	must(t, f.consensus.DeleteConsensus(t.Context(), item.ID))
	_, err = f.consensus.GetConsensus(t.Context(), item.ID)
	if !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("deleted consensus remains: %v", err)
	}
}

func TestConsensusCASHasOneWinnerAndCannotResurrectDeletedItem(t *testing.T) {
	f := newFixture(t)
	item, err := f.consensus.SaveConsensus(t.Context(), chatroom.ConsensusItem{
		ProjectID: f.project.ID, Category: "decision", Title: "one", Content: "original",
	})
	must(t, err)
	start := make(chan struct{})
	results := make(chan error, 2)
	var workers sync.WaitGroup
	for _, content := range []string{"first writer", "second writer"} {
		workers.Add(1)
		go func(content string) {
			defer workers.Done()
			<-start
			update := item
			update.Content = content
			_, err := f.consensus.SaveConsensus(t.Context(), update)
			results <- err
		}(content)
	}
	close(start)
	workers.Wait()
	close(results)
	winners, conflicts := 0, 0
	for err := range results {
		if err == nil {
			winners++
		} else if errors.Is(err, chatroom.ErrConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if winners != 1 || conflicts != 1 {
		t.Fatalf("CAS winners=%d conflicts=%d", winners, conflicts)
	}
	stored, err := f.consensus.GetConsensus(t.Context(), item.ID)
	must(t, err)
	if stored.Revision != 2 || stored.Content == "original" {
		t.Fatalf("CAS lost accepted change: %+v", stored)
	}
	must(t, f.consensus.DeleteConsensus(t.Context(), item.ID))
	_, err = f.consensus.SaveConsensus(t.Context(), stored)
	if !errors.Is(err, chatroom.ErrConflict) {
		t.Fatalf("deleted update did not conflict: %v", err)
	}
	_, err = f.consensus.GetConsensus(t.Context(), item.ID)
	if !errors.Is(err, chatroom.ErrNotFound) {
		t.Fatalf("stale update resurrected deleted consensus: %v", err)
	}
}
