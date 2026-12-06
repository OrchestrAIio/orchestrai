package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// LaunchCampaignSummary is a compact Launch Studio campaign returned by the API.
type LaunchCampaignSummary struct {
	ID           string `json:"id"`
	ProjectID    string `json:"project_id"`
	Title        string `json:"title"`
	Summary      string `json:"summary,omitempty"`
	StartupType  string `json:"startup_type"`
	Status       string `json:"status"`
	MilestoneRef string `json:"milestone_ref,omitempty"`
	AssetCount   int    `json:"asset_count"`
}

// CreateLaunchCampaignInput is sent to POST /api/v1/projects/:projectId/launch-studio/campaigns.
type CreateLaunchCampaignInput struct {
	Title        string `json:"title"`
	Summary      string `json:"summary,omitempty"`
	StartupType  string `json:"startup_type"`
	MilestoneRef string `json:"milestone_ref,omitempty"`
	HookText     string `json:"hook_text,omitempty"`
}

// RemotionCutExport is returned by GET /api/v1/projects/:projectId/launch-studio/campaigns/:campaignId/remotion-cut.
type RemotionCutExport struct {
	Cut           json.RawMessage `json:"cut"`
	RemotionArray json.RawMessage `json:"remotion_array"`
	RenderHint    string          `json:"render_hint"`
}

// ListLaunchCampaigns GETs /api/v1/projects/:projectId/launch-studio/campaigns.
func (c *Client) ListLaunchCampaigns(ctx context.Context, projectID string) ([]LaunchCampaignSummary, error) {
	resp, err := c.Do(ctx, Request{
		Method: http.MethodGet,
		Path:   "/api/v1/projects/" + PathEscape(projectID) + "/launch-studio/campaigns",
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Campaigns []LaunchCampaignSummary `json:"campaigns"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return nil, fmt.Errorf("decode launch campaigns: %w", err)
	}
	return out.Campaigns, nil
}

// CreateLaunchCampaign POSTs a new Launch Studio campaign.
func (c *Client) CreateLaunchCampaign(ctx context.Context, projectID string, in CreateLaunchCampaignInput) (*LaunchCampaignSummary, error) {
	resp, err := c.Do(ctx, Request{
		Method: http.MethodPost,
		Path:   "/api/v1/projects/" + PathEscape(projectID) + "/launch-studio/campaigns",
		Body:   in,
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Campaign LaunchCampaignSummary `json:"campaign"`
	}
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return nil, fmt.Errorf("decode created launch campaign: %w", err)
	}
	return &out.Campaign, nil
}

// ExportRemotionCut GETs the compiled Remotion cuts.json payload for a campaign.
func (c *Client) ExportRemotionCut(ctx context.Context, projectID, campaignID string) (*RemotionCutExport, error) {
	resp, err := c.Do(ctx, Request{
		Method: http.MethodGet,
		Path:   "/api/v1/projects/" + PathEscape(projectID) + "/launch-studio/campaigns/" + PathEscape(campaignID) + "/remotion-cut",
	})
	if err != nil {
		return nil, err
	}
	var out RemotionCutExport
	if err := json.Unmarshal(resp.Body, &out); err != nil {
		return nil, fmt.Errorf("decode remotion cut export: %w", err)
	}
	return &out, nil
}
