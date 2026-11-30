package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"scriberr/internal/models"
	"scriberr/pkg/logger"
)

const (
	defaultXPostTitle = "X post"
	xEmbedEndpoint    = "https://cdn.syndication.twimg.com/tweet-result"
	xImageHost        = "pbs.twimg.com"
	maxXEmbedBytes    = 5 << 20
	xPostUnavailable  = "This post is unavailable: it may be private or removed."
)

var (
	xStatusIDPattern  = regexp.MustCompile(`/status/([0-9]+)`)
	xShortLinkPattern = regexp.MustCompile(`\s*https?://t\.co/[A-Za-z0-9]+`)
	xArticleURLMarker = "/i/article/"
)

// xEmbedPost is the part of X's anonymous embed answer the import uses.
type xEmbedPost struct {
	Typename string `json:"__typename"`
	id       string
	Text     string `json:"text"`
	User     struct {
		ScreenName string `json:"screen_name"`
	} `json:"user"`
	Entities struct {
		URLs []struct {
			URL         string `json:"url"`
			ExpandedURL string `json:"expanded_url"`
		} `json:"urls"`
		Media []struct {
			URL string `json:"url"`
		} `json:"media"`
	} `json:"entities"`
	MediaDetails []struct {
		Type          string `json:"type"`
		MediaURLHTTPS string `json:"media_url_https"`
	} `json:"mediaDetails"`
	NoteTweet struct {
		Results struct {
			Result struct {
				Text string `json:"text"`
			} `json:"result"`
		} `json:"note_tweet_results"`
	} `json:"note_tweet"`
	Article *struct {
		RestID      string `json:"rest_id"`
		Title       string `json:"title"`
		PreviewText string `json:"preview_text"`
		CoverMedia  struct {
			MediaInfo struct {
				OriginalImgURL string `json:"original_img_url"`
			} `json:"media_info"`
		} `json:"cover_media"`
	} `json:"article"`
}

// isXImageHost accepts only X's image host over https: the URLs come from a
// response fetched off the internet.
func isXImageHost(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	return err == nil && parsed.Scheme == "https" && strings.EqualFold(parsed.Hostname(), xImageHost)
}

// hasVideo reports whether the post carries a video or an animated GIF, which
// yt-dlp downloads like any other video link.
func (post *xEmbedPost) hasVideo() bool {
	for _, media := range post.MediaDetails {
		if media.Type == "video" || media.Type == "animated_gif" {
			return true
		}
	}
	return false
}

func (post *xEmbedPost) handle() string {
	return strings.TrimSpace(post.User.ScreenName)
}

// fetchXEmbed asks X's anonymous embed endpoint about a post. The endpoint does
// not validate its token parameter today, so any value works. The URL is never
// logged. A deleted, protected or withheld post is unavailable.
func (h *Handler) fetchXEmbed(ctx context.Context, link string) (*xEmbedPost, *linkFailure) {
	unavailable := &linkFailure{http.StatusUnprocessableEntity, "video_unavailable", xPostUnavailable}
	parsed, err := url.Parse(link)
	if err != nil {
		return nil, &linkFailure{http.StatusBadRequest, "invalid_url", unsupportedLinkMessage}
	}
	match := xStatusIDPattern.FindStringSubmatch(parsed.Path)
	if match == nil {
		return nil, &linkFailure{http.StatusBadRequest, "invalid_url", unsupportedLinkMessage}
	}

	query := url.Values{"id": {match[1]}, "lang": {"en"}, "token": {"a"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, xEmbedEndpoint+"?"+query.Encode(), nil)
	if err != nil {
		return nil, &linkFailure{http.StatusBadGateway, "download_failed", "The X post could not be fetched. Try again later."}
	}
	response, err := h.xHTTPClient().Do(request)
	if err != nil {
		logger.Warn("X embed request failed", "error", "network error")
		return nil, &linkFailure{http.StatusBadGateway, "download_failed", "The X post could not be fetched. Try again later."}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, unavailable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxXEmbedBytes))
	if err != nil {
		return nil, &linkFailure{http.StatusBadGateway, "download_failed", "The X post could not be fetched. Try again later."}
	}
	var post xEmbedPost
	if err := json.Unmarshal(body, &post); err != nil || post.Typename != "Tweet" {
		return nil, unavailable
	}
	post.id = match[1]
	return &post, nil
}

// xHTTPClient is the client for X's embed endpoint and logged-in API: tests
// replace the transport, otherwise the egress proxy applies when configured, so
// the account's session is always used from the same address.
func (h *Handler) xHTTPClient() *http.Client {
	transport := h.postImageTransport
	if transport == nil {
		realTransport := &http.Transport{}
		if h.config.LinkImportProxy != "" {
			if proxyURL, err := url.Parse(h.config.LinkImportProxy); err == nil {
				realTransport.Proxy = http.ProxyURL(proxyURL)
			}
		}
		transport = realTransport
	}
	return &http.Client{Transport: transport, Timeout: postImageTimeout}
}

// fetchXPost reads an X post as a post without video: its caption, author and
// images in order.
func (h *Handler) fetchXPost(ctx context.Context, link string) (*instagramPost, *linkFailure) {
	embed, failure := h.fetchXEmbed(ctx, link)
	if failure != nil {
		return nil, failure
	}
	return h.xPostFromEmbed(ctx, embed)
}

// toPost turns the embed answer into the shared post shape.
func (post *xEmbedPost) toPost() *instagramPost {
	var imageURLs []string
	if post.Article != nil && post.Article.CoverMedia.MediaInfo.OriginalImgURL != "" {
		imageURLs = append(imageURLs, post.Article.CoverMedia.MediaInfo.OriginalImgURL)
	}
	for _, media := range post.MediaDetails {
		if media.Type == "photo" {
			imageURLs = append(imageURLs, media.MediaURLHTTPS)
		}
	}
	images := make([]postImage, 0, len(imageURLs))
	for position, imageURL := range imageURLs {
		images = append(images, postImage{url: imageURL, label: fmt.Sprintf("%d/%d", position+1, len(imageURLs))})
	}
	title := ""
	if post.Article != nil {
		title = strings.TrimSpace(post.Article.Title)
	}
	return &instagramPost{title: title, caption: post.caption(), username: post.handle(), images: images}
}

// caption is the post's full text with short links expanded and media links
// removed. An Article shows only its title, opening and cover to a logged-out
// visitor, so those become the caption and say where the rest is.
func (post *xEmbedPost) caption() string {
	text := post.text()
	if post.Article == nil {
		return text
	}
	article := strings.TrimSpace(post.Article.Title) + "\n\n" + strings.TrimSpace(post.Article.PreviewText) +
		"\n\n" + xArticleNote + post.Article.RestID
	if text == "" {
		return article
	}
	return text + "\n\n" + article
}

// text is the post's own text with short links expanded, media links removed
// and, for an Article post, the Article link dropped.
func (post *xEmbedPost) text() string {
	text := post.NoteTweet.Results.Result.Text
	if text == "" {
		text = post.Text
	}
	for _, link := range post.Entities.URLs {
		replacement := link.ExpandedURL
		if post.Article != nil && strings.Contains(link.ExpandedURL, xArticleURLMarker) {
			replacement = ""
		}
		text = strings.ReplaceAll(text, link.URL, replacement)
	}
	for _, media := range post.Entities.Media {
		text = strings.ReplaceAll(text, media.URL, "")
	}
	return strings.TrimSpace(text)
}

// xArticleNote precedes the link to an X Article's full text in a stored caption;
// its presence marks a job that holds only the public preview.
const xArticleNote = "Full article (needs an X login): https://x.com/i/article/"

// importXPost stores an X post without video as a completed job.
func (h *Handler) importXPost(ctx context.Context, request linkImportRequest, jobID string, embed *xEmbedPost) (*models.TranscriptionJob, *linkFailure) {
	post, failure := h.xPostFromEmbed(ctx, embed)
	if failure != nil {
		return nil, failure
	}
	return h.storePost(ctx, request, jobID, post, defaultXPostTitle)
}

// previewXPost answers the dialog's preview for an X post without video.
func (h *Handler) previewXPost(ctx context.Context, embed *xEmbedPost) (map[string]any, *linkFailure) {
	post, failure := h.xPostFromEmbed(ctx, embed)
	if failure != nil {
		return nil, failure
	}
	return postPreview(post, defaultXPostTitle), nil
}

// xVideoTitle is a video post's text without its trailing short links.
func xVideoTitle(description string) string {
	return captionTitle(xShortLinkPattern.ReplaceAllString(description, ""))
}
