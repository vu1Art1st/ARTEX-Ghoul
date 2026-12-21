package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestTaskArtifactsRoutesGated(t *testing.T) {
	t.Setenv("GHOUL_TASK_ARTIFACTS", "off")
	_, _, reqOff := trafficEvidenceServer(t)
	if w := reqOff(http.MethodGet, "/api/tasks/1/artifacts", ""); w.Code != http.StatusNotFound {
		t.Fatalf("default-off artifact route status=%d, want 404", w.Code)
	}
	t.Setenv("GHOUL_TASK_ARTIFACTS", "on")
	_, _, reqOn := trafficEvidenceServer(t)
	if w := reqOn(http.MethodGet, "/api/tasks/1/artifacts", ""); w.Code != http.StatusOK {
		t.Fatalf("enabled artifact route status=%d body=%s, want 200", w.Code, w.Body.String())
	}
}

func TestTaskArtifactResolverScopeAndGate(t *testing.T) {
	s, recorded, _ := trafficEvidenceServer(t)
	pg := s.m.PG()
	f, err := pg.GetFinding(recorded.FindingID)
	if err != nil || f == nil || f.TaskID == nil {
		t.Fatalf("load finding: %v %+v", err, f)
	}
	taskID := strconv.FormatInt(*f.TaskID, 10)
	taskKey := taskID
	t.Setenv("GHOUL_TASK_ARTIFACTS", "on")
	t.Cleanup(func() {
		_, _ = pg.Exec(`DELETE FROM task_artifacts WHERE task_id=$1`, taskKey)
	})

	makeArtifact := func(findingID int64, name, note string) *db.TaskArtifact {
		t.Helper()
		storage := filepath.ToSlash(filepath.Join("tasks", taskKey, "artifacts", name))
		abs := filepath.Join(s.m.dir, filepath.FromSlash(storage))
		if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte("fake-png-bytes"), 0o600); err != nil {
			t.Fatal(err)
		}
		a := &db.TaskArtifact{TaskID: taskID, FindingID: findingID, Name: name, Kind: "image", Mime: "image/png", SizeBytes: 14, Storage: storage, Note: note}
		if err := pg.InsertTaskArtifact(context.Background(), a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	bound := makeArtifact(f.ID, "bound.png", "bound caption")
	taskLevel := makeArtifact(0, "task.png", "task caption")

	resolve := s.artifactImageResolver(map[int64]bool{f.ID: true}, taskID, f.ID)
	if data, caption, ok := resolve(bound.ID); !ok || string(data) != "fake-png-bytes" || caption != "bound caption" {
		t.Fatalf("bound artifact resolve = (%q, %q, %v)", data, caption, ok)
	}
	if _, _, ok := resolve(taskLevel.ID); ok {
		t.Fatal("single-finding resolver embedded task-level artifact")
	}
	if _, _, ok := resolve(bound.ID); !ok {
		t.Fatal("bound artifact should embed")
	}
	otherFinding := s.artifactImageResolver(map[int64]bool{f.ID: true}, taskID, f.ID+9999)
	if _, _, ok := otherFinding(bound.ID); ok {
		t.Fatal("cross-finding artifact leaked")
	}
	crossTask := s.artifactImageResolver(map[int64]bool{f.ID: true}, "other-task", f.ID)
	if _, _, ok := crossTask(bound.ID); ok {
		t.Fatal("cross-task artifact leaked")
	}
	taskDoc := s.artifactImageResolver(map[int64]bool{f.ID: true}, taskID, 0)
	if _, _, ok := taskDoc(taskLevel.ID); !ok {
		t.Fatal("task-level artifact should embed in task report")
	}
	t.Setenv("GHOUL_TASK_ARTIFACTS", "off")
	if _, _, ok := taskDoc(taskLevel.ID); ok {
		t.Fatal("disabled gate still embedded task artifact")
	}
}
