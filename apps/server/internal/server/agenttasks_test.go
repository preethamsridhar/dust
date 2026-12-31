package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func newTask(t *testing.T, e *appEnv, body map[string]any) map[string]any {
	t.Helper()
	res := e.call("POST", "/agent-tasks", body)
	if res.status != 201 {
		t.Fatal(res.status, res.text)
	}
	return res.json.(map[string]any)
}

func TestAgentTasks(t *testing.T) {
	t.Run("a task is saved with its next run, and a bad one says what to fix", func(t *testing.T) {
		e := agentEnv(t) // the clock is Tuesday 2026-12-29 09:00 UTC
		start := time.Now()
		task := newTask(t, e, map[string]any{"name": "Morning triage", "instruction": "List my tables and say which grew.",
			"schedule": map[string]any{"every": "weekday", "at": "08:30"}, "allowed": []string{}})
		testutil.Within(t, "creating a task", time.Since(start), testutil.ColdCall)
		next := TaskSchedule{Every: "weekday", At: "08:30"}.Next(e.now.In(time.Local)).UnixMilli()
		expectMatch(t, "task", task, map[string]any{"name": "Morning triage", "enabled": true, "every": "Every weekday at 08:30", "nextRunAt": float64(next)})

		list := e.call("GET", "/agent-tasks", nil)
		expectMatch(t, "list", list.json, map[string]any{"tasks": []any{map[string]any{"name": "Morning triage", "running": false}}})
		// The steps a task may be allowed to take on its own: those that would wait for a yes.
		tools := path(list.json, "approvalTools").([]any)
		names := map[string]bool{}
		for _, x := range tools {
			names[x.(map[string]any)["name"].(string)] = true
		}
		if !names["merge_duplicates"] || !names["run_column"] || names["list_tables"] {
			t.Fatal(tools)
		}

		for _, c := range []struct {
			body map[string]any
			want string
		}{
			{map[string]any{"name": "", "instruction": "x", "schedule": map[string]any{"every": "day", "at": "09:00"}}, "name the task"},
			{map[string]any{"name": "x", "instruction": " ", "schedule": map[string]any{"every": "day", "at": "09:00"}}, "say what the task should do"},
			{map[string]any{"name": "x", "instruction": "x", "schedule": map[string]any{"every": "daily", "at": "09:00"}}, "every is hour, day, weekday or week"},
			{map[string]any{"name": "x", "instruction": "x", "schedule": map[string]any{"every": "day", "at": "09:00"}, "allowed": []string{"list_tables"}}, "list_tables never needs a yes"},
			{map[string]any{"name": "x", "instruction": "x", "schedule": map[string]any{"every": "day", "at": "09:00"}, "allowed": []string{"rm_rf"}}, "there's no step named rm_rf"},
		} {
			if res := e.call("POST", "/agent-tasks", c.body); res.status != 400 || !strings.Contains(res.text, c.want) {
				t.Errorf("%v: %d %s", c.body, res.status, res.text)
			}
		}

		id := task["id"].(string)
		upd := e.call("PUT", "/agent-tasks/"+id, map[string]any{"name": "Triage", "instruction": "x", "schedule": map[string]any{"every": "hour", "at": "00:15"}, "enabled": false})
		expectMatch(t, "paused", upd.json, map[string]any{"name": "Triage", "enabled": false, "nextRunAt": float64(0), "every": "Every hour at :15"})
		if res := e.call("DELETE", "/agent-tasks/"+id, nil); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
		if res := e.call("GET", "/agent-tasks/"+id+"/runs", nil); res.status != 404 {
			t.Fatal(res.status)
		}
	})

	t.Run("only admins manage tasks: they run with access to every table", func(t *testing.T) {
		for _, role := range []string{"editor", "viewer"} {
			if allowed(role, "GET", "/api/agent-tasks") == nil || allowed(role, "POST", "/api/agent-tasks/x/run") == nil {
				t.Fatal(role)
			}
		}
	})

	t.Run("shutting down stops a run in progress, quickly, and logs it as stopped", func(t *testing.T) {
		e := agentEnv(t)
		started := make(chan struct{})
		e.agentModel = blockingModel{started}
		task := newTask(t, e, map[string]any{"name": "Long", "instruction": "Take your time.", "schedule": map[string]any{"every": "day", "at": "09:00"}})
		id := task["id"].(string)
		if bg := e.call("POST", "/agent-tasks/"+id+"/run", map[string]any{}); bg.status != 202 {
			t.Fatal(bg.status, bg.text)
		}
		<-started
		start := time.Now()
		e.tasks.Stop()
		e.tasks.Wait()
		testutil.Within(t, "stopping a running task", time.Since(start), testutil.ColdCall)
		runs := e.call("GET", "/agent-tasks/"+id+"/runs", nil)
		if !strings.Contains(runs.text, `"summary":"Stopped: Dust was shut down."`) {
			t.Fatal(runs.text)
		}
		// Stopped means stopped: no new run starts.
		if again := e.call("POST", "/agent-tasks/"+id+"/run", map[string]any{}); again.status != 503 {
			t.Fatal(again.status, again.text)
		}
	})

	t.Run("a run that panics is logged as an error, and the server carries on", func(t *testing.T) {
		e := agentEnv(t)
		boom := func(AgentRequest) AgentMessage { panic("a bug in a tool") }
		e.agentModel = &scripted{steps: []func(AgentRequest) AgentMessage{boom, boom}}
		task := newTask(t, e, map[string]any{"name": "Boom", "instruction": "Do it.", "schedule": map[string]any{"every": "day", "at": "09:00"}})
		id := task["id"].(string)
		start := time.Now()
		res := e.call("POST", "/agent-tasks/"+id+"/run", map[string]any{"wait": true})
		testutil.Within(t, "a run that panics at once", time.Since(start), testutil.ColdCall)
		expectMatch(t, "waited", res.json, map[string]any{"status": "error", "summary": "This run hit a bug and stopped. It has been logged."})
		// In the background, where a panic would take the whole server down.
		if bg := e.call("POST", "/agent-tasks/"+id+"/run", map[string]any{}); bg.status != 202 {
			t.Fatal(bg.status, bg.text)
		}
		e.tasks.Wait()
		runs := e.call("GET", "/agent-tasks/"+id+"/runs", nil)
		if !strings.Contains(runs.text, `"status":"error"`) || strings.Count(runs.text, `"summary":"This run hit a bug`) != 2 {
			t.Fatal(runs.text)
		}
	})

	t.Run("run now: the agent works with no one watching, and the run is logged", func(t *testing.T) {
		e := agentEnv(t)
		e.importTable()
		m := &scripted{steps: []func(AgentRequest) AgentMessage{call("list_tables", `{}`), say("You have one table, Leads, with 3 rows.")}}
		e.agentModel = m
		task := newTask(t, e, map[string]any{"name": "Count", "instruction": "How many tables do I have?", "schedule": map[string]any{"every": "day", "at": "09:00"}})
		start := time.Now()
		res := e.call("POST", "/agent-tasks/"+task["id"].(string)+"/run", map[string]any{"wait": true})
		testutil.Within(t, "a task run with one tool call (fake model)", time.Since(start), testutil.ColdCall)
		expectMatch(t, "run", res.json, map[string]any{"status": "done", "summary": "You have one table, Leads, with 3 rows."})
		var log []map[string]any
		_ = json.Unmarshal([]byte(res.json.(map[string]any)["log"].(string)), &log)
		expectMatch(t, "log", log, []any{
			map[string]any{"type": "tool", "name": "list_tables", "status": "done"},
			map[string]any{"type": "text", "text": "You have one table, Leads, with 3 rows."},
		})
		req := m.reqs[0]
		if !strings.Contains(req.System, "scheduled task") || req.Messages[0].Text != "How many tables do I have?" {
			t.Fatal(req.System, req.Messages[0].Text)
		}
		// It ran outside its schedule: the next scheduled run stays where it was.
		got := e.call("GET", "/agent-tasks", nil)
		expectMatch(t, "after", got.json, map[string]any{"tasks": []any{map[string]any{"nextRunAt": task["nextRunAt"], "lastRun": map[string]any{"status": "done"}}}})
	})

	t.Run("a step that would wait for a yes is refused unless the task allows it, and the run goes on", func(t *testing.T) {
		e := agentEnv(t)
		leads := e.importTable()
		merge := `{"table":"` + leads.id + `","columns":["Email"]}`
		var refused string
		m := &scripted{steps: []func(AgentRequest) AgentMessage{
			call("merge_duplicates", merge),
			func(req AgentRequest) AgentMessage {
				r := req.Messages[len(req.Messages)-1].Results[0]
				if r.IsError {
					refused = r.Content
				}
				return AgentMessage{Role: "assistant", Text: "I couldn't merge: the task isn't allowed to."}
			},
		}}
		e.agentModel = m
		task := newTask(t, e, map[string]any{"name": "Dedupe", "instruction": "Merge duplicate emails in Leads.", "schedule": map[string]any{"every": "day", "at": "09:00"}})
		res := e.call("POST", "/agent-tasks/"+task["id"].(string)+"/run", map[string]any{"wait": true})
		if !strings.Contains(refused, "This scheduled task isn't allowed to merge duplicate rows") || !strings.Contains(res.json.(map[string]any)["log"].(string), `"status":"refused"`) {
			t.Fatal(refused, res.text)
		}
		expectMatch(t, "run", res.json, map[string]any{"status": "done"})

		// Allowed, it runs.
		var ran bool
		m.steps = append(m.steps, call("merge_duplicates", merge), func(req AgentRequest) AgentMessage {
			r := req.Messages[len(req.Messages)-1].Results[0]
			ran = !strings.Contains(r.Content, "isn't allowed")
			return AgentMessage{Role: "assistant", Text: "Merged."}
		})
		id := task["id"].(string)
		e.call("PUT", "/agent-tasks/"+id, map[string]any{"name": "Dedupe", "instruction": "Merge duplicate emails in Leads.", "schedule": map[string]any{"every": "day", "at": "09:00"}, "enabled": true, "allowed": []string{"merge_duplicates"}})
		e.call("POST", "/agent-tasks/"+id+"/run", map[string]any{"wait": true})
		if !ran {
			t.Fatal("the allowed step was refused")
		}
	})

	t.Run("due tasks run once each, and the next run moves on", func(t *testing.T) {
		e := agentEnv(t)
		m := &scripted{steps: []func(AgentRequest) AgentMessage{say("Nothing new today.")}}
		e.agentModel = m
		task := newTask(t, e, map[string]any{"name": "Daily", "instruction": "Anything new?", "schedule": map[string]any{"every": "day", "at": "10:00"}})
		e.tasks.Tick()
		e.tasks.Wait()
		if len(m.reqs) != 0 {
			t.Fatal("ran before it was due")
		}
		e.now = time.UnixMilli(int64(task["nextRunAt"].(float64))).Add(30 * time.Second)
		start := time.Now()
		e.tasks.Tick()
		e.tasks.Tick() // a second check in the same minute doesn't start it again
		e.tasks.Wait()
		testutil.Within(t, "a scheduled run (fake model)", time.Since(start), testutil.ColdCall)
		if len(m.reqs) != 1 {
			t.Fatal(len(m.reqs))
		}
		got := e.call("GET", "/agent-tasks", nil)
		want := time.UnixMilli(int64(task["nextRunAt"].(float64))).Add(24 * time.Hour).UnixMilli()
		expectMatch(t, "after", got.json, map[string]any{"tasks": []any{map[string]any{"nextRunAt": float64(want), "lastRun": map[string]any{"status": "done", "summary": "Nothing new today."}}}})
	})

	t.Run("without an Anthropic key the run fails and says why", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		task := newTask(t, e, map[string]any{"name": "Daily", "instruction": "Anything new?", "schedule": map[string]any{"every": "day", "at": "10:00"}})
		res := e.call("POST", "/agent-tasks/"+task["id"].(string)+"/run", map[string]any{"wait": true})
		expectMatch(t, "run", res.json, map[string]any{"status": "error"})
		if !strings.Contains(res.json.(map[string]any)["summary"].(string), "Anthropic") {
			t.Fatal(res.text)
		}
	})
}

// blockingModel works until it is told to stop, and says when it has started.
type blockingModel struct{ started chan struct{} }

func (b blockingModel) Step(ctx context.Context, _ AgentRequest) (AgentMessage, error) {
	close(b.started)
	<-ctx.Done()
	return AgentMessage{}, ctx.Err()
}
