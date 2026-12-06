package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// FounderPulseAction is one ranked next action from GET /api/v1/projects/:id/founder-pulse.
type FounderPulseAction struct {
	ID       string `json:"id"`
	Priority string `json:"priority"`
	Label    string `json:"label"`
	Detail   string `json:"detail"`
	CTA      string `json:"cta"`
	Href     string `json:"href,omitempty"`
	Prompt   string `json:"prompt,omitempty"`
}

// FounderPulseSummary is the daily co-founder briefing for a project.
type FounderPulseSummary struct {
	ProjectID            string               `json:"project_id"`
	ProjectName          string               `json:"project_name"`
	GeneratedAt          string               `json:"generated_at"`
	PendingApprovals     int                  `json:"pending_approvals"`
	OpenFindings         int                  `json:"open_findings"`
	HighCriticalFindings int                  `json:"high_critical_findings"`
	OpenSavingsUSD       float64              `json:"open_savings_usd"`
	SavedThisMonthUSD    float64              `json:"saved_this_month_usd"`
	ActiveGoals          int                  `json:"active_goals"`
	OpenTasks            int                  `json:"open_tasks"`
	Runs24h              int                  `json:"runs_24h"`
	FailedRuns24h        int                  `json:"failed_runs_24h"`
	SLOHealth            string               `json:"slo_health"`
	Actions              []FounderPulseAction `json:"actions"`
}

// SteerCodingTaskResponse is returned by POST /api/v1/projects/:id/coding/tasks/:taskId/steer.
type SteerCodingTaskResponse struct {
	Queued bool   `json:"queued"`
	TaskID string `json:"task_id"`
	Detail string `json:"detail,omitempty"`
}

// GetFounderPulse GETs /api/v1/projects/:projectId/founder-pulse.
func (c *Client) GetFounderPulse(ctx context.Context, projectID string) (*FounderPulseSummary, error) {
	resp, err := c.Do(ctx, Request{
		Method: http.MethodGet,
		Path:   "/api/v1/projects/" + PathEscape(projectID) + "/founder-pulse",
	})
	if err != nil {
		return nil, err
	}
	var out FounderPulseSummary
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return nil, fmt.Errorf("decode founder pulse: %w", err)
	}
	return &out, nil
}

// SteerCodingTask POSTs a live steering instruction to a running coding task.
func (c *Client) SteerCodingTask(ctx context.Context, projectID, taskID, message string) (*SteerCodingTaskResponse, error) {
	resp, err := c.Do(ctx, Request{
		Method: http.MethodPost,
		Path:   "/api/v1/projects/" + PathEscape(projectID) + "/coding/tasks/" + PathEscape(taskID) + "/steer",
		Body:   map[string]string{"message": message},
	})
	if err != nil {
		return nil, err
	}
	var out SteerCodingTaskResponse
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return nil, fmt.Errorf("decode steer response: %w", err)
	}
	return &out, nil
}
