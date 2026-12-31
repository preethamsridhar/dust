package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestAgentTasks(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "dust.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	a := AgentTask{ID: "task_1", Name: "Morning triage", Instruction: "Qualify the new rows in Inbound.", Schedule: `{"every":"weekday","at":"09:00"}`,
		Allowed: `["run_column"]`, Enabled: true, CreatedAt: "2026-12-31T09:00:00.000Z", NextRunAt: 1000}
	b := AgentTask{ID: "task_2", Name: "Paused", Instruction: "x", Schedule: `{"every":"day","at":"08:00"}`, Allowed: `[]`, Enabled: false, CreatedAt: "2026-12-31T10:00:00.000Z", NextRunAt: 500}

	t.Run("saved, listed oldest first, and only enabled due tasks are due", func(t *testing.T) {
		start := time.Now()
		for _, x := range []AgentTask{a, b} {
			if err := s.SaveAgentTask(x); err != nil {
				t.Fatal(err)
			}
		}
		got, _ := s.ListAgentTasks()
		testutil.Within(t, "saving and listing tasks", time.Since(start), testutil.ColdCall)
		if len(got) != 2 || got[0] != a || got[1] != b {
			t.Fatalf("%+v", got)
		}
		due, _ := s.DueAgentTasks(999)
		if len(due) != 0 {
			t.Fatalf("not due yet: %+v", due)
		}
		due, _ = s.DueAgentTasks(1000)
		if len(due) != 1 || due[0].ID != "task_1" {
			t.Fatalf("%+v", due)
		}
		if g, _ := s.GetAgentTask("task_1"); g == nil || *g != a {
			t.Fatal(g)
		}
		if g, _ := s.GetAgentTask("nope"); g != nil {
			t.Fatal(g)
		}
	})

	t.Run("a claimed run moves the next run on, so two ticks never start it twice", func(t *testing.T) {
		ok, _ := s.ClaimAgentTask("task_1", 1000, 5000)
		again, _ := s.ClaimAgentTask("task_1", 1000, 5000)
		if !ok || again {
			t.Fatal(ok, again)
		}
		g, _ := s.GetAgentTask("task_1")
		if g.NextRunAt != 5000 {
			t.Fatal(g.NextRunAt)
		}
	})

	t.Run("keeps the newest 20 runs per task, newest first", func(t *testing.T) {
		start := time.Now()
		for i := 1; i <= 23; i++ {
			if _, err := s.LogAgentTaskRun(AgentTaskRun{TaskID: "task_1", StartedAt: int64(i), FinishedAt: int64(i + 1), Status: "done", Summary: fmt.Sprint("run ", i), Log: "[]"}); err != nil {
				t.Fatal(err)
			}
		}
		runs, _ := s.AgentTaskRuns("task_1")
		testutil.Within(t, "logging 23 runs", time.Since(start), testutil.ColdCall)
		if len(runs) != 20 || runs[0].Summary != "run 23" || runs[19].Summary != "run 4" {
			t.Fatalf("%d %+v", len(runs), runs[0])
		}
		if g, _ := s.GetAgentTask("task_1"); g.LastRunAt != 24 {
			t.Fatal("last run time", g.LastRunAt)
		}
	})

	t.Run("deleting a task deletes its runs", func(t *testing.T) {
		if err := s.DeleteAgentTask("task_1"); err != nil {
			t.Fatal(err)
		}
		runs, _ := s.AgentTaskRuns("task_1")
		got, _ := s.ListAgentTasks()
		if len(runs) != 0 || len(got) != 1 {
			t.Fatal(len(runs), len(got))
		}
	})
}
