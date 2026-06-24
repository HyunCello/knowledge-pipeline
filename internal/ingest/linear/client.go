package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"time"
)

const (
	linearAPIURL    = "https://api.linear.app/graphql"
	defaultPageSize = 50
	requestTimeout  = 30 * time.Second
	maxRetries      = 5
	initialBackoff  = 1 * time.Second
)

// LinearClient is a GraphQL API client for Linear.
type LinearClient struct {
	apiKey     string
	httpClient *http.Client
}

// NewLinearClient creates a new Linear API client.
func NewLinearClient(apiKey string) *LinearClient {
	return &LinearClient{
		apiKey: apiKey,
		httpClient: &http.Client{
			Timeout: requestTimeout,
		},
	}
}

// graphqlRequest performs a GraphQL request with retry and rate-limit handling.
func (c *LinearClient) graphqlRequest(ctx context.Context, query string, variables map[string]any) ([]byte, error) {
	payload := map[string]any{
		"query":     query,
		"variables": variables,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal graphql payload: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			backoff := initialBackoff * time.Duration(math.Pow(2, float64(attempt-1)))
			log.Printf("Retrying in %v (attempt %d/%d)", backoff, attempt+1, maxRetries)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
		}

		req, err := http.NewRequestWithContext(ctx, "POST", linearAPIURL, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", c.apiKey) // No "Bearer " prefix

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("http request: %w", err)
			continue
		}

		respBody, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			lastErr = fmt.Errorf("read response: %w", err)
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests {
			lastErr = fmt.Errorf("rate limited (429)")
			continue
		}

		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(respBody))
			continue
		}

		return respBody, nil
	}

	return nil, fmt.Errorf("after %d retries: %w", maxRetries, lastErr)
}

// --- Linear data types ---

type LinearTeam struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Key         string `json:"key"`
	Description string `json:"description"`
}

type LinearUser struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
}

type LinearState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type LinearLabel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type LinearProjectLead struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

type LinearProject struct {
	ID          string            `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	State       string           `json:"state"`
	Lead        *LinearProjectLead `json:"lead"`
	StartDate   string           `json:"startDate"`
	TargetDate  string           `json:"targetDate"`
	URL         string           `json:"url"`
}

type LinearIssue struct {
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	State       LinearState     `json:"state"`
	Assignee    *LinearUser     `json:"assignee"`
	Labels      LinearLabels    `json:"labels"`
	Project     *LinearProject  `json:"project"`
	Priority    int             `json:"priority"`
	CreatedAt   string          `json:"createdAt"`
	UpdatedAt   string          `json:"updatedAt"`
	URL         string          `json:"url"`
}

type LinearComment struct {
	ID        string     `json:"id"`
	Body      string     `json:"body"`
	User      LinearUser `json:"user"`
	CreatedAt string     `json:"createdAt"`
}

// Wrapper types for pagination
type LinearLabels struct {
	Nodes []LinearLabel `json:"nodes"`
}

type LinearIssuesPage struct {
	Nodes    []LinearIssue  `json:"nodes"`
	PageInfo LinearPageInfo `json:"pageInfo"`
}

type LinearProjectsPage struct {
	Nodes    []LinearProject `json:"nodes"`
	PageInfo LinearPageInfo  `json:"pageInfo"`
}

type LinearCommentsPage struct {
	Nodes    []LinearComment `json:"nodes"`
	PageInfo LinearPageInfo  `json:"pageInfo"`
}

type LinearPageInfo struct {
	HasNextPage bool   `json:"hasNextPage"`
	EndCursor   string `json:"endCursor"`
}

// --- GraphQL queries ---

const teamQuery = `
query Team($teamId: String!) {
  team(id: $teamId) {
    id
    name
    key
    description
  }
}
`

const issuesQuery = `
query Issues($teamId: String!, $after: String, $first: Int!) {
  team(id: $teamId) {
    issues(first: $first, after: $after) {
      nodes {
        id
        title
        description
        state { id name type }
        assignee { id name email displayName }
        labels { nodes { id name } }
        project { id name description state lead { id name displayName } startDate targetDate url }
        priority
        createdAt
        updatedAt
        url
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}
`

const projectsQuery = `
query Projects($teamId: String!, $after: String, $first: Int!) {
  team(id: $teamId) {
    projects(first: $first, after: $after) {
      nodes {
        id
        name
        description
        state
        lead { id name displayName }
        startDate
        targetDate
        url
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}
`

const usersQuery = `
query TeamMembers($teamId: String!) {
  team(id: $teamId) {
    members {
      nodes {
        id
        name
        email
        displayName
      }
    }
  }
}
`

const commentsQuery = `
query IssueComments($issueId: String!, $after: String, $first: Int!) {
  issue(id: $issueId) {
    comments(first: $first, after: $after) {
      nodes {
        id
        body
        user { id name email displayName }
        createdAt
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}
`

// --- Client methods ---

// GetTeam fetches team information by ID.
func (c *LinearClient) GetTeam(ctx context.Context, teamID string) (*LinearTeam, error) {
	vars := map[string]any{"teamId": teamID}
	respBody, err := c.graphqlRequest(ctx, teamQuery, vars)
	if err != nil {
		return nil, fmt.Errorf("get team: %w", err)
	}

	var result struct {
		Data struct {
			Team LinearTeam `json:"team"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("parse team response: %w", err)
	}
	if len(result.Errors) > 0 {
		return nil, fmt.Errorf("graphql error: %s", result.Errors[0].Message)
	}
	return &result.Data.Team, nil
}

// GetIssues fetches all issues for a team with pagination.
func (c *LinearClient) GetIssues(ctx context.Context, teamID string, limit int) ([]LinearIssue, error) {
	var all []LinearIssue
	var cursor *string
	fetched := 0

	for {
		pageSize := defaultPageSize
		if limit > 0 && fetched+pageSize > limit {
			pageSize = limit - fetched
			if pageSize <= 0 {
				break
			}
		}

		vars := map[string]any{
			"teamId": teamID,
			"first":  pageSize,
		}
		if cursor != nil {
			vars["after"] = *cursor
		}

		respBody, err := c.graphqlRequest(ctx, issuesQuery, vars)
		if err != nil {
			return nil, fmt.Errorf("get issues: %w", err)
		}

		var result struct {
			Data struct {
				Team struct {
					Issues LinearIssuesPage `json:"issues"`
				} `json:"team"`
			} `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parse issues response: %w", err)
		}
		if len(result.Errors) > 0 {
			return nil, fmt.Errorf("graphql error: %s", result.Errors[0].Message)
		}

		page := result.Data.Team.Issues
		all = append(all, page.Nodes...)
		fetched += len(page.Nodes)
		log.Printf("Fetched %d issues (total: %d)", len(page.Nodes), len(all))

		if !page.PageInfo.HasNextPage {
			break
		}
		if limit > 0 && fetched >= limit {
			break
		}
		cursor = &page.PageInfo.EndCursor
	}

	return all, nil
}

// GetProjects fetches all projects for a team.
func (c *LinearClient) GetProjects(ctx context.Context, teamID string) ([]LinearProject, error) {
	var all []LinearProject
	var cursor *string

	for {
		vars := map[string]any{
			"teamId": teamID,
			"first":  defaultPageSize,
		}
		if cursor != nil {
			vars["after"] = *cursor
		}

		respBody, err := c.graphqlRequest(ctx, projectsQuery, vars)
		if err != nil {
			return nil, fmt.Errorf("get projects: %w", err)
		}

		var result struct {
			Data struct {
				Team struct {
					Projects LinearProjectsPage `json:"projects"`
				} `json:"team"`
			} `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parse projects response: %w", err)
		}
		if len(result.Errors) > 0 {
			return nil, fmt.Errorf("graphql error: %s", result.Errors[0].Message)
		}

		page := result.Data.Team.Projects
		all = append(all, page.Nodes...)
		log.Printf("Fetched %d projects (total: %d)", len(page.Nodes), len(all))

		if !page.PageInfo.HasNextPage {
			break
		}
		cursor = &page.PageInfo.EndCursor
	}

	return all, nil
}

// GetUsers fetches team members.
func (c *LinearClient) GetUsers(ctx context.Context, teamID string) ([]LinearUser, error) {
	vars := map[string]any{"teamId": teamID}
	respBody, err := c.graphqlRequest(ctx, usersQuery, vars)
	if err != nil {
		return nil, fmt.Errorf("get users: %w", err)
	}

	var result struct {
		Data struct {
			Team struct {
				Members struct {
					Nodes []LinearUser `json:"nodes"`
				} `json:"members"`
			} `json:"team"`
		} `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("parse users response: %w", err)
	}
	if len(result.Errors) > 0 {
		return nil, fmt.Errorf("graphql error: %s", result.Errors[0].Message)
	}
	return result.Data.Team.Members.Nodes, nil
}

// GetComments fetches comments for an issue.
func (c *LinearClient) GetComments(ctx context.Context, issueID string) ([]LinearComment, error) {
	var all []LinearComment
	var cursor *string

	for {
		vars := map[string]any{
			"issueId": issueID,
			"first":   defaultPageSize,
		}
		if cursor != nil {
			vars["after"] = *cursor
		}

		respBody, err := c.graphqlRequest(ctx, commentsQuery, vars)
		if err != nil {
			return nil, fmt.Errorf("get comments: %w", err)
		}

		var result struct {
			Data struct {
				Issue struct {
					Comments LinearCommentsPage `json:"comments"`
				} `json:"issue"`
			} `json:"data"`
			Errors []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if err := json.Unmarshal(respBody, &result); err != nil {
			return nil, fmt.Errorf("parse comments response: %w", err)
		}
		if len(result.Errors) > 0 {
			return nil, fmt.Errorf("graphql error: %s", result.Errors[0].Message)
		}

		page := result.Data.Issue.Comments
		all = append(all, page.Nodes...)

		if !page.PageInfo.HasNextPage {
			break
		}
		cursor = &page.PageInfo.EndCursor
	}

	return all, nil
}
