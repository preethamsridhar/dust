package store

import "database/sql"

// AgentTask is an instruction the in-app agent carries out on a schedule, with no one watching.
// Schedule and Allowed are JSON the server reads (when it repeats, and the steps that would
// otherwise wait for a yes that it may take). Times are Unix milliseconds; 0 is never.
type AgentTask struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Instruction string `json:"instruction"`
	Schedule    string `json:"schedule"`
	Allowed     string `json:"allowed"`
	Enabled     bool   `json:"enabled"`
	CreatedAt   string `json:"createdAt"`
	NextRunAt   int64  `json:"nextRunAt"`
	LastRunAt   int64  `json:"lastRunAt"`
}

// AgentTaskRun is one run of a task: how it ended, the agent's last words, and its steps (JSON).
type AgentTaskRun struct {
	ID         int64  `json:"id"`
	TaskID     string `json:"taskId"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt"`
	Status     string `json:"status"`
	Summary    string `json:"summary"`
	Log        string `json:"log"`
}

// agentTaskRunsKept is how many runs a task keeps.
const agentTaskRunsKept = 20

const agentTaskFields = "id, name, instruction, schedule, allowed, enabled, created_at, next_run_at, last_run_at"

func scanAgentTasks(rows *sql.Rows, err error) ([]AgentTask, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentTask{}
	for rows.Next() {
		var a AgentTask
		var on int
		if err := rows.Scan(&a.ID, &a.Name, &a.Instruction, &a.Schedule, &a.Allowed, &on, &a.CreatedAt, &a.NextRunAt, &a.LastRunAt); err != nil {
			return nil, err
		}
		a.Enabled = on == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveAgentTask adds a task or replaces it, keeping its runs and when it last ran.
func (s *Store) SaveAgentTask(a AgentTask) error {
	on := 0
	if a.Enabled {
		on = 1
	}
	_, err := s.exec("INSERT INTO agent_tasks ("+agentTaskFields+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) "+
		"ON CONFLICT(id) DO UPDATE SET name = excluded.name, instruction = excluded.instruction, schedule = excluded.schedule, "+
		"allowed = excluded.allowed, enabled = excluded.enabled, next_run_at = excluded.next_run_at",
		a.ID, a.Name, a.Instruction, a.Schedule, a.Allowed, on, a.CreatedAt, a.NextRunAt, a.LastRunAt)
	return err
}

// ListAgentTasks lists every task, oldest first.
func (s *Store) ListAgentTasks() ([]AgentTask, error) {
	return scanAgentTasks(s.q.QueryContext(bg, "SELECT "+agentTaskFields+" FROM agent_tasks ORDER BY created_at, id"))
}

// DueAgentTasks lists the enabled tasks whose next run is at or before now.
func (s *Store) DueAgentTasks(now int64) ([]AgentTask, error) {
	return scanAgentTasks(s.q.QueryContext(bg, "SELECT "+agentTaskFields+" FROM agent_tasks WHERE enabled = 1 AND next_run_at > 0 AND next_run_at <= ? ORDER BY next_run_at, id", now))
}

// GetAgentTask is one task, or nil.
func (s *Store) GetAgentTask(id string) (*AgentTask, error) {
	l, err := scanAgentTasks(s.q.QueryContext(bg, "SELECT "+agentTaskFields+" FROM agent_tasks WHERE id = ?", id))
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return &l[0], nil
}

// ClaimAgentTask moves a due task's next run from due to next, and says whether this call did:
// of two checks racing to start the same run, only one gets it.
func (s *Store) ClaimAgentTask(id string, due, next int64) (bool, error) {
	r, err := s.exec("UPDATE agent_tasks SET next_run_at = ? WHERE id = ? AND next_run_at = ?", next, id, due)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n == 1, nil
}

// DeleteAgentTask removes a task and its runs.
func (s *Store) DeleteAgentTask(id string) error {
	_, err := s.exec("DELETE FROM agent_tasks WHERE id = ?", id)
	return err
}

// LogAgentTaskRun records a run, keeping the newest 20 per task, and notes when the task last ran.
func (s *Store) LogAgentTaskRun(r AgentTaskRun) (int64, error) {
	var id int64
	err := s.Tx(func(tx *Store) error {
		res, err := tx.exec("INSERT INTO agent_task_runs (task_id, started_at, finished_at, status, summary, log) VALUES (?, ?, ?, ?, ?, ?)",
			r.TaskID, r.StartedAt, r.FinishedAt, r.Status, r.Summary, r.Log)
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if _, err := tx.exec("DELETE FROM agent_task_runs WHERE task_id = ? AND id NOT IN (SELECT id FROM agent_task_runs WHERE task_id = ? ORDER BY id DESC LIMIT ?)",
			r.TaskID, r.TaskID, agentTaskRunsKept); err != nil {
			return err
		}
		_, err = tx.exec("UPDATE agent_tasks SET last_run_at = ? WHERE id = ?", r.FinishedAt, r.TaskID)
		return err
	})
	return id, err
}

// AgentTaskRuns lists a task's runs, newest first.
func (s *Store) AgentTaskRuns(taskID string) ([]AgentTaskRun, error) {
	rows, err := s.q.QueryContext(bg, "SELECT id, task_id, started_at, finished_at, status, summary, log FROM agent_task_runs WHERE task_id = ? ORDER BY id DESC", taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentTaskRun{}
	for rows.Next() {
		var r AgentTaskRun
		if err := rows.Scan(&r.ID, &r.TaskID, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Summary, &r.Log); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
