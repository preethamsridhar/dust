package core

// SignalItem is one fired signal, as the feed shows it.
type SignalItem struct {
	ID         string `json:"id"`
	TableID    string `json:"tableId"`
	TableName  string `json:"tableName"`
	ColumnID   string `json:"columnId"`
	ColumnName string `json:"columnName"`
	RowID      string `json:"rowId"`
	// RowLabel is the row's first text values, e.g. "Ada Lovelace".
	RowLabel string `json:"rowLabel"`
	Previous string `json:"previous"`
	Value    string `json:"value"`
	At       string `json:"at"`
	// Delivery is the webhook outcome: "sent", "failed: <why>", or nil when no webhook is set.
	Delivery *string `json:"delivery"`
}

// PushProblem is a row that failed or was skipped in a CRM push.
type PushProblem struct {
	RowID    string `json:"rowId"`
	RowLabel string `json:"rowLabel"`
	Status   string `json:"status"`
	Error    string `json:"error"`
}

// CrmPushSummary is one push of table rows to a CRM, as the UI sees it.
type CrmPushSummary struct {
	ID      string `json:"id"`
	TableID string `json:"tableId"`
	CRM     string `json:"crm"`
	Object  string `json:"object"`
	Status  string `json:"status"` // running, done, failed
	Total   int    `json:"total"`
	Done    int    `json:"done"`
	Created int    `json:"created"`
	Updated int    `json:"updated"`
	Failed  int    `json:"failed"`
	Skipped int    `json:"skipped"`
	// Error is why the whole push stopped, when Status is "failed".
	Error string `json:"error,omitempty"`
	// Problems are rows that failed or were skipped, with the reason (the first 200).
	Problems   []PushProblem `json:"problems"`
	StartedAt  string        `json:"startedAt"`
	FinishedAt string        `json:"finishedAt,omitempty"`
}
