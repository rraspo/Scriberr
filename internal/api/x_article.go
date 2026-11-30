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
	// xGraphQLEndpoint is X's logged-in articleReaderModeByTweetIdQuery. The
	// persisted query id and the variables come from X's web client bundle (the
	// query TweetResultByRestId answers only an Article summary). When X retires
	// the id, the import falls back to the public preview and logs the answer's
	// key paths.
	xGraphQLEndpoint = "https://api.x.com/graphql/pw4dh6z41OoeGo9RF_AtlA/articleReaderModeByTweetIdQuery"
	// xWebBearer is the public bearer token of X's web client.
	xWebBearer = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA"
	xBrowserUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"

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
		} `json:"tweet_result_by_rest_id"`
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
			Type         string `json:"type"`
			Text         string `json:"text"`
			EntityRanges []struct {
				Key json.Number `json:"key"`
			} `json:"entity_ranges"`
		} `json:"blocks"`
		EntityMap []struct {
			Key   json.Number `json:"key"`
			Value struct {
				Data struct {
					Markdown string `json:"markdown"`
				} `json:"data"`
			} `json:"value"`
		} `json:"entity_map"`
	} `json:"content_state"`
	CoverMediaResults struct {
		Result xArticleMedia `json:"result"`
	} `json:"cover_media_results"`
	CoverMedia    xArticleMedia   `json:"cover_media"`
	MediaEntities []xArticleMedia `json:"media_entities"`
}

type xArticleMedia struct {
	MediaInfo struct {
		OriginalImgURL string `json:"original_img_url"`
	} `json:"media_info"`
}

// body is the Article's content blocks in order, with each atomic block that
// points at a markdown entity (a table) replaced by that markdown; plain_text
// omits those entities. Without usable blocks it is the plain text.
func (article *xFullArticle) body() string {
	markdownByKey := map[string]string{}
	for _, entity := range article.ContentState.EntityMap {
		if markdown := strings.TrimSpace(entity.Value.Data.Markdown); markdown != "" {
			markdownByKey[entity.Key.String()] = markdown
		}
	}
	var paragraphs []string
	for _, block := range article.ContentState.Blocks {
		text := strings.TrimSpace(block.Text)
		if block.Type == "atomic" {
			for _, entityRange := range block.EntityRanges {
				if markdown, ok := markdownByKey[entityRange.Key.String()]; ok {
					text = markdown
					break
				}
			}
		}
		if text != "" {
			paragraphs = append(paragraphs, text)
		}
	}
	if len(paragraphs) > 0 {
		return strings.Join(paragraphs, "\n\n")
	}
	return strings.TrimSpace(article.PlainText)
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
	add(article.CoverMediaResults.Result.MediaInfo.OriginalImgURL)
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
	variables, _ := json.Marshal(map[string]any{
		"restId": tweetID,
		"__relay_internal__pv__xclientsfeaturesappviewerisloggedinrelayprovider": true,
		"__relay_internal__pv__replydownvoteenabledrelayprovider":                false,
	})
	query := url.Values{"variables": {string(variables)}}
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
	request.Header.Set("Content-Type", "application/json")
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
	if len(article.imageURLs()) == 0 {
		var decoded any
		_ = json.Unmarshal(body, &decoded)
		logger.Warn("X article read in full but no images found; key paths follow",
			"key_paths", strings.Join(jsonKeyPaths(articleNode(decoded)), ","))
	}
	return article, nil
}

// articleNode returns the article result inside a decoded answer, or the whole
// answer when the path is not there, so the logged key paths are the Article's.
func articleNode(answer any) any {
	node := answer
	for _, key := range []string{"data", "tweet_result_by_rest_id", "result"} {
		object, ok := node.(map[string]any)
		if !ok {
			return answer
		}
		node = object[key]
	}
	if object, ok := node.(map[string]any); ok {
		if tweet, ok := object["tweet"].(map[string]any); ok {
			node = tweet
		}
	}
	for _, key := range []string{"article", "article_results", "result"} {
		object, ok := node.(map[string]any)
		if !ok {
			return answer
		}
		node = object[key]
	}
	if node == nil {
		return answer
	}
	return node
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
	return &instagramPost{title: strings.TrimSpace(article.Title), caption: caption, username: embed.handle(), images: images}, nil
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
