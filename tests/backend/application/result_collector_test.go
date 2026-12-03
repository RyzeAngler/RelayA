package application_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suxuan/suxuan/src/backend/application"
	"github.com/suxuan/suxuan/src/backend/domain/artifact"
	"github.com/suxuan/suxuan/src/backend/domain/identity"
	"github.com/suxuan/suxuan/src/backend/domain/result"
	"github.com/suxuan/suxuan/src/backend/infrastructure/outbound/filestore"
)

type collectorClock struct{ now time.Time }

func (c collectorClock) Now() time.Time { return c.now }

func TestResultCollectorCollectsManifestFiles(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, time.August, 31, 10, 0, 0, 0, time.UTC)
	collector, err := application.NewResultCollector(application.ResultCollectorConfig{
		FileDirectory: t.TempDir(),
		OwnerPersonID: identity.NewPersonID(),
		Files:         filestore.New(),
		Clock:         collectorClock{now: now},
	})
	if err != nil {
		t.Fatalf("NewResultCollector: %v", err)
	}
	attemptID := identity.NewAttemptID()
	directory, err := collector.StagingDirectory(ctx, attemptID)
	if err != nil {
		t.Fatalf("StagingDirectory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "report.txt"), []byte("result file"), 0o600); err != nil {
		t.Fatalf("write result file: %v", err)
	}
	writeManifest(t, directory, application.ResultManifest{
		Version: application.ResultManifestVersion,
		Files:   []application.ResultManifestFile{{Path: "report.txt", Title: "Report", MIMEType: "text/plain"}},
	})

	collected, err := collector.Collect(ctx, identity.NewTaskID(), attemptID, result.Bundle{Summary: "completed"})
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(collected.Artifacts) != 1 || len(collected.Bundle.Items) != 1 {
		t.Fatalf("collected result = %#v", collected)
	}
	value := collected.Artifacts[0]
	if value.Status != artifact.StatusReady || value.SizeBytes != int64(len("result file")) || value.SHA256 == "" || value.OwnerPersonID == "" || value.TaskID == nil {
		t.Fatalf("artifact = %#v", value)
	}
	item := collected.Bundle.Items[0]
	if item.Kind != result.KindArtifact || item.Title != "Report" || item.ArtifactID == nil || item.Content != "" {
		t.Fatalf("result item = %#v", item)
	}
	if *item.ArtifactID != value.ID {
		t.Fatalf("result item artifact = %s, want %s", *item.ArtifactID, value.ID)
	}
}

func TestResultCollectorRejectsUnsafeAndInvalidManifests(t *testing.T) {
	tests := []struct {
		name     string
		manifest application.ResultManifest
		path     string
		prepare  func(*testing.T, string)
		want     string
	}{
		{
			name:     "parent traversal",
			manifest: application.ResultManifest{Version: application.ResultManifestVersion, Files: []application.ResultManifestFile{{Path: "../outside.txt"}}},
			want:     "escapes the staging directory",
		},
		{
			name:     "absolute path",
			manifest: application.ResultManifest{Version: application.ResultManifestVersion, Files: []application.ResultManifestFile{{Path: "/tmp/outside.txt"}}},
			want:     "relative portable path",
		},
		{
			name:     "directory",
			manifest: application.ResultManifest{Version: application.ResultManifestVersion, Files: []application.ResultManifestFile{{Path: "directory"}}},
			prepare: func(t *testing.T, directory string) {
				t.Helper()
				if err := os.Mkdir(filepath.Join(directory, "directory"), 0o700); err != nil {
					t.Fatalf("mkdir result directory: %v", err)
				}
			},
			want: "regular file",
		},
		{
			name:     "duplicate path",
			manifest: application.ResultManifest{Version: application.ResultManifestVersion, Files: []application.ResultManifestFile{{Path: "same.txt"}, {Path: "./same.txt"}}},
			prepare: func(t *testing.T, directory string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(directory, "same.txt"), []byte("same"), 0o600); err != nil {
					t.Fatalf("write duplicate fixture: %v", err)
				}
			},
			want: "duplicate path",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			collector, err := application.NewResultCollector(application.ResultCollectorConfig{FileDirectory: t.TempDir(), OwnerPersonID: identity.NewPersonID(), Files: filestore.New()})
			if err != nil {
				t.Fatalf("NewResultCollector: %v", err)
			}
			attemptID := identity.NewAttemptID()
			directory, err := collector.StagingDirectory(context.Background(), attemptID)
			if err != nil {
				t.Fatalf("StagingDirectory: %v", err)
			}
			if test.prepare != nil {
				test.prepare(t, directory)
			}
			writeManifest(t, directory, test.manifest)
			_, err = collector.Collect(context.Background(), identity.NewTaskID(), attemptID, result.Bundle{Summary: "completed"})
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Collect error = %v, want substring %q", err, test.want)
			}
		})
	}
}

func TestResultCollectorRejectsSymlinkAndOversizedFiles(t *testing.T) {
	collector, err := application.NewResultCollector(application.ResultCollectorConfig{
		FileDirectory: t.TempDir(),
		OwnerPersonID: identity.NewPersonID(),
		Files:         filestore.New(),
		MaxFileBytes:  4,
		MaxTotalBytes: 4,
	})
	if err != nil {
		t.Fatalf("NewResultCollector: %v", err)
	}
	ctx := context.Background()
	attemptID := identity.NewAttemptID()
	directory, err := collector.StagingDirectory(ctx, attemptID)
	if err != nil {
		t.Fatalf("StagingDirectory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "large.txt"), []byte("large"), 0o600); err != nil {
		t.Fatalf("write large result: %v", err)
	}
	writeManifest(t, directory, application.ResultManifest{Version: application.ResultManifestVersion, Files: []application.ResultManifestFile{{Path: "large.txt"}}})
	if _, err := collector.Collect(ctx, identity.NewTaskID(), attemptID, result.Bundle{Summary: "completed"}); err == nil || !strings.Contains(err.Error(), "exceeds maximum size") {
		t.Fatalf("oversized Collect error = %v", err)
	}

	symlinkAttempt := identity.NewAttemptID()
	symlinkDirectory, err := collector.StagingDirectory(ctx, symlinkAttempt)
	if err != nil {
		t.Fatalf("symlink StagingDirectory: %v", err)
	}
	target := filepath.Join(t.TempDir(), "target.txt")
	if err := os.WriteFile(target, []byte("target"), 0o600); err != nil {
		t.Fatalf("write symlink target: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(symlinkDirectory, "link.txt")); err != nil {
		t.Skipf("symlink creation is unavailable: %v", err)
	}
	writeManifest(t, symlinkDirectory, application.ResultManifest{Version: application.ResultManifestVersion, Files: []application.ResultManifestFile{{Path: "link.txt"}}})
	if _, err := collector.Collect(ctx, identity.NewTaskID(), symlinkAttempt, result.Bundle{Summary: "completed"}); err == nil || !strings.Contains(err.Error(), "symbolic") {
		t.Fatalf("symlink Collect error = %v", err)
	}
}

func TestResultCollectorRejectsUndeclaredFiles(t *testing.T) {
	collector, err := application.NewResultCollector(application.ResultCollectorConfig{FileDirectory: t.TempDir(), OwnerPersonID: identity.NewPersonID(), Files: filestore.New()})
	if err != nil {
		t.Fatalf("NewResultCollector: %v", err)
	}
	attemptID := identity.NewAttemptID()
	directory, err := collector.StagingDirectory(context.Background(), attemptID)
	if err != nil {
		t.Fatalf("StagingDirectory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "declared.txt"), []byte("declared"), 0o600); err != nil {
		t.Fatalf("write declared file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "leftover.tmp"), []byte("leftover"), 0o600); err != nil {
		t.Fatalf("write undeclared file: %v", err)
	}
	writeManifest(t, directory, application.ResultManifest{Version: application.ResultManifestVersion, Files: []application.ResultManifestFile{{Path: "declared.txt"}}})
	if _, err := collector.Collect(context.Background(), identity.NewTaskID(), attemptID, result.Bundle{Summary: "completed"}); err == nil || !strings.Contains(err.Error(), "not declared") {
		t.Fatalf("undeclared file Collect error = %v", err)
	}
}

func writeManifest(t *testing.T, directory string, manifest application.ResultManifest) {
	t.Helper()
	value, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(directory, "result-manifest.json"), value, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
}
