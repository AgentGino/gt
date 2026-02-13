package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"
)

const baseURL = "https://openrouter.ai/api/v1"

type Client struct {
	apiKey     string
	model      string
	httpClient *http.Client
}

func NewClient(apiKey, model string) *Client {
	return &Client{
		apiKey: apiKey,
		model:  model,
		httpClient: &http.Client{
			Transport: &http.Transport{
				MaxIdleConns:        20,
				MaxIdleConnsPerHost: 10,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type modelsResponse struct {
	Data []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"data"`
}

func (c *Client) ListModels(ctx context.Context) ([]Model, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/models", nil)
	if err != nil {
		return nil, fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching models: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("openrouter api error (%d): %s", resp.StatusCode, string(body))
	}

	var mr modelsResponse
	if err := json.NewDecoder(resp.Body).Decode(&mr); err != nil {
		return nil, fmt.Errorf("decoding models: %w", err)
	}

	models := make([]Model, 0, len(mr.Data))
	for _, m := range mr.Data {
		models = append(models, Model{ID: m.ID, Name: m.Name})
	}
	return models, nil
}

type chatRequest struct {
	Model    string        `json:"model"`
	Messages []chatMessage `json:"messages"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

const (
	maxRetries     = 3
	baseRetryDelay = 2 * time.Second
)

func (c *Client) complete(ctx context.Context, timeout time.Duration, messages []chatMessage) (string, error) {
	body := chatRequest{
		Model:    c.model,
		Messages: messages,
	}

	jsonBody, err := json.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("marshaling request: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			delay := time.Duration(float64(baseRetryDelay) * math.Pow(2, float64(attempt-1)))
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(delay):
			}
		}

		result, err := c.doRequest(ctx, timeout, jsonBody)
		if err == nil {
			return result, nil
		}

		lastErr = err

		if strings.Contains(err.Error(), "rate limited") {
			continue
		}
		if strings.Contains(err.Error(), "5") {
			continue
		}
		if strings.Contains(err.Error(), "no response") {
			continue
		}

		return "", err
	}

	return "", fmt.Errorf("failed after %d attempts: %w", maxRetries+1, lastErr)
}

func (c *Client) doRequest(ctx context.Context, timeout time.Duration, jsonBody []byte) (string, error) {
	return c.doRequestWithURL(baseURL+"/chat/completions", timeout, jsonBody)
}

func (c *Client) doRequestWithURL(url string, timeout time.Duration, jsonBody []byte) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(jsonBody))
	if err != nil {
		return "", fmt.Errorf("creating request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("request timed out after %s", timeout)
		}
		return "", fmt.Errorf("calling openrouter: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return "", fmt.Errorf("rate limited by openrouter")
	}
	if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusBadGateway {
		return "", fmt.Errorf("server error: %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("openrouter api error (%d): %s", resp.StatusCode, string(respBody))
	}

	var cr chatResponse
	if err := json.NewDecoder(resp.Body).Decode(&cr); err != nil {
		return "", fmt.Errorf("decoding response: %w", err)
	}

	if len(cr.Choices) == 0 {
		return "", fmt.Errorf("no response from model")
	}

	return cr.Choices[0].Message.Content, nil
}

func (c *Client) GenerateCommitMessage(ctx context.Context, filename, diff string) (string, error) {
	messages := []chatMessage{
		{
			Role: "system",
			Content: `You write git commit messages by reading diffs carefully.

FORMAT: type(scope): description

TYPES: feat fix refactor docs style test chore perf ci build

RULES:
1. Read the diff line by line. Identify what SPECIFICALLY changed — new functions, fixed bugs, renamed variables, changed logic, added fields, etc.
2. scope = the most specific module/component name (e.g., "auth", "parser", "db", "config"), NOT the full path, NOT the filename
3. description = what the change DOES, not what the file IS. Be specific about the actual code change.
4. Lowercase, imperative mood, no period, max 60 chars
5. Output ONLY the message. No quotes, backticks, explanation, or preamble.

BAD (too vague — just restates the filename):
- feat(ai): add openrouter api client
- feat(config): add yaml config load and save
- feat(git): add git repo status and diff utilities
- chore(deps): add go.sum

GOOD (describes what the code actually does):
- feat(ai): implement chat completion with retry and timeout
- feat(config): persist api key and model to ~/.gt.yaml
- feat(git): parse porcelain status with subdir expansion
- chore(deps): pin fsnotify v1.9.0 and bubbletea v1.3.10
- fix(parser): handle quoted paths with spaces in git output
- refactor(tui): extract row rendering into separate method
- feat(watcher): debounce fs events at 500ms intervals`,
		},
		{
			Role:    "user",
			Content: fmt.Sprintf("File: %s\n\nDiff:\n%s", filename, diff),
		},
	}

	return c.complete(ctx, 2*time.Minute, messages)
}

func (c *Client) GenerateGitignore(ctx context.Context, files []string) (string, error) {
	fileList := strings.Join(files, "\n")

	messages := []chatMessage{
		{
			Role: "system",
			Content: `You generate .gitignore files for software projects.

RULES:
1. Analyze the file listing to detect project type(s): Go, Python, Node.js, Rust, Java, etc.
2. Include OS ignores: .DS_Store, Thumbs.db, *~
3. Include IDE ignores: .idea/, .vscode/, *.swp, *.swo
4. Include language-specific ignores based on detected project type
5. Include: build artifacts, binaries, coverage reports, .env files
6. Add section comments: # OS, # IDE, # Go, # Dependencies, etc.

CRITICAL — NEVER include any of these:
- * (bare asterisk)
- *.*
- ** 
- Any pattern that would ignore ALL files
These would make the entire project invisible to git.

Output ONLY the .gitignore content. No markdown fences, no explanation, no preamble.`,
		},
		{
			Role:    "user",
			Content: fmt.Sprintf("Here are the files in my project:\n\n%s", fileList),
		},
	}

	content, err := c.complete(ctx, 2*time.Minute, messages)
	if err != nil {
		return "", err
	}

	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```gitignore")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	// safety: strip any lines that would ignore everything
	var safe []string
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "*" || trimmed == "*.*" || trimmed == "**" {
			continue
		}
		safe = append(safe, line)
	}

	return strings.Join(safe, "\n") + "\n", nil
}
