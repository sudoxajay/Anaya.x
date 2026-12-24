package music

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	youtubeSearchEndpoint = "https://www.youtube.com/results"
	// sp=EgIQAQ== filters YouTube search results to Videos (excluding channels/playlists/art tracks).
	youtubeVideoFilterParam = "EgIQAQ=="
	youtubeSearchMaxBytes   = 4 << 20
)

var sharedVideoSearchClient = newMusicHTTPClient(10 * time.Second)

// searchYouTubeVideos queries YouTube's public video search page (sp=EgIQAQ==) and extracts
// videoRenderer entries from ytInitialData. Returns real YouTube video IDs so /vplay and video
// mode avoid static square cover-art tracks from YouTube Music search.
func searchYouTubeVideos(ctx context.Context, client *http.Client, query string, limit int) ([]Track, error) {
	return searchYouTubeVideosAt(ctx, client, youtubeSearchEndpoint, query, limit)
}

func searchYouTubeVideosAt(ctx context.Context, client *http.Client, endpoint, query string, limit int) ([]Track, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, errors.New("empty video query")
	}
	if limit <= 0 {
		limit = 5
	} else if limit > 25 {
		limit = 25
	}
	if client == nil {
		client = sharedVideoSearchClient
	}

	q := url.Values{}
	q.Set("search_query", query)
	q.Set("sp", youtubeVideoFilterParam)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("youtube search HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, youtubeSearchMaxBytes))
	if err != nil {
		return nil, err
	}
	rawJSON, ok := extractYTInitialData(body)
	if !ok {
		return nil, errors.New("ytInitialData not found in youtube search response")
	}
	tracks, err := parseYTInitialDataVideos(rawJSON, limit)
	if err != nil {
		return nil, err
	}
	if len(tracks) == 0 {
		return nil, errors.New("no youtube videos returned")
	}
	return tracks, nil
}

func extractYTInitialData(html []byte) ([]byte, bool) {
	markers := [][]byte{
		[]byte("var ytInitialData = "),
		[]byte("window[\"ytInitialData\"] = "),
		[]byte("ytInitialData = "),
	}
	for _, marker := range markers {
		idx := bytes.Index(html, marker)
		if idx < 0 {
			continue
		}
		start := bytes.IndexByte(html[idx+len(marker):], '{')
		if start < 0 {
			continue
		}
		jsonStart := idx + len(marker) + start
		end := findJSONObjectEnd(html[jsonStart:])
		if end <= 0 {
			continue
		}
		return html[jsonStart : jsonStart+end], true
	}
	return nil, false
}

func findJSONObjectEnd(src []byte) int {
	depth := 0
	inString := false
	escaped := false
	for i, b := range src {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

type ytTextRuns struct {
	SimpleText string `json:"simpleText"`
	Runs       []struct {
		Text string `json:"text"`
	} `json:"runs"`
}

func (t ytTextRuns) String() string {
	if s := strings.TrimSpace(t.SimpleText); s != "" {
		return s
	}
	var b strings.Builder
	for _, r := range t.Runs {
		b.WriteString(r.Text)
	}
	return strings.TrimSpace(b.String())
}

func parseYTInitialDataVideos(raw []byte, limit int) ([]Track, error) {
	var payload struct {
		Contents struct {
			TwoColumnSearchResultsRenderer struct {
				PrimaryContents struct {
					SectionListRenderer struct {
						Contents []struct {
							ItemSectionRenderer struct {
								Contents []struct {
									VideoRenderer *struct {
										VideoID    string     `json:"videoId"`
										Title      ytTextRuns `json:"title"`
										OwnerText  ytTextRuns `json:"ownerText"`
										LengthText ytTextRuns `json:"lengthText"`
									} `json:"videoRenderer"`
								} `json:"contents"`
							} `json:"itemSectionRenderer"`
						} `json:"contents"`
					} `json:"sectionListRenderer"`
				} `json:"primaryContents"`
			} `json:"twoColumnSearchResultsRenderer"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("parse ytInitialData: %w", err)
	}

	tracks := make([]Track, 0, limit)
	seen := make(map[string]struct{}, limit)
	for _, sec := range payload.Contents.TwoColumnSearchResultsRenderer.PrimaryContents.SectionListRenderer.Contents {
		for _, item := range sec.ItemSectionRenderer.Contents {
			vr := item.VideoRenderer
			if vr == nil {
				continue
			}
			id := strings.TrimSpace(vr.VideoID)
			if !ytIDRegex.MatchString(id) {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			title := vr.Title.String()
			if title == "" {
				continue
			}
			durText := vr.LengthText.String()
			durSec := ParseDuration(durText)
			if durSec <= 0 {
				// Skip livestreams/premieres without finite duration.
				continue
			}
			seen[id] = struct{}{}
			tracks = append(tracks, Track{
				ID:           id,
				Title:        title,
				Artist:       vr.OwnerText.String(),
				DurationSec:  durSec,
				DurationText: FormatDuration(durSec),
				Thumbnail:    "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg",
				URL:          "https://www.youtube.com/watch?v=" + id,
				IsVideo:      true,
				Source:       "youtube",
				Platform:     "youtube",
			})
			if len(tracks) >= limit {
				return tracks, nil
			}
		}
	}
	return tracks, nil
}
