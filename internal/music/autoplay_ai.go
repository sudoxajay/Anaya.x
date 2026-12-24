package music

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// AutoplayAI asks an OpenAI-compatible chat completion endpoint for search queries,
// never for track metadata or playable URLs. The music providers remain the source
// of candidate tracks.
type AutoplayAI struct {
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

func NewAutoplayAI(apiKey, baseURL, model string) *AutoplayAI {
	if strings.TrimSpace(apiKey) == "" {
		return nil
	}
	return &AutoplayAI{
		apiKey:  strings.TrimSpace(apiKey),
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		model:   strings.TrimSpace(model),
		client:  &http.Client{Timeout: 4 * time.Second, Transport: sharedMusicTransport},
	}
}

func (a *AutoplayAI) Queries(ctx context.Context, seed Track, vibe VibeProfile, hints *AutoplayHints) ([]string, error) {
	if a == nil || a.apiKey == "" || a.baseURL == "" || a.model == "" {
		return nil, nil
	}
	type recentTrack struct {
		Title  string `json:"title"`
		Artist string `json:"artist"`
	}
	input := struct {
		Current recentTrack   `json:"current"`
		Recent  []recentTrack `json:"recent"`
		Genre   string        `json:"genre"`
		Mood    string        `json:"mood"`
		Version string        `json:"version"`
		Energy  int           `json:"energy"`
	}{Current: recentTrack{seed.Title, seed.Artist}, Genre: vibe.Genre, Mood: vibe.Mood, Version: vibe.Version, Energy: vibe.Energy}
	if hints != nil {
		for i, t := range hints.ExtraSeeds {
			if i == 3 {
				break
			}
			input.Recent = append(input.Recent, recentTrack{t.Title, t.Artist})
		}
	}
	contextJSON, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(map[string]any{
		"model":           a.model,
		"temperature":     0.7,
		"max_tokens":      140,
		"response_format": map[string]string{"type": "json_object"},
		"messages": []map[string]string{
			{"role": "system", "content": "You are a music-radio curator. Return JSON only: {\"queries\":[\"...\",\"...\"]}. Create exactly 2 short, searchable music queries for songs that match the current and recent listening vibe. Match language, genre, mood, energy, and version; find different songs and artists, not the seed or generic playlists. Prefer recognizable, official song searches. Never include explanations."},
			{"role": "user", "content": string(contextJSON)},
		},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
		return nil, nil
	}
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result); err != nil || len(result.Choices) == 0 {
		return nil, err
	}
	var parsed struct {
		Queries []string `json:"queries"`
	}
	if err := json.Unmarshal([]byte(result.Choices[0].Message.Content), &parsed); err != nil {
		return nil, err
	}
	out := make([]string, 0, 2)
	seen := make(map[string]struct{})
	for _, q := range parsed.Queries {
		q = strings.Join(strings.Fields(strings.TrimSpace(q)), " ")
		if len(q) < 5 || len(q) > 160 {
			continue
		}
		key := strings.ToLower(q)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, q)
		if len(out) == 2 {
			break
		}
	}
	return out, nil
}
