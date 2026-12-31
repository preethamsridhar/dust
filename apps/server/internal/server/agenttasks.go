package server

// Scheduled agent tasks: an instruction the in-app agent carries out on a schedule (every hour, day,
// weekday or week), with no one watching. Steps that would wait for a yes (deleting or merging,
// spending, reaching outside Dust) run only if the task allows them; otherwise they are refused and
// the run goes on. Each run is logged, step by step, and the last 20 are kept. Tasks run with access
// to every table, so only admins manage them.

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

const (
	// taskMaxSteps is how many times a run may ask the model: more than a chat, since no one can say
	// "go on".
	taskMaxSteps = 30
	// taskTimeout is the longest a run takes.
	taskTimeout = 15 * time.Minute
)

// AgentTasks runs scheduled agent tasks: every minute it starts the ones that are due.
type AgentTasks struct {
	Store    *store.Store
	Settings *Settings
	// Now is the clock (tests set it).
	Now func() time.Time

	agent    *agent
	mu       sync.Mutex
	running  map[string]bool
	wg       sync.WaitGroup
	stopOnce sync.Once
	stop     chan struct{}
	// base is cancelled on Stop, ending the runs going then; stopped refuses new ones.
	base    context.Context
	cancel  context.CancelFunc
	stopped bool
}

// baseCtx is the context every run hangs off, cancelled when Dust stops.
func (t *AgentTasks) baseCtx() context.Context {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.base == nil {
		t.base, t.cancel = context.WithCancel(context.Background())
	}
	return t.base
}

// isStopped is whether Stop was called: no new runs start.
func (t *AgentTasks) isStopped() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopped
}

func (t *AgentTasks) now() time.Time {
	if t.Now != nil {
		return t.Now().In(time.Local)
	}
	return time.Now()
}

// Start checks for due tasks every minute.
func (t *AgentTasks) Start() {
	t.stop = make(chan struct{})
	go func() {
		tk := time.NewTicker(time.Minute)
		defer tk.Stop()
		for {
			select {
			case <-t.stop:
				return
			case <-tk.C:
				t.Tick()
			}
		}
	}()
}

// Stop stops checking, starts no more runs and stops the ones going (Wait waits for them to end).
func (t *AgentTasks) Stop() {
	t.baseCtx()
	t.stopOnce.Do(func() {
		if t.stop != nil {
			close(t.stop)
		}
		t.mu.Lock()
		t.stopped = true
		t.cancel()
		t.mu.Unlock()
	})
}

// Wait waits for the runs going now.
func (t *AgentTasks) Wait() { t.wg.Wait() }

// Tick starts every due task once, and moves its next run on (a run still going skips the slot).
func (t *AgentTasks) Tick() {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("scheduled task check failed: %v", p)
		}
	}()
	if t.isStopped() {
		return
	}
	now := t.now()
	due, err := t.Store.DueAgentTasks(now.UnixMilli())
	if err != nil {
		log.Printf("scheduled tasks: %v", err)
		return
	}
	for _, task := range due {
		sched, err := ParseTaskSchedule([]byte(task.Schedule))
		if err != nil {
			continue
		}
		if ok, err := t.Store.ClaimAgentTask(task.ID, task.NextRunAt, sched.Next(now).UnixMilli()); err != nil || !ok {
			continue
		}
		t.start(task)
	}
}

// start runs a task in the background, unless it is running already.
func (t *AgentTasks) start(task store.AgentTask) bool {
	if !t.claim(task.ID) {
		return false
	}
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		defer t.release(task.ID)
		t.run(task)
	}()
	return true
}

func (t *AgentTasks) claim(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return false
	}
	if t.running == nil {
		t.running = map[string]bool{}
	}
	if t.running[id] {
		return false
	}
	t.running[id] = true
	return true
}

func (t *AgentTasks) release(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.running, id)
}

func (t *AgentTasks) isRunning(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running[id]
}

// run carries a task out once and logs how it went.
func (t *AgentTasks) run(task store.AgentTask) store.AgentTaskRun {
	started := t.now()
	r := store.AgentTaskRun{TaskID: task.ID, StartedAt: started.UnixMilli(), Status: "done"}
	var steps []map[string]any
	var mu sync.Mutex
	emit := func(ev map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		switch ev["type"] {
		case "tool":
			if ev["status"] == "running" {
				return // the finished step is enough
			}
			delete(ev, "id")
		case "error":
			r.Status = "error"
			r.Summary = ev["error"].(string)
		case "text":
			r.Summary = ev["text"].(string)
		}
		steps = append(steps, ev)
	}
	func() {
		// A run goes on with no one watching, often in the background: a bug in it must not take the
		// server down. It is logged, and the run ends as an error.
		defer func() {
			if p := recover(); p != nil {
				log.Printf("scheduled task %s panicked: %v\n%s", task.ID, p, debug.Stack())
				emit(map[string]any{"type": "error", "error": "This run hit a bug and stopped. It has been logged."})
			}
		}()
		if t.agent == nil {
			emit(map[string]any{"type": "error", "error": "the agent isn't set up"})
			return
		}
		key := t.Settings.AnthropicKey()
		if key == "" {
			emit(map[string]any{"type": "error", "error": NoKeyMessage})
			return
		}
		model, err := t.agent.model(key)
		if err != nil {
			emit(map[string]any{"type": "error", "error": err.Error()})
			return
		}
		var allowed []string
		_ = json.Unmarshal([]byte(task.Allowed), &allowed)
		u := &unattendedRun{allowed: map[string]bool{}, maxSteps: taskMaxSteps}
		for _, a := range allowed {
			u.allowed[a] = true
		}
		base := t.baseCtx()
		ctx, cancel := context.WithTimeout(base, taskTimeout)
		defer cancel()
		c := &agentChat{id: "task_run", unattended: u}
		t.agent.turn(ctx, c, model, task.Instruction, "", emit)
		switch {
		case base.Err() != nil:
			emit(map[string]any{"type": "error", "error": "Stopped: Dust was shut down."})
		case ctx.Err() != nil:
			emit(map[string]any{"type": "error", "error": "Stopped after 15 minutes."})
		}
	}()
	r.FinishedAt = t.now().UnixMilli()
	if steps == nil {
		steps = []map[string]any{}
	}
	raw, _ := json.Marshal(steps)
	r.Log = string(raw)
	id, err := t.Store.LogAgentTaskRun(r)
	if err != nil {
		log.Printf("scheduled task %s: logging its run: %v", task.ID, err)
	}
	r.ID = id
	return r
}

// ---------------------------------------------------------------- HTTP

// taskInput reads {name, instruction, schedule, allowed, enabled} and checks it.
func (a *app) taskInput(r *http.Request) (store.AgentTask, TaskSchedule, error) {
	var in struct {
		Name        string          `json:"name"`
		Instruction string          `json:"instruction"`
		Schedule    json.RawMessage `json:"schedule"`
		Allowed     []string        `json:"allowed"`
		Enabled     *bool           `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20)).Decode(&in); err != nil {
		return store.AgentTask{}, TaskSchedule{}, errNotJSON
	}
	in.Name, in.Instruction = strings.TrimSpace(in.Name), strings.TrimSpace(in.Instruction)
	switch {
	case in.Name == "":
		return store.AgentTask{}, TaskSchedule{}, httpErr(400, "name the task")
	case len([]rune(in.Name)) > 100:
		return store.AgentTask{}, TaskSchedule{}, httpErr(400, "the name is too long: at most 100 characters")
	case in.Instruction == "":
		return store.AgentTask{}, TaskSchedule{}, httpErr(400, "say what the task should do")
	case len(in.Instruction) > 20_000:
		return store.AgentTask{}, TaskSchedule{}, httpErr(400, "the instruction is too long: at most 20,000 characters")
	}
	sched, err := ParseTaskSchedule(in.Schedule)
	if err != nil {
		return store.AgentTask{}, TaskSchedule{}, httpErr(400, "%s", err.Error())
	}
	allowed := []string{}
	for _, n := range in.Allowed {
		d := a.agent.byName[n]
		switch {
		case d == nil:
			return store.AgentTask{}, TaskSchedule{}, httpErr(400, "there's no step named %s", n)
		case !needsApproval(d):
			return store.AgentTask{}, TaskSchedule{}, httpErr(400, "%s never needs a yes: a task can always take it", n)
		}
		allowed = append(allowed, n)
	}
	rawSched, _ := json.Marshal(sched)
	rawAllowed, _ := json.Marshal(allowed)
	task := store.AgentTask{Name: in.Name, Instruction: in.Instruction, Schedule: string(rawSched), Allowed: string(rawAllowed), Enabled: in.Enabled == nil || *in.Enabled}
	return task, sched, nil
}

// taskJSON is a task for the API: its schedule in words, whether it is running, and its last run.
func (a *app) taskJSON(task store.AgentTask) map[string]any {
	var sched TaskSchedule
	_ = json.Unmarshal([]byte(task.Schedule), &sched)
	var allowed []string
	_ = json.Unmarshal([]byte(task.Allowed), &allowed)
	out := map[string]any{"id": task.ID, "name": task.Name, "instruction": task.Instruction, "schedule": sched, "every": sched.Describe(),
		"allowed": allowed, "enabled": task.Enabled, "createdAt": task.CreatedAt, "nextRunAt": task.NextRunAt, "lastRunAt": task.LastRunAt,
		"running": a.AgentTasks.isRunning(task.ID), "lastRun": nil}
	if runs, err := a.Store.AgentTaskRuns(task.ID); err == nil && len(runs) > 0 {
		out["lastRun"] = runs[0]
	}
	return out
}

func (a *app) agentTask(id string) (*store.AgentTask, error) {
	task, err := a.Store.GetAgentTask(id)
	if err != nil {
		return nil, err
	}
	if task == nil {
		return nil, httpErr(404, "no such task")
	}
	return task, nil
}

func (a *app) mountAgentTasks(api func(pattern string, h Handler)) {
	api("GET /agent-tasks", func(w http.ResponseWriter, r *http.Request) error {
		tasks, err := a.Store.ListAgentTasks()
		if err != nil {
			return err
		}
		list := make([]map[string]any, 0, len(tasks))
		for _, t := range tasks {
			list = append(list, a.taskJSON(t))
		}
		tools := []map[string]string{}
		for _, d := range a.agent.tools {
			if needsApproval(d) {
				tools = append(tools, map[string]string{"name": d.Name, "title": d.Title})
			}
		}
		zone, _ := a.AgentTasks.now().Zone()
		return WriteJSON(w, 200, map[string]any{"tasks": list, "approvalTools": tools, "timeZone": zone})
	})
	api("POST /agent-tasks", func(w http.ResponseWriter, r *http.Request) error {
		task, sched, err := a.taskInput(r)
		if err != nil {
			return err
		}
		task.ID = store.NewID("task")
		task.CreatedAt = a.AgentTasks.now().UTC().Format("2006-01-02T15:04:05.000Z")
		if task.Enabled {
			task.NextRunAt = sched.Next(a.AgentTasks.now()).UnixMilli()
		}
		if err := a.Store.SaveAgentTask(task); err != nil {
			return err
		}
		return WriteJSON(w, 201, a.taskJSON(task))
	})
	api("PUT /agent-tasks/{id}", func(w http.ResponseWriter, r *http.Request) error {
		old, err := a.agentTask(r.PathValue("id"))
		if err != nil {
			return err
		}
		task, sched, err := a.taskInput(r)
		if err != nil {
			return err
		}
		task.ID, task.CreatedAt, task.LastRunAt = old.ID, old.CreatedAt, old.LastRunAt
		if task.Enabled {
			task.NextRunAt = sched.Next(a.AgentTasks.now()).UnixMilli()
		}
		if err := a.Store.SaveAgentTask(task); err != nil {
			return err
		}
		return WriteJSON(w, 200, a.taskJSON(task))
	})
	api("DELETE /agent-tasks/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := a.agentTask(r.PathValue("id")); err != nil {
			return err
		}
		if err := a.Store.DeleteAgentTask(r.PathValue("id")); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
	api("GET /agent-tasks/{id}/runs", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := a.agentTask(r.PathValue("id")); err != nil {
			return err
		}
		runs, err := a.Store.AgentTaskRuns(r.PathValue("id"))
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, map[string]any{"runs": runs})
	})
	// Run now, outside the schedule (which stays as it was). With wait, the answer is the run.
	api("POST /agent-tasks/{id}/run", func(w http.ResponseWriter, r *http.Request) error {
		task, err := a.agentTask(r.PathValue("id"))
		if err != nil {
			return err
		}
		if a.AgentTasks.isStopped() {
			return errTasksStopped
		}
		body, _ := ReadJSON(r, true)
		if wait, _ := body["wait"].(bool); wait {
			if !a.AgentTasks.claim(task.ID) {
				return errTaskRunning
			}
			defer a.AgentTasks.release(task.ID)
			return WriteJSON(w, 200, a.AgentTasks.run(*task))
		}
		if !a.AgentTasks.start(*task) {
			return errTaskRunning
		}
		return WriteJSON(w, 202, map[string]any{"running": true})
	})
}

var errTaskRunning = &HTTPError{409, "this task is running already"}

var errTasksStopped = &HTTPError{503, "Dust is shutting down: run it again once it is back"}
