package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const syntheticXCookies = "# Netscape HTTP Cookie File\n" +
	".x.com\tTRUE\t/\tTRUE\t0\tauth_token\tsynthetic-auth\n" +
	".x.com\tTRUE\t/\tTRUE\t0\tct0\tsynthetic-ct0\n" +
	".instagram.com\tTRUE\t/\tTRUE\t0\tsessionid\tnot-for-x\n"

// installXCookieFile gives the handler a read-only X cookie file the way the
// cookie directory mounts it, and returns its path.
func installXCookieFile(t *testing.T, handler *Handler) string {
	t.Helper()
	secretsDir := t.TempDir()
	handler.config.LinkCookiesDir = secretsDir
	cookiePath := filepath.Join(secretsDir, "link-cookies-x")
	require.NoError(t, os.WriteFile(cookiePath, []byte(syntheticXCookies), 0o400))
	return cookiePath
}

// kocerArticleEmbed is the embed endpoint's answer for an Article post: only
// its title, opening and cover.
func kocerArticleEmbed(t *testing.T) string {
	return xPostJSON(t, map[string]any{
		"text": "https://t.co/ga9JkodrJ8",
		"entities": map[string]any{
			"urls": []map[string]any{{"url": "https://t.co/ga9JkodrJ8", "expanded_url": "https://x.com/i/article/2117967204431925248"}},
		},
		"article": map[string]any{
			"rest_id":      "2117967204431925248",
			"title":        "5 Nights, $359 In: The Bot Desk I Run From My Phone",
			"preview_text": "Five nights, five fresh starts.",
			"cover_media": map[string]any{"media_info": map[string]any{
				"__typename":       "ApiImage",
				"original_img_url": "https://pbs.twimg.com/media/cover.jpg",
			}},
		},
	})
}

// articleGraphQL builds the logged-in GraphQL answer for the post, with the
// Article result as given. wrapped nests it the way X answers for posts with
// visibility rules (TweetWithVisibilityResults).
func articleGraphQL(t *testing.T, article map[string]any, wrapped bool) string {
	t.Helper()
	tweet := map[string]any{
		"__typename": "Tweet",
		"rest_id":    xPostID,
		"article":    map[string]any{"article_results": map[string]any{"result": article}},
	}
	result := tweet
	if wrapped {
		result = map[string]any{"__typename": "TweetWithVisibilityResults", "tweet": tweet}
	}
	encoded, err := json.Marshal(map[string]any{"data": map[string]any{"tweet_result_by_rest_id": map[string]any{"result": result}}})
	require.NoError(t, err)
	return string(encoded)
}

const fullArticleBody = "Five nights, five fresh starts.\n\nBot one: the prompt\nYou are a desk trader...\n\nBot two: the prompt\nWatch the order book..."

func fullArticle() map[string]any {
	return map[string]any{
		"rest_id":      "2117967204431925248",
		"title":        "5 Nights, $359 In: The Bot Desk I Run From My Phone",
		"preview_text": "Five nights, five fresh starts.",
		"plain_text":   fullArticleBody,
		"cover_media": map[string]any{"media_info": map[string]any{
			"original_img_url": "https://pbs.twimg.com/media/cover.jpg",
		}},
		"media_entities": []map[string]any{
			{"media_info": map[string]any{"original_img_url": "https://pbs.twimg.com/media/inline-one.jpg"}},
		},
	}
}

// With the X account's cookies, an Article is read in full through X's
// logged-in API: the whole body as the caption, the cover and the Article's
// own images as frames, and no preview flag.
func TestAnXArticleImportsInFullWithCookies(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	ytDlpLog, network := installXPost(t, handler, kocerArticleEmbed(t))
	network.graphqlBody = articleGraphQL(t, fullArticle(), false)
	cookiePath := installXCookieFile(t, handler)

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	created := decodePostImport(t, response)
	require.Equal(t, "post", created.Kind)
	require.NotNil(t, created.Preview)
	require.False(t, *created.Preview, "the Article is whole")
	require.Equal(t, 2, created.ImageCount)
	require.Equal(t, "5 Nights, $359 In: The Bot Desk I Run From My Phone", created.Title)

	job := storedXJob(t, handler, created.JobID)
	require.Equal(t, "5 Nights, $359 In: The Bot Desk I Run From My Phone\n\n"+fullArticleBody, *job.SourceDescription)
	require.NotContains(t, *job.SourceDescription, "needs an X login")
	require.Equal(t, []string{"1/2", "2/2"}, []string{job.Frames[0].Label, job.Frames[1].Label})
	require.Contains(t, network.urls(), "https://pbs.twimg.com/media/cover.jpg")
	require.Contains(t, network.urls(), "https://pbs.twimg.com/media/inline-one.jpg")
	require.Zero(t, countCalls(t, ytDlpLog))

	require.Len(t, network.graphqlRequests, 1)
	request := network.graphqlRequests[0]
	require.Equal(t, "https", request.URL.Scheme)
	require.Equal(t, "api.x.com", request.URL.Host)
	require.True(t, strings.HasSuffix(request.URL.Path, "/articleReaderModeByTweetIdQuery"), request.URL.Path)
	require.Equal(t, http.MethodGet, request.Method)
	require.True(t, strings.HasPrefix(request.Header.Get("Authorization"), "Bearer "))
	require.Equal(t, "OAuth2Session", request.Header.Get("x-twitter-auth-type"))
	require.Equal(t, "synthetic-ct0", request.Header.Get("x-csrf-token"))
	cookieHeader := request.Header.Get("Cookie")
	require.Contains(t, cookieHeader, "auth_token=synthetic-auth")
	require.Contains(t, cookieHeader, "ct0=synthetic-ct0")
	require.NotContains(t, cookieHeader, "not-for-x", "only X's own cookies are sent")
	var variables map[string]any
	require.NoError(t, json.Unmarshal([]byte(request.URL.Query().Get("variables")), &variables))
	require.Equal(t, xPostID, variables["restId"])
	require.Equal(t, true, variables["__relay_internal__pv__xclientsfeaturesappviewerisloggedinrelayprovider"])
	require.Contains(t, variables, "__relay_internal__pv__replydownvoteenabledrelayprovider")

	secret, err := os.ReadFile(cookiePath)
	require.NoError(t, err)
	require.Equal(t, syntheticXCookies, string(secret), "the mounted secret is never written")
}

// When the answer carries no plain text, the body is the Article's content
// blocks in order; a wrapped result is read the same way.
func TestAnXArticleBodyFallsBackToItsContentBlocks(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	_, network := installXPost(t, handler, kocerArticleEmbed(t))
	article := fullArticle()
	delete(article, "plain_text")
	article["content_state"] = map[string]any{"blocks": []map[string]any{
		{"type": "header-two", "text": "Bot one"},
		{"type": "unstyled", "text": "You are a desk trader..."},
		{"type": "atomic", "text": " "},
		{"type": "unstyled", "text": "Watch the order book..."},
	}}
	network.graphqlBody = articleGraphQL(t, article, true)
	installXCookieFile(t, handler)

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	job := storedXJob(t, handler, decodePostImport(t, response).JobID)
	require.Equal(t, "5 Nights, $359 In: The Bot Desk I Run From My Phone\n\nBot one\n\nYou are a desk trader...\n\nWatch the order book...", *job.SourceDescription)
}

// X refusing the account's session means its login expired.
func TestAnXArticleWithRefusedCookiesSaysTheyExpired(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
	}{
		"unauthorized":   {http.StatusUnauthorized, `{"errors":[{"code":32,"message":"Could not authenticate you."}]}`},
		"forbidden":      {http.StatusForbidden, `{"errors":[{"code":353,"message":"This request requires a matching csrf cookie and header."}]}`},
		"not authorized": {http.StatusOK, `{"errors":[{"message":"Authorization: Not authorized to view this resource."}]}`},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			handler, db, _ := newYouTubeTestHandler(t)
			createHouseProfiles(t, db)
			_, network := installXPost(t, handler, kocerArticleEmbed(t))
			network.graphqlStatus = testCase.status
			network.graphqlBody = testCase.body
			installXCookieFile(t, handler)

			response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
			require.Equal(t, http.StatusBadGateway, response.Code, response.Body.String())
			body := decodeYouTubeError(t, response)
			require.Equal(t, "x_cookies_expired", body.Code)
			require.Contains(t, strings.ToLower(body.Error), "expired")
			require.Zero(t, countJobs(t, db))
		})
	}
}

// Any other trouble with the logged-in API (X retiring the query, an answer
// without the Article) still imports the public preview, flagged as such.
func TestAnXArticleFallsBackToThePreviewWhenTheAPIDrifts(t *testing.T) {
	cases := map[string]struct {
		status int
		body   string
	}{
		"query retired": {http.StatusNotFound, `{"errors":[{"message":"Query not found"}]}`},
		"no article":    {http.StatusOK, `{"data":{"tweet_result_by_rest_id":{"result":{"__typename":"Tweet","rest_id":"` + xPostID + `"}}}}`},
		"summary only":  {http.StatusOK, `{"data":{"tweet_result_by_rest_id":{"result":{"__typename":"Tweet","article":{"article":{"title":"T","preview_text":"P"}}}}}}`},
		"unreadable":    {http.StatusOK, `not json`},
		"empty article": {http.StatusOK, `{"data":{"tweet_result_by_rest_id":{"result":{"__typename":"Tweet","article":{"article_results":{"result":{"title":"T"}}}}}}}`},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			handler, db, _ := newYouTubeTestHandler(t)
			createHouseProfiles(t, db)
			_, network := installXPost(t, handler, kocerArticleEmbed(t))
			network.graphqlStatus = testCase.status
			network.graphqlBody = testCase.body
			installXCookieFile(t, handler)

			response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
			require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
			created := decodePostImport(t, response)
			require.NotNil(t, created.Preview)
			require.True(t, *created.Preview)
			job := storedXJob(t, handler, created.JobID)
			require.Contains(t, *job.SourceDescription, "needs an X login")
		})
	}
}

// Without the cookie file X's logged-in API is never called.
func TestWithoutXCookiesTheLoggedInAPIIsNeverCalled(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	_, network := installXPost(t, handler, kocerArticleEmbed(t))
	network.graphqlBody = articleGraphQL(t, fullArticle(), false)
	handler.config.LinkCookiesDir = t.TempDir()

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	require.Empty(t, network.graphqlRequests)
	require.True(t, *decodePostImport(t, response).Preview)
}

// Posts that are not Articles need no logged-in call even with cookies.
func TestAnXImagePostNeedsNoLoggedInCall(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	_, network := installXPost(t, handler, xPostJSON(t, map[string]any{
		"text":         "Charts",
		"mediaDetails": []map[string]any{xPhoto("https://pbs.twimg.com/media/first.jpg")},
	}))
	installXCookieFile(t, handler)

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	require.Empty(t, network.graphqlRequests)
}

// An X video's yt-dlp calls carry a private copy of the X cookie file, never
// the Instagram one.
func TestAnXVideoDownloadUsesTheXCookies(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	ytDlpLog, _ := installXPost(t, handler, xPostJSON(t, map[string]any{
		"text":         "Watch how the desk runs",
		"mediaDetails": []map[string]any{{"type": "video", "media_url_https": "https://pbs.twimg.com/thumb.jpg"}},
	}))
	seenPath := installCookieRecorder(t)
	cookiePath := installXCookieFile(t, handler)

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	copies := cookieCopies(t, seenPath)
	require.Len(t, copies, countCalls(t, ytDlpLog))
	require.NotEmpty(t, copies)
	for _, copyPath := range copies {
		require.NotEqual(t, cookiePath, copyPath)
		require.NoFileExists(t, copyPath)
	}
	seen, err := os.ReadFile(seenPath)
	require.NoError(t, err)
	require.Contains(t, string(seen), "synthetic-auth")
}

// The dialog preview of an Article with cookies reads it in full too, so the
// title it shows is the Article's.
func TestTheDialogPreviewReadsTheFullArticle(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	_, network := installXPost(t, handler, kocerArticleEmbed(t))
	network.graphqlBody = articleGraphQL(t, fullArticle(), false)
	installXCookieFile(t, handler)

	preview := performPreviewRequest(t, handler, xPostLink)
	require.Equal(t, http.StatusOK, preview.Code, preview.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(preview.Body.Bytes(), &body))
	require.Equal(t, "post", body["kind"])
	require.Equal(t, float64(2), body["image_count"])
}

// X's embed endpoint, its logged-in API and its images go through the egress
// proxy, so the account's session is always used from the same address.
func TestXRequestsGoThroughTheProxy(t *testing.T) {
	handler, _, _ := newYouTubeTestHandler(t)
	handler.config.LinkImportProxy = "http://egress.example:8888"
	client := handler.xHTTPClient()
	transport, ok := client.Transport.(*http.Transport)
	require.True(t, ok)
	for _, target := range []string{
		"https://cdn.syndication.twimg.com/tweet-result?id=1",
		"https://api.x.com/graphql/query/articleReaderModeByTweetIdQuery",
		"https://pbs.twimg.com/media/first.jpg",
	} {
		request, err := http.NewRequest(http.MethodGet, target, nil)
		require.NoError(t, err)
		proxyURL, err := transport.Proxy(request)
		require.NoError(t, err)
		require.Equal(t, "http://egress.example:8888", proxyURL.String(), target)
	}
	require.NotZero(t, client.Timeout)
}

// X keeps an Article's tables as markdown entities on atomic blocks, which
// plain_text leaves out, so the body is built from the content blocks with
// each table in place; the cover comes from cover_media_results.
func TestAnXArticleKeepsItsTablesAndCover(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	_, network := installXPost(t, handler, kocerArticleEmbed(t))
	table := "| Night | In | Out |\n| --- | --- | --- |\n| 1 | $80 | $1,234 |"
	article := map[string]any{
		"rest_id":    "2117967204431925248",
		"title":      "5 Nights, $359 In: The Bot Desk I Run From My Phone",
		"plain_text": "Five nights.\nThe results:\nThat is all.",
		"cover_media_results": map[string]any{"result": map[string]any{"media_info": map[string]any{
			"original_img_url": "https://pbs.twimg.com/media/cover-full.jpg",
		}}},
		"content_state": map[string]any{
			"blocks": []map[string]any{
				{"type": "unstyled", "text": "Five nights.", "entity_ranges": []any{}},
				{"type": "unstyled", "text": "The results:", "entity_ranges": []any{}},
				{"type": "atomic", "text": " ", "entity_ranges": []map[string]any{{"key": 0, "offset": 0, "length": 1}}},
				{"type": "unstyled", "text": "That is all.", "entity_ranges": []any{}},
			},
			"entity_map": []map[string]any{
				{"key": "0", "value": map[string]any{"type": "MARKDOWN", "data": map[string]any{"markdown": table}}},
			},
		},
	}
	network.graphqlBody = articleGraphQL(t, article, false)
	installXCookieFile(t, handler)

	response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	created := decodePostImport(t, response)
	require.False(t, *created.Preview)
	require.Equal(t, 1, created.ImageCount)
	job := storedXJob(t, handler, created.JobID)
	require.Equal(t, "5 Nights, $359 In: The Bot Desk I Run From My Phone\n\nFive nights.\n\nThe results:\n\n"+table+"\n\nThat is all.", *job.SourceDescription)
	require.Contains(t, network.urls(), "https://pbs.twimg.com/media/cover-full.jpg")
}

// An Article's own title is its title, kept whole: caption titles are cut at
// maxCaptionTitleRunes, but X Article titles are written as titles.
func TestAnXArticleKeepsItsWholeTitle(t *testing.T) {
	longTitle := "5 Nights, $359 In, $20,589 Out: The 4-Bot Grok Desk I Run From My Phone (Full Prompts)"
	require.Greater(t, len([]rune(longTitle)), maxCaptionTitleRunes)
	for _, withCookies := range []bool{false, true} {
		t.Run(fmt.Sprintf("cookies=%v", withCookies), func(t *testing.T) {
			handler, db, _ := newYouTubeTestHandler(t)
			createHouseProfiles(t, db)
			embed := xPostJSON(t, map[string]any{
				"text": "https://t.co/ga9JkodrJ8",
				"article": map[string]any{
					"rest_id":      "2117967204431925248",
					"title":        longTitle,
					"preview_text": "Five nights, five fresh starts.",
				},
			})
			_, network := installXPost(t, handler, embed)
			if withCookies {
				article := fullArticle()
				article["title"] = longTitle
				network.graphqlBody = articleGraphQL(t, article, false)
				installXCookieFile(t, handler)
			} else {
				handler.config.LinkCookiesDir = t.TempDir()
			}

			response := performLinkImport(t, handler, map[string]any{"url": xPostLink})
			require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
			require.Equal(t, longTitle, decodePostImport(t, response).Title, "cookies: %v", withCookies)

			preview := performPreviewRequest(t, handler, xPostLink)
			var body map[string]any
			require.NoError(t, json.Unmarshal(preview.Body.Bytes(), &body))
			require.Equal(t, longTitle, body["title"])
		})
	}
}
