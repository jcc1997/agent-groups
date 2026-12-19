package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// hubClient is a tiny read-mostly client for the Agent Groups Hub HTTP API.
// The bearer token is held in memory only and is never logged or printed.
type hubClient struct {
	baseURL string
	token   string
	http    *http.Client
}

func newHubClient(baseURL, token string) *hubClient {
	return &hubClient{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

type apiEnvelope struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data"`
	Error *apiErrorBody   `json:"error"`
}

type apiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
}

func (e *apiErrorBody) Error() string {
	msg := e.Code
	if msg == "" {
		msg = "ERROR"
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}
	if e.Hint != "" {
		msg += " (hint: " + e.Hint + ")"
	}
	return msg
}

// call performs one JSON API request and decodes data into out (when non-nil).
// Error messages never include request headers or the bearer token.
func (c *hubClient) call(ctx context.Context, method, path string, payload, out any) error {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("encode %s %s request: %w", method, path, err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: request failed: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("%s %s: read response: %w", method, path, err)
	}
	var env apiEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("%s %s: HTTP %d: non-JSON response (%d bytes)", method, path, resp.StatusCode, len(raw))
	}
	if !env.OK {
		if env.Error != nil {
			return fmt.Errorf("%s %s: %w", method, path, env.Error)
		}
		return fmt.Errorf("%s %s: HTTP %d: request failed", method, path, resp.StatusCode)
	}
	if out != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("%s %s: decode response data: %w", method, path, err)
		}
	}
	return nil
}

type healthData struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

// health reads GET /api/v1/health (public; no auth required in production).
func (c *hubClient) health(ctx context.Context) (healthData, error) {
	var h healthData
	err := c.call(ctx, http.MethodGet, "/api/v1/health", nil, &h)
	return h, err
}

type liveSkill struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Body          string `json:"body"`
	Enabled       bool   `json:"enabled"`
	CreatedByKind string `json:"createdByKind"`
	UpdatedAt     string `json:"updatedAt"`
}

type skillListData struct {
	Skills []liveSkill `json:"skills"`
}

func (c *hubClient) listSkills(ctx context.Context) ([]liveSkill, error) {
	var data skillListData
	// includeDisabled=1 so a disabled platform skill still shows up as drift
	// instead of silently disappearing from the comparison.
	if err := c.call(ctx, http.MethodGet, "/api/v1/skills?includeDisabled=1", nil, &data); err != nil {
		return nil, err
	}
	return data.Skills, nil
}

func (c *hubClient) getSkill(ctx context.Context, id string) (liveSkill, error) {
	var data struct {
		Skill liveSkill `json:"skill"`
	}
	if err := c.call(ctx, http.MethodGet, "/api/v1/skills/"+urlPath(id), nil, &data); err != nil {
		return liveSkill{}, err
	}
	return data.Skill, nil
}

func (c *hubClient) patchSkillBody(ctx context.Context, id, body string) (liveSkill, error) {
	var data struct {
		Skill liveSkill `json:"skill"`
	}
	payload := map[string]any{"body": body}
	if err := c.call(ctx, http.MethodPatch, "/api/v1/skills/"+urlPath(id), payload, &data); err != nil {
		return liveSkill{}, err
	}
	return data.Skill, nil
}

type projectRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

func (c *hubClient) listProjects(ctx context.Context) ([]projectRef, error) {
	var data struct {
		Projects []projectRef `json:"projects"`
	}
	if err := c.call(ctx, http.MethodGet, "/api/v1/projects", nil, &data); err != nil {
		return nil, err
	}
	return data.Projects, nil
}

type knowledgeFileData struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Bytes   int    `json:"bytes"`
}

func (c *hubClient) getKnowledgeFile(ctx context.Context, projectID, relPath string) (knowledgeFileData, error) {
	var data knowledgeFileData
	path := "/api/v1/projects/" + urlPath(projectID) + "/knowledge/file?path=" + urlQuery(relPath)
	if err := c.call(ctx, http.MethodGet, path, nil, &data); err != nil {
		return knowledgeFileData{}, err
	}
	return data, nil
}
