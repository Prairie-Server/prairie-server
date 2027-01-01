// internal/subtitles/subsource/subsource.go
package subsource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/prairie-server/prairie-server/internal/subtitles"
)

const (
	defaultBaseURL = "https://api.subsource.net/api/v1"
	// maxRetryWait is the longest wait SubSource can ask for that is worth
	// sitting out.
	maxRetryWait = 10 * time.Second
)

// languageMap maps ISO 639-1 codes to full English names used by SubSource.
var languageMap = map[string]string{
	"en": "english", "es": "spanish", "fr": "french", "de": "german",
	"it": "italian", "pt": "portuguese", "pt-BR": "brazillian portuguese", "nl": "dutch", "pl": "polish",
	"sv": "swedish", "no": "norwegian", "da": "danish", "fi": "finnish",
	"ru": "russian", "uk": "ukrainian", "cs": "czech", "sk": "slovak",
	"hu": "hungarian", "ro": "romanian", "bg": "bulgarian", "hr": "croatian",
	"sl": "slovenian", "sr": "serbian", "tr": "turkish", "el": "greek",
	"he": "hebrew", "ar": "arabic", "zh": "chinese", "ja": "japanese",
	"ko": "korean", "vi": "vietnamese", "th": "thai", "id": "indonesian",
	"ms": "malay", "bs": "bosnian", "mk": "macedonian",
}

// Config holds the configuration for the SubSource provider.
type Config struct {
	APIKey  string
	BaseURL string // override for testing
}

// Provider implements subtitles.Provider for SubSource.net.
type Provider struct {
	client  *http.Client
	baseURL string
	apiKey  string
	limiter *subtitles.RateLimiter
}

// New creates a new SubSource provider.
func New(cfg Config) *Provider {
	base := cfg.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	return &Provider{
		client:  &http.Client{Timeout: 15 * time.Second, CheckRedirect: subtitles.SameOriginRedirects},
		baseURL: base,
		apiKey:  cfg.APIKey,
		limiter: subtitles.NewRateLimiter(subtitles.RateLimiterConfig{
			MaxRequests: 40,
			Window:      10 * time.Second,
		}),
	}
}

func (p *Provider) Name() string { return "subsource" }

// get requests path. When SubSource asks for a wait of a few seconds, it waits
// and tries once more.
func (p *Provider) get(ctx context.Context, operation, path string) (*http.Response, error) {
	resp, err := p.getOnce(ctx, operation, path)
	var limit *subtitles.LimitError
	if !errors.As(err, &limit) || limit.RetryAfter > maxRetryWait {
		return resp, err
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= limit.RetryAfter {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(limit.RetryAfter):
	}
	return p.getOnce(ctx, operation, path)
}

func (p *Provider) getOnce(ctx context.Context, operation, path string) (*http.Response, error) {
	if err := p.limiter.Wait(ctx); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("subsource: build %s request: %w", operation, err)
	}
	req.Header.Set("X-API-Key", p.apiKey)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("subsource: %s request: %w", operation, err)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, subtitles.ProviderStatusError("subsource: "+operation, resp)
	}
	return resp, nil
}

func (p *Provider) Search(ctx context.Context, req subtitles.SearchRequest) ([]subtitles.SubtitleResult, error) {
	// Step 1: Search for the movie/show
	params := url.Values{}
	if req.IMDbID != "" {
		params.Set("searchType", "imdb")
		params.Set("imdb", req.IMDbID)
	} else {
		params.Set("searchType", "text")
		params.Set("q", req.Title)
	}
	if req.Season > 0 {
		params.Set("type", "series")
		params.Set("season", strconv.Itoa(req.Season))
	} else {
		params.Set("type", "movie")
	}
	if req.Year > 0 {
		params.Set("year", strconv.Itoa(req.Year))
	}

	resp, err := p.get(ctx, "search", "/movies/search?"+params.Encode())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var movieResp movieSearchResponse
	if err := json.NewDecoder(subtitles.LimitProviderResponse(resp.Body)).Decode(&movieResp); err != nil {
		return nil, fmt.Errorf("subsource: decode search response: %w", err)
	}

	if !movieResp.Success || len(movieResp.Data) == 0 {
		return nil, nil
	}

	// Pick the first matching result
	movieID := movieResp.Data[0].MovieID

	// Step 2: Get subtitles for this movie
	subParams := url.Values{}
	subParams.Set("movieId", strconv.Itoa(movieID))
	subParams.Set("limit", "100")
	subParams.Set("sort", "popular")

	// Map ISO languages to full names
	if len(req.Languages) > 0 {
		lang := req.Languages[0]
		if fullName, ok := languageMap[lang]; ok {
			subParams.Set("language", fullName)
		} else {
			subParams.Set("language", lang)
		}
	}

	subResp, err := p.get(ctx, "subtitle list", "/subtitles?"+subParams.Encode())
	if err != nil {
		return nil, err
	}
	defer subResp.Body.Close()

	var subListResp subtitleListResponse
	if err := json.NewDecoder(subtitles.LimitProviderResponse(subResp.Body)).Decode(&subListResp); err != nil {
		return nil, fmt.Errorf("subsource: decode subtitle list: %w", err)
	}

	// If multiple languages requested, fetch remaining languages
	var extraSubs []subtitleEntry
	if len(req.Languages) > 1 {
		for _, lang := range req.Languages[1:] {
			extra, err := p.fetchSubtitles(ctx, movieID, lang)
			if err != nil {
				continue // best-effort for additional languages
			}
			extraSubs = append(extraSubs, extra...)
		}
	}

	allSubs := append(subListResp.Data, extraSubs...)
	results := make([]subtitles.SubtitleResult, 0, len(allSubs))
	for _, s := range allSubs {
		lang := reverseLanguageMap(s.Language)
		releaseName := strings.Join(s.ReleaseInfo, " ")
		format := detectFormat(releaseName)
		result := subtitles.SubtitleResult{
			ID:              strconv.Itoa(s.SubtitleID),
			Provider:        "subsource",
			Language:        subtitles.NormalizeProviderLanguage("subsource", lang),
			ReleaseName:     releaseName,
			Format:          format,
			Downloads:       s.Downloads,
			HearingImpaired: s.HearingImpaired,
		}
		results = append(results, result)
	}
	return results, nil
}

// fetchSubtitles fetches subtitles for a single language.
func (p *Provider) fetchSubtitles(ctx context.Context, movieID int, lang string) ([]subtitleEntry, error) {
	subParams := url.Values{}
	subParams.Set("movieId", strconv.Itoa(movieID))
	subParams.Set("limit", "100")
	subParams.Set("sort", "popular")
	if fullName, ok := languageMap[lang]; ok {
		subParams.Set("language", fullName)
	} else {
		subParams.Set("language", lang)
	}

	subResp, err := p.get(ctx, "subtitle list", "/subtitles?"+subParams.Encode())
	if err != nil {
		return nil, err
	}
	defer subResp.Body.Close()

	var resp subtitleListResponse
	if err := json.NewDecoder(subtitles.LimitProviderResponse(subResp.Body)).Decode(&resp); err != nil {
		return nil, err
	}
	return resp.Data, nil
}

func (p *Provider) Download(ctx context.Context, id string, target subtitles.DownloadTarget) ([]byte, subtitles.SubtitleFormat, error) {
	resp, err := p.get(ctx, "download", "/subtitles/"+id+"/download")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	data, err := subtitles.ReadProviderResponse(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("subsource: read download: %w", err)
	}

	// API returns a ZIP, which holds every episode for a season pack.
	contentType := resp.Header.Get("Content-Type")
	if strings.Contains(contentType, "zip") {
		content, format, err := subtitles.ExtractSubtitleFromZip(data, target)
		if err != nil {
			return nil, "", fmt.Errorf("subsource: %w", err)
		}
		return content, format, nil
	}

	// Detect format from content-disposition or default to srt
	contentDisp := resp.Header.Get("Content-Disposition")
	format := detectFormatFromHeader(contentDisp)
	return data, format, nil
}

func reverseLanguageMap(name string) string {
	for code, fullName := range languageMap {
		if strings.EqualFold(fullName, name) {
			return code
		}
	}
	if strings.EqualFold(name, "brazilian portuguese") {
		return "pt-BR"
	}
	return strings.ToLower(name)
}

func detectFormat(filename string) subtitles.SubtitleFormat {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".srt":
		return subtitles.FormatSRT
	case ".ass":
		return subtitles.FormatASS
	case ".ssa":
		return subtitles.FormatSSA
	case ".vtt":
		return subtitles.FormatVTT
	case ".sub":
		return subtitles.FormatSUB
	default:
		return subtitles.FormatSRT
	}
}

func detectFormatFromHeader(contentDisposition string) subtitles.SubtitleFormat {
	if contentDisposition == "" {
		return subtitles.FormatSRT
	}
	parts := strings.Split(contentDisposition, "filename=")
	if len(parts) > 1 {
		filename := strings.Trim(parts[1], "\"' ")
		return detectFormat(filename)
	}
	return subtitles.FormatSRT
}
