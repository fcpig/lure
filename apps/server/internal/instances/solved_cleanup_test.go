package instances

import (
	"context"
	"errors"
	"testing"
	"time"

	"lure.local/server/internal/arena"
	"lure.local/server/internal/model"
	"lure.local/server/internal/submission"
)

func TestSolvedSubmissionDoesNotWaitForProviderCleanup(t *testing.T) {
	for _, mode := range []string{"training", "practice", "teacher_test"} {
		t.Run(mode, func(t *testing.T) {
			e := setup(t, model.ChallengeTypeDynamicContainer)
			actor := e.student
			if mode == "teacher_test" {
				actor = e.teacher
			}
			var view View
			var err error
			if mode == "training" {
				view, err = e.service.Create(context.Background(), actor, e.tcID)
			} else if mode == "teacher_test" {
				view, err = e.service.CreateTestInstance(context.Background(), actor, e.revision.ChallengeID, e.revision.ID)
			} else {
				view, err = e.service.CreatePracticeInstance(context.Background(), actor, e.revision.ChallengeID, e.revision.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			flag := e.provider.created[0].Environment["LURE_FLAG"]
			judge := submission.NewService(e.store.ORM)
			judge.SetInstanceDestroyer(e.service)
			requestCtx, cancelRequest := context.WithCancel(context.Background())
			defer cancelRequest()
			submit := func(answer string) (submission.Result, error) {
				if mode == "training" {
					return judge.Submit(requestCtx, actor, e.tcID, answer)
				}
				return judge.PracticeInstance(requestCtx, actor, view.ID, answer)
			}
			wrong, err := submit("flag{wrong}")
			if err != nil || wrong.Result != model.SubmissionWrong {
				t.Fatalf("wrong answer: %#v, %v", wrong, err)
			}
			assertCleanupState(t, e, view.ID, model.InstanceRunning)

			// Wait for the initial sweep, then require the solve's wakeup to
			// trigger cleanup rather than waiting for the three-minute ticker.
			inspected := make(chan struct{}, 1)
			started, release := make(chan struct{}), make(chan struct{})
			e.provider.inspect = func(ref string) (arena.InstanceHandle, error) {
				select {
				case inspected <- struct{}{}:
				default:
				}
				return arena.InstanceHandle{Status: "running"}, nil
			}
			e.provider.onDelete = func(string) { close(started); <-release }
			workerCtx, stopWorker := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { defer close(done); _ = NewReconciler(e.service).Run(workerCtx) }()
			t.Cleanup(func() {
				stopWorker()
				close(release)
				<-done
				assertCleanupState(t, e, view.ID, model.InstanceDestroyed)
				if len(e.provider.deleted) != 1 {
					t.Errorf("delete calls = %d, want 1", len(e.provider.deleted))
				}
			})
			select {
			case <-inspected:
			case <-time.After(3 * time.Second):
				t.Fatal("initial sweep did not finish")
			}

			type answer struct {
				result submission.Result
				err    error
			}
			returned := make(chan answer, 1)
			go func() { result, err := submit(flag); returned <- answer{result, err} }()
			select {
			case got := <-returned:
				if got.err != nil || got.result.Result != model.SubmissionCorrect || !got.result.ChallengeSolved {
					t.Fatalf("correct answer: %#v, %v", got.result, got.err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("judgement waited for container cleanup")
			}
			cancelRequest()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("cleanup was not woken after solve")
			}
			assertCleanupState(t, e, view.ID, model.InstanceDeleting)
			if _, err := e.service.Proxy(context.Background(), actor, view.ID, arena.HTTPRequest{Method: "GET", Path: "/"}); err == nil {
				t.Fatal("solved environment is still accessible while queued")
			}
			// A late pagehide/manual stop must not mark the queued job done.
			if err := e.service.Destroy(context.Background(), actor, view.ID); err != nil {
				t.Fatal(err)
			}
			assertCleanupState(t, e, view.ID, model.InstanceDeleting)
		})
	}
}

func TestSolvedCleanupSurvivesRestartAndRetriesProviderFailure(t *testing.T) {
	for _, standalone := range []bool{false, true} {
		name := "training"
		if standalone {
			name = "practice"
		}
		t.Run(name, func(t *testing.T) {
			e := setup(t, model.ChallengeTypeDynamicContainer)
			var view View
			var err error
			if standalone {
				view, err = e.service.CreatePracticeInstance(context.Background(), e.student, e.revision.ChallengeID, e.revision.ID)
			} else {
				view, err = e.service.Create(context.Background(), e.student, e.tcID)
			}
			if err != nil {
				t.Fatal(err)
			}
			var row model.ArenaInstance
			if err := e.store.ORM.First(&row, "id = ?", view.ID).Error; err != nil {
				t.Fatal(err)
			}
			queue := func() error {
				if standalone {
					return e.service.DestroyForInstance(context.Background(), view.ID)
				}
				return e.service.DestroyForProgress(context.Background(), *row.ProgressID)
			}
			if err := queue(); err != nil {
				t.Fatal(err)
			}
			if err := queue(); err != nil {
				t.Fatal(err)
			}
			assertCleanupState(t, e, view.ID, model.InstanceDeleting)
			if len(e.provider.deleted) != 0 {
				t.Fatal("queue called provider synchronously")
			}
			// The new service has no in-memory wakeup from the old process.
			restarted := NewReconciler(NewService(e.store.ORM, e.provider))
			e.provider.deleteErr = errors.New("temporary provider outage")
			if err := restarted.Sweep(context.Background()); err != nil {
				t.Fatal(err)
			}
			assertCleanupState(t, e, view.ID, model.InstanceCleanupFailed)
			e.provider.deleteErr = nil
			if err := restarted.Sweep(context.Background()); err != nil {
				t.Fatal(err)
			}
			assertCleanupState(t, e, view.ID, model.InstanceDestroyed)
			if len(e.provider.deleted) != 2 {
				t.Fatalf("delete calls = %d, want one failure and one retry", len(e.provider.deleted))
			}
		})
	}
}

func assertCleanupState(t *testing.T, e env, id, status string) {
	t.Helper()
	var instance model.ArenaInstance
	if err := e.store.ORM.First(&instance, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if instance.Status != status {
		t.Fatalf("status = %q, want %q", instance.Status, status)
	}
}
