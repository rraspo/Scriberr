package api

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"scriberr/internal/models"

	"github.com/stretchr/testify/require"
)

const xPostID = "2117981517578203539"
const xPostLink = "https://x.com/creator/status/" + xPostID

// fakeXNetwork stands in for X's anonymous embed endpoint
// (cdn.syndication.twimg.com/tweet-result?id=<id>) and its image host
// (pbs.twimg.com). posts maps a post id to the JSON the endpoint answers; an
// id that is missing answers 404, as X does for a deleted post.
type fakeXNetwork struct {
	mutex     sync.Mutex
	requested []string
	posts     map[string]string
	jpegBytes []byte
	// graphqlStatus and graphqlBody answer X's logged-in GraphQL API
	// (x.com/i/api/graphql/...); graphqlRequests records each request.
	graphqlStatus   int
	graphqlBody     string
	graphqlRequests []*http.Request
}

func (network *fakeXNetwork) RoundTrip(request *http.Request) (*http.Response, error) {
	network.mutex.Lock()
	network.requested = append(network.requested, request.URL.String())
	network.mutex.Unlock()
	respond := func(status int, contentType string, body []byte) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{contentType}},
			Body:       io.NopCloser(strings.NewReader(string(body))),
			Request:    request,
		}, nil
	}
	switch request.URL.Host {
	case "cdn.syndication.twimg.com":
		if request.URL.Path != "/tweet-result" {
			return respond(http.StatusNotFound, "text/plain", nil)
		}
		post, found := network.posts[request.URL.Query().Get("id")]
		if !found {
			return respond(http.StatusNotFound, "application/json", []byte("{}"))
		}
		return respond(http.StatusOK, "application/json", []byte(post))
	case "pbs.twimg.com":
		return respond(http.StatusOK, "image/jpeg", network.jpegBytes)
	case "x.com":
		if strings.HasPrefix(request.URL.Path, "/i/api/graphql/") {
			network.mutex.Lock()
			network.graphqlRequests = append(network.graphqlRequests, request)
			network.mutex.Unlock()
			status := network.graphqlStatus
			if status == 0 {
				status = http.StatusOK
			}
			return respond(status, "application/json", []byte(network.graphqlBody))
		}
	}
	return respond(http.StatusBadGateway, "text/plain", nil)
}

func (network *fakeXNetwork) urls() []string {
	network.mutex.Lock()
	defer network.mutex.Unlock()
	return append([]string(nil), network.requested...)
}

// fakeXYtDlpScript stands in for yt-dlp on an X video post: metadata as yt-dlp
// reports an X video, and a download that writes an mp3 at the --output
// template. Every call is appended to FAKE_YTDLP_LOG.
const fakeXYtDlpScript = `#!/bin/sh
if [ -n "$FAKE_YTDLP_LOG" ]; then echo "$*" >> "$FAKE_YTDLP_LOG"; fi
output=""
previous=""
for argument in "$@"; do
  if [ "$argument" = "--dump-json" ]; then
    printf '%s\n' '{"id":"2117981517578203539","title":"Creator Name - Watch how the desk runs","description":"Watch how the desk runs https://t.co/abc","uploader":"Creator Name","uploader_id":"creator","channel":null,"duration":42,"language":null}'
    exit 0
  fi
  if [ "$previous" = "--output" ]; then output="$argument"; fi
  previous="$argument"
done
if [ -n "$output" ]; then
  target=$(echo "$output" | sed 's/%(ext)s/mp3/')
  printf 'ID3fake' > "$target"
fi
exit 0
`

// installXPost wires the fake X network with the given post JSON under
// xPostID and a fake yt-dlp, and returns the yt-dlp call log and the network.
func installXPost(t *testing.T, handler *Handler, postJSON string) (string, *fakeXNetwork) {
	t.Helper()
	binDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(fakeXYtDlpScript), 0o755))
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	logPath := filepath.Join(binDir, "calls.log")
	t.Setenv("FAKE_YTDLP_LOG", logPath)

	fixture := filepath.Join(binDir, "image.jpg")
	writeTestJPEG(t, fixture)
	jpegBytes, err := os.ReadFile(fixture)
	require.NoError(t, err)
	network := &fakeXNetwork{posts: map[string]string{}, jpegBytes: jpegBytes}
	if postJSON != "" {
		network.posts[xPostID] = postJSON
	}
	handler.postImageTransport = network
	return logPath, network
}

// xPostJSON builds the embed endpoint's answer for a post.
func xPostJSON(t *testing.T, fields map[string]any) string {
	t.Helper()
	post := map[string]any{
		"__typename": "Tweet",
		"id_str":     xPostID,
		"lang":       "en",
		"user":       map[string]any{"screen_name": "creator", "name": "Creator Name"},
		"entities":   map[string]any{},
	}
	for key, value := range fields {
		post[key] = value
	}
	encoded, err := json.Marshal(post)
	require.NoError(t, err)
	return string(encoded)
}

func xPhoto(url string) map[string]any {
	return map[string]any{"type": "photo", "media_url_https": url, "url": "https://t.co/photo"}
}

func storedXJob(t *testing.T, handler *Handler, jobID string) *models.TranscriptionJob {
	t.Helper()
	job, err := handler.jobRepo.FindByID(t.Context(), jobID)
	require.NoError(t, err)
	return job
}

// An X post with images is stored like an Instagram image post: completed,
// no audio, its images as frames in order, the text as the caption. yt-dlp is
// never asked: the embed endpoint already says the post has no video.
func TestAnXImagePostIsStoredAsAPost(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	handler.config.LinkImportProxy = "http://egress.example:8888"
	ytDlpLog, network := installXPost(t, handler, xPostJSON(t, map[string]any{
		"text": "Two charts on agent costs https://t.co/photo",
		"entities": map[string]any{
			"media": []map[string]any{{"url": "https://t.co/photo"}},
		},
		"mediaDetails": []map[string]any{
			xPhoto("https://pbs.twimg.com/media/first.jpg"),
			xPhoto("https://pbs.twimg.com/media/second.jpg"),
		},
	}))

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink, "external_id": "wa-x-1"})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	created := decodePostImport(t, response)
	require.Equal(t, "x", created.Source)
	require.Equal(t, "post", created.Kind)
	require.Equal(t, 2, created.ImageCount)
	require.Equal(t, string(models.StatusCompleted), created.Status)
	require.Equal(t, "Two charts on agent costs", created.Title)
	require.Nil(t, created.Error)

	job := storedXJob(t, handler, created.JobID)
	require.Equal(t, "Two charts on agent costs", *job.SourceDescription, "the media link is dropped from the text")
	require.Equal(t, "@creator", *job.SourceChannel)
	require.Equal(t, xPostLink, *job.SourceURL)
	require.Equal(t, models.VisualsReady, job.VisualsStatus)
	require.Len(t, job.Frames, 2)
	require.Equal(t, []string{"1/2", "2/2"}, []string{job.Frames[0].Label, job.Frames[1].Label})
	require.Empty(t, job.AudioPath)
	require.NotNil(t, job.ThumbnailPath)

	require.Zero(t, countCalls(t, ytDlpLog), "no yt-dlp call for a post without video")
	images := []string{}
	for _, requested := range network.urls() {
		if strings.Contains(requested, "pbs.twimg.com") {
			images = append(images, requested)
		}
	}
	require.Equal(t, []string{"https://pbs.twimg.com/media/first.jpg", "https://pbs.twimg.com/media/second.jpg"}, images)

	again := performLinkImport(t, handler, map[string]any{"url": xPostLink, "external_id": "wa-x-1"})
	require.Equal(t, http.StatusOK, again.Code)
	require.Equal(t, int64(1), countJobs(t, db))
}

// A post with only text is still captured: a completed post with its text
// and no images, so the caller gets the words.
func TestATextOnlyXPostIsStoredWithItsText(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	installXPost(t, handler, xPostJSON(t, map[string]any{
		"text": "Short take on agents https://t.co/link",
		"entities": map[string]any{
			"urls": []map[string]any{{"url": "https://t.co/link", "expanded_url": "https://example.com/agents"}},
		},
	}))

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	created := decodePostImport(t, response)
	require.Equal(t, "post", created.Kind)
	require.Equal(t, 0, created.ImageCount)
	require.Equal(t, string(models.StatusCompleted), created.Status)

	job := storedXJob(t, handler, created.JobID)
	require.Equal(t, "Short take on agents https://example.com/agents", *job.SourceDescription, "short links are expanded")
	require.Empty(t, job.VisualsStatus, "no images, no visuals")
	require.Empty(t, job.Frames)
}

// A long post's full text comes from note_tweet; "text" is cut short.
func TestALongXPostKeepsItsFullText(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	longText := "First line of a long post\n\n" + strings.Repeat("More words. ", 40)
	installXPost(t, handler, xPostJSON(t, map[string]any{
		"text":       "First line of a long post…",
		"note_tweet": map[string]any{"note_tweet_results": map[string]any{"result": map[string]any{"text": longText}}},
	}))

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	job := storedXJob(t, handler, decodePostImport(t, response).JobID)
	require.Equal(t, strings.TrimSpace(longText), *job.SourceDescription)
	require.Equal(t, "First line of a long post", *job.Title)
}

// An X Article shows only its title, opening and cover to a logged-out
// visitor. Those are kept, and the caption says the rest needs a login.
func TestAnXArticleKeepsWhatIsPublic(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	_, network := installXPost(t, handler, xPostJSON(t, map[string]any{
		"text": "https://t.co/ga9JkodrJ8",
		"entities": map[string]any{
			"urls": []map[string]any{{"url": "https://t.co/ga9JkodrJ8", "expanded_url": "https://x.com/i/article/2117967204431925248"}},
		},
		"article": map[string]any{
			"rest_id":      "2117967204431925248",
			"title":        "5 Nights, $359 In: The Bot Desk I Run From My Phone",
			"preview_text": "Five nights, five fresh starts. Five mornings later the stacks added up.",
			"cover_media": map[string]any{"media_info": map[string]any{
				"__typename":       "ApiImage",
				"original_img_url": "https://pbs.twimg.com/media/cover.jpg",
			}},
		},
	}))

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	created := decodePostImport(t, response)
	require.Equal(t, "5 Nights, $359 In: The Bot Desk I Run From My Phone", created.Title)
	require.Equal(t, 1, created.ImageCount)

	job := storedXJob(t, handler, created.JobID)
	caption := *job.SourceDescription
	require.True(t, strings.HasPrefix(caption, "5 Nights, $359 In: The Bot Desk I Run From My Phone\n\nFive nights, five fresh starts."), caption)
	require.Contains(t, caption, "https://x.com/i/article/2117967204431925248")
	require.Contains(t, strings.ToLower(caption), "x login")
	require.Equal(t, "1/1", job.Frames[0].Label)
	require.Contains(t, network.urls(), "https://pbs.twimg.com/media/cover.jpg")

	// Callers that build a notice from the links body alone are told the job
	// holds only the public preview.
	require.NotNil(t, created.Preview)
	require.True(t, *created.Preview)
	status := decodePostImport(t, performLinkStatus(handler, created.JobID))
	require.NotNil(t, status.Preview)
	require.True(t, *status.Preview)
}

// Every other post and video is whole, so preview is false.
func TestOnlyAnXArticleIsAPreview(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	installXPost(t, handler, xPostJSON(t, map[string]any{
		"text":         "Charts",
		"mediaDetails": []map[string]any{xPhoto("https://pbs.twimg.com/media/first.jpg")},
	}))

	created := decodePostImport(t, performLinkImport(t, handler, map[string]any{"url": xPostLink}))
	require.NotNil(t, created.Preview, "preview is always present")
	require.False(t, *created.Preview)

	installFakeSocialYtDlp(t, "ig")
	reel := decodePostImport(t, performLinkImport(t, handler, map[string]any{"url": "https://www.instagram.com/reel/ABC123xyz/"}))
	require.NotNil(t, reel.Preview)
	require.False(t, *reel.Preview)
}

// A video post goes through the same path as other video links: yt-dlp
// through the egress proxy, without Instagram's cookies, titled with the
// post's text.
func TestAnXVideoPostIsDownloadedLikeOtherVideos(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	handler.config.LinkImportProxy = "http://egress.example:8888"
	installCookieFile(t, handler)
	ytDlpLog, _ := installXPost(t, handler, xPostJSON(t, map[string]any{
		"text": "Watch how the desk runs https://t.co/abc",
		"mediaDetails": []map[string]any{{
			"type":            "video",
			"media_url_https": "https://pbs.twimg.com/ext_tw_video_thumb/1/pu/img/thumb.jpg",
			"video_info":      map[string]any{"variants": []map[string]any{{"content_type": "video/mp4", "url": "https://video.twimg.com/ext_tw_video/1/pu/vid/720x1280/clip.mp4"}}},
		}},
	}))

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	created := decodePostImport(t, response)
	require.Equal(t, "x", created.Source)
	require.Equal(t, "video", created.Kind)

	calls, err := os.ReadFile(ytDlpLog)
	require.NoError(t, err)
	require.Contains(t, string(calls), "--dump-json")
	require.Contains(t, string(calls), "--proxy http://egress.example:8888")
	require.NotContains(t, string(calls), "--cookies")

	job := storedXJob(t, handler, created.JobID)
	require.NotEmpty(t, job.AudioPath)
	require.Equal(t, "@creator", *job.SourceChannel)
	require.Equal(t, "Watch how the desk runs", *job.Title)
	require.Equal(t, "Watch how the desk runs https://t.co/abc", *job.SourceDescription)
}

// A deleted, protected or withheld post is unavailable, not a failed download.
func TestAnXPostThatIsGoneIsUnavailable(t *testing.T) {
	cases := map[string]string{
		"deleted":   "",
		"tombstone": `{"__typename":"TweetTombstone","tombstone":{"text":{"text":"This Post is from an account that no longer exists."}}}`,
	}
	for name, postJSON := range cases {
		t.Run(name, func(t *testing.T) {
			handler, db, _ := newYouTubeTestHandler(t)
			createHouseProfiles(t, db)
			ytDlpLog, _ := installXPost(t, handler, postJSON)

			response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
			require.Equal(t, http.StatusUnprocessableEntity, response.Code, response.Body.String())
			require.Equal(t, "video_unavailable", decodeYouTubeError(t, response).Code)
			require.Zero(t, countJobs(t, db))
			require.Zero(t, countCalls(t, ytDlpLog))
		})
	}
}

// Image URLs come from a response off the internet, so only X's image host
// over https is fetched.
func TestAnXImageOutsideXsImageHostIsRefused(t *testing.T) {
	handler, db, uploadDir := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	_, network := installXPost(t, handler, xPostJSON(t, map[string]any{
		"text":         "Charts",
		"mediaDetails": []map[string]any{xPhoto("https://pbs.twimg.com/media/first.jpg"), xPhoto("https://internal.example/second.jpg")},
	}))

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusBadGateway, response.Code, response.Body.String())
	require.Equal(t, "download_failed", decodeYouTubeError(t, response).Code)
	for _, requested := range network.urls() {
		require.NotContains(t, requested, "internal.example")
	}
	require.Zero(t, countJobs(t, db))
	require.NoDirExists(t, filepath.Join(uploadDir, "visuals"))
}

// The import dialog previews and imports an X post too.
func TestTheDialogPreviewsAndImportsAnXPost(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	_, network := installXPost(t, handler, xPostJSON(t, map[string]any{
		"text":         "Two charts on agent costs",
		"mediaDetails": []map[string]any{xPhoto("https://pbs.twimg.com/media/first.jpg")},
	}))

	preview := performPreviewRequest(t, handler, xPostLink)
	require.Equal(t, http.StatusOK, preview.Code, preview.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(preview.Body.Bytes(), &body))
	require.Equal(t, "post", body["kind"])
	require.Equal(t, float64(1), body["image_count"])
	require.Equal(t, "Two charts on agent costs", body["title"])
	require.Equal(t, "@creator", body["channel"])
	for _, requested := range network.urls() {
		require.NotContains(t, requested, "pbs.twimg.com", "the preview downloads no images")
	}

	var english models.TranscriptionProfile
	require.NoError(t, db.Where("language = ?", "en").First(&english).Error)
	imported := performYouTubeRequest(t, handler, map[string]any{"url": xPostLink, "profile_id": english.ID})
	require.Equal(t, http.StatusOK, imported.Code, imported.Body.String())
	var stored models.TranscriptionJob
	require.NoError(t, db.First(&stored).Error)
	require.Equal(t, "x", stored.Source)
	require.Equal(t, "post", *stored.LinkKind)
}

// Rebuilding an X post's visuals fetches the post again and keeps it completed.
func TestAnXPostsVisualsRebuild(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	installXPost(t, handler, xPostJSON(t, map[string]any{
		"text":         "Charts",
		"mediaDetails": []map[string]any{xPhoto("https://pbs.twimg.com/media/first.jpg")},
	}))
	created := decodePostImport(t, performLinkImport(t, handler, map[string]any{"url": xPostLink}))

	job := storedXJob(t, handler, created.JobID)
	handler.rebuildPostVisuals(t.Context(), job)
	rebuilt := storedXJob(t, handler, created.JobID)
	require.Equal(t, models.VisualsReady, rebuilt.VisualsStatus)
	require.Len(t, rebuilt.Frames, 1)
	require.Equal(t, models.StatusCompleted, rebuilt.Status)
}
