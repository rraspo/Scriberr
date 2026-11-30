package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"scriberr/pkg/logger"
)

const (
	// xGraphQLEndpoint is X's logged-in TweetResultByRestId query. The query id
	// and the feature flags below come from yt-dlp 2026.11.23's Twitter
	// extractor; bump them with YT_DLP_VERSION. A retired query id answers an
	// error status, which falls back to the public preview.
	xGraphQLEndpoint = "https://x.com/i/api/graphql/2ICDjqPd81tulZcYrtpTuQ/TweetResultByRestId"
	// xWebBearer is the public bearer token of X's web client, as yt-dlp uses.
	xWebBearer = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA"
	xBrowserUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"

	xGraphQLFeatures = `{"creator_subscriptions_tweet_preview_api_enabled":true,"tweetypie_unmention_optimization_enabled":true,"responsive_web_edit_tweet_api_enabled":true,"graphql_is_translatable_rweb_tweet_is_translatable_enabled":true,"view_counts_everywhere_api_enabled":true,"longform_notetweets_consumption_enabled":true,"responsive_web_twitter_article_tweet_consumption_enabled":true,"tweet_awards_web_tipping_enabled":false,"freedom_of_speech_not_reach_fetch_enabled":true,"standardized_nudges_misinfo":true,"tweet_with_visibility_results_prefer_gql_limited_actions_policy_enabled":true,"longform_notetweets_rich_text_read_enabled":true,"longform_notetweets_inline_media_enabled":true,"responsive_web_graphql_exclude_directive_enabled":true,"verified_phone_label_enabled":false,"responsive_web_media_download_video_enabled":false,"responsive_web_graphql_skip_user_profile_image_extensions_enabled":false,"responsive_web_graphql_timeline_navigation_enabled":true,"responsive_web_enhance_cards_enabled":false}`
	xFieldToggles    = `{"withArticleRichContentState":true,"withArticlePlainText":true}`

	maxXGraphQLBytes = 10 << 20
)

// xArticleResult is the part of the logged-in answer the import uses.
type xArticleResult struct {
	Data struct {
		TweetResult struct {
			Result struct {
				Typename string `json:"__typename"`
				Tweet    *struct {
					Article xArticleHolder `json:"article"`
				} `json:"tweet"`
				Article xArticleHolder `json:"article"`
			} `json:"result"`
		} `json:"tweetResult"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

type xArticleHolder struct {
	ArticleResults struct {
		Result *xFullArticle `json:"result"`
	} `json:"article_results"`
}

type xFullArticle struct {
	Title        string `json:"title"`
	PlainText    string `json:"plain_text"`
	ContentState struct {
		Blocks []struct {
			Text string `json:"text"`
		} `json:"blocks"`
	} `json:"content_state"`
	CoverMedia    xArticleMedia   `json:"cover_media"`
	MediaEntities []xArticleMedia `json:"media_entities"`
}

type xArticleMedia struct {
	MediaInfo struct {
		OriginalImgURL string `json:"original_img_url"`
	} `json:"media_info"`
}

// body is the Article's text: the plain text when X sends it, else its content
// blocks in order.
func (article *xFullArticle) body() string {
	if text := strings.TrimSpace(article.PlainText); text != "" {
		return text
	}
	var paragraphs []string
	for _, block := range article.ContentState.Blocks {
		if text := strings.TrimSpace(block.Text); text != "" {
			paragraphs = append(paragraphs, text)
		}
	}
	return strings.Join(paragraphs, "\n\n")
}

// imageURLs is the cover then the Article's own images, without empties or
// duplicates.
func (article *xFullArticle) imageURLs() []string {
	var urls []string
	seen := map[string]bool{}
	add := func(imageURL string) {
		if imageURL != "" && !seen[imageURL] {
			seen[imageURL] = true
			urls = append(urls, imageURL)
		}
	}
	add(article.CoverMedia.MediaInfo.OriginalImgURL)
	for _, media := range article.MediaEntities {
		add(media.MediaInfo.OriginalImgURL)
	}
	return urls
}

// xCookies are the X account's cookies from the Netscape file: the Cookie
// header value and the csrf token. Neither is ever logged.
type xCookies struct {
	header string
	csrf   string
}

// readXCookies parses the X cookie file. Without the file, or without both
// auth_token and ct0, there are no cookies and the public preview applies.
func (h *Handler) readXCookies() *xCookies {
	if h.config.LinkCookiesDir == "" {
		return nil
	}
	file, err := os.Open(filepath.Join(h.config.LinkCookiesDir, "link-cookies-x"))
	if err != nil {
		return nil
	}
	defer file.Close()

	var pairs []string
	values := map[string]string{}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		line = strings.TrimPrefix(line, "#HttpOnly_")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 7 || !isXCookieDomain(fields[0]) {
			continue
		}
		name, value := fields[5], fields[6]
		values[name] = value
		pairs = append(pairs, name+"="+value)
	}
	if values["auth_token"] == "" || values["ct0"] == "" {
		return nil
	}
	return &xCookies{header: strings.Join(pairs, "; "), csrf: values["ct0"]}
}

func isXCookieDomain(domain string) bool {
	domain = strings.ToLower(strings.TrimPrefix(domain, "."))
	for _, root := range []string{"x.com", "twitter.com"} {
		if domain == root || strings.HasSuffix(domain, "."+root) {
			return true
		}
	}
	return false
}

// fetchXArticle reads an Article in full through X's logged-in API. A refused
// session is a failure; any other trouble returns nil so the public preview is
// used. Cookie values and the URL are never logged.
func (h *Handler) fetchXArticle(ctx context.Context, tweetID string, cookies *xCookies) (*xFullArticle, *linkFailure) {
	variables, _ := json.Marshal(map[string]any{"tweetId": tweetID, "withCommunity": false, "includePromotedContent": false, "withVoice": false})
	query := url.Values{"variables": {string(variables)}, "features": {xGraphQLFeatures}, "fieldToggles": {xFieldToggles}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, xGraphQLEndpoint+"?"+query.Encode(), nil)
	if err != nil {
		logger.Warn("X article request not built; using the public preview")
		return nil, nil
	}
	request.Header.Set("Authorization", "Bearer "+xWebBearer)
	request.Header.Set("x-csrf-token", cookies.csrf)
	request.Header.Set("Cookie", cookies.header)
	request.Header.Set("x-twitter-auth-type", "OAuth2Session")
	request.Header.Set("x-twitter-active-user", "yes")
	request.Header.Set("x-twitter-client-language", "en")
	request.Header.Set("User-Agent", xBrowserUA)
	request.Header.Set("Accept", "application/json")

	response, err := h.xHTTPClient().Do(request)
	if err != nil {
		logger.Warn("X article request failed; using the public preview", "error", "network error")
		return nil, nil
	}
	defer response.Body.Close()
	expired := &linkFailure{http.StatusBadGateway, "x_cookies_expired", "The X account's login expired. Log in again, then retry."}
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return nil, expired
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxXGraphQLBytes))
	if err != nil {
		logger.Warn("X article answer unreadable; using the public preview")
		return nil, nil
	}
	var answer xArticleResult
	if err := json.Unmarshal(body, &answer); err != nil {
		logger.Warn("X article answer not JSON; using the public preview", "status", response.StatusCode)
		return nil, nil
	}
	for _, apiError := range answer.Errors {
		message := strings.ToLower(apiError.Message)
		for _, marker := range []string{"could not authenticate", "not authorized", "csrf"} {
			if strings.Contains(message, marker) {
				return nil, expired
			}
		}
	}
	if response.StatusCode != http.StatusOK {
		logger.Warn("X article query refused; using the public preview", "status", response.StatusCode)
		return nil, nil
	}
	result := answer.Data.TweetResult.Result
	holder := result.Article
	if result.Typename == "TweetWithVisibilityResults" && result.Tweet != nil {
		holder = result.Tweet.Article
	}
	article := holder.ArticleResults.Result
	if article == nil || article.body() == "" {
		var decoded any
		_ = json.Unmarshal(body, &decoded)
		logger.Warn("X article answer had no article text; using the public preview",
			"key_paths", strings.Join(jsonKeyPaths(decoded), ","))
		return nil, nil
	}
	return article, nil
}

// xPostFromEmbed builds the post for an embed answer. An Article with the X
// cookies available is read in full; everything else is the public preview.
func (h *Handler) xPostFromEmbed(ctx context.Context, embed *xEmbedPost) (*instagramPost, *linkFailure) {
	if embed.Article == nil {
		return embed.toPost(), nil
	}
	cookies := h.readXCookies()
	if cookies == nil {
		return embed.toPost(), nil
	}
	article, failure := h.fetchXArticle(ctx, embed.id, cookies)
	if failure != nil {
		return nil, failure
	}
	if article == nil {
		return embed.toPost(), nil
	}
	caption := strings.TrimSpace(article.Title) + "\n\n" + article.body()
	if text := embed.text(); text != "" {
		caption = text + "\n\n" + caption
	}
	imageURLs := article.imageURLs()
	images := make([]postImage, 0, len(imageURLs))
	for position, imageURL := range imageURLs {
		images = append(images, postImage{url: imageURL, label: fmt.Sprintf("%d/%d", position+1, len(imageURLs))})
	}
	return &instagramPost{caption: caption, username: embed.handle(), images: images}, nil
}

// maxLoggedKeyPaths bounds the key paths written to one log line.
const maxLoggedKeyPaths = 400

// jsonKeyPaths lists every key path of decoded JSON, dot-joined, with arrays
// as "[]" and the keys of all array items merged. It exists to diagnose X
// moving the Article body: it returns keys only and never a value, so nothing
// the account's answer contains can reach a log.
func jsonKeyPaths(node any) []string {
	seen := map[string]struct{}{}
	var walk func(node any, path string)
	walk = func(node any, path string) {
		switch typed := node.(type) {
		case map[string]any:
			for key, child := range typed {
				childPath := key
				if path != "" {
					childPath = path + "." + key
				}
				seen[childPath] = struct{}{}
				walk(child, childPath)
			}
		case []any:
			itemPath := path + "[]"
			if path != "" {
				seen[itemPath] = struct{}{}
			}
			for _, child := range typed {
				walk(child, itemPath)
			}
		}
	}
	walk(node, "")
	paths := make([]string, 0, len(seen))
	for path := range seen {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	if len(paths) > maxLoggedKeyPaths {
		paths = paths[:maxLoggedKeyPaths]
	}
	return paths
}
