package api

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// cookieRecorderScript wraps whichever fake yt-dlp is on PATH. For every
// --cookies argument it records the path and the file's contents in
// FAKE_COOKIE_SEEN, then rewrites the file the way yt-dlp saves its cookie
// jar at exit, and hands the call on to the wrapped fake.
const cookieRecorderScript = `#!/bin/sh
previous=""
for argument in "$@"; do
  if [ "$previous" = "--cookies" ]; then
    echo "path:$argument" >> "$FAKE_COOKIE_SEEN"
    cat "$argument" >> "$FAKE_COOKIE_SEEN"
    printf 'rewritten by yt-dlp\n' > "$argument"
  fi
  previous="$argument"
done
exec "$FAKE_REAL_YTDLP" "$@"
`

const syntheticInstagramCookies = "# Netscape HTTP Cookie File\n.instagram.com\tTRUE\t/\tTRUE\t0\tsessionid\tsynthetic-session-value\n"

// installCookieFile gives the handler a read-only Instagram cookie file the
// way the compose secret mounts it, and returns its path.
func installCookieFile(t *testing.T, handler *Handler) string {
	t.Helper()
	secretsDir := t.TempDir()
	handler.config.LinkCookiesDir = secretsDir
	cookiePath := filepath.Join(secretsDir, "link-cookies-instagram")
	require.NoError(t, os.WriteFile(cookiePath, []byte(syntheticInstagramCookies), 0o400))
	return cookiePath
}

// installCookieRecorder wraps the fake yt-dlp already on PATH and returns the
// file each --cookies call is recorded in.
func installCookieRecorder(t *testing.T) string {
	t.Helper()
	realYtDlp, err := exec.LookPath("yt-dlp")
	require.NoError(t, err)
	binDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "yt-dlp"), []byte(cookieRecorderScript), 0o755))
	t.Setenv("FAKE_REAL_YTDLP", realYtDlp)
	seenPath := filepath.Join(binDir, "cookies.seen")
	t.Setenv("FAKE_COOKIE_SEEN", seenPath)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return seenPath
}

// cookieCopies returns the cookie paths yt-dlp was handed, in call order.
func cookieCopies(t *testing.T, seenPath string) []string {
	t.Helper()
	data, err := os.ReadFile(seenPath)
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	var paths []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "path:") {
			paths = append(paths, strings.TrimPrefix(line, "path:"))
		}
	}
	return paths
}

// Every yt-dlp call for an Instagram reel gets a private copy of the cookie
// file: yt-dlp rewrites its cookie jar, and the mounted secret is read-only.
// The copy carries the secret's contents and is gone once the call returns.
func TestInstagramCallsUseACopyOfTheCookieFile(t *testing.T) {
	ytDlpLog := installFakeSocialYtDlp(t, "ig")
	seenPath := installCookieRecorder(t)
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	cookiePath := installCookieFile(t, handler)

	response := performLinkImport(t, handler, map[string]any{"url": "https://www.instagram.com/reel/ABC123xyz/"})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())

	copies := cookieCopies(t, seenPath)
	require.Len(t, copies, countCalls(t, ytDlpLog), "every yt-dlp call carries --cookies")
	require.GreaterOrEqual(t, len(copies), 2, "metadata and download")
	for _, copyPath := range copies {
		require.NotEqual(t, cookiePath, copyPath, "yt-dlp never gets the mounted secret itself")
		require.NoFileExists(t, copyPath, "the copy is removed after the call")
	}
	seen, err := os.ReadFile(seenPath)
	require.NoError(t, err)
	require.Equal(t, len(copies), strings.Count(string(seen), "synthetic-session-value"), "each copy holds the secret's cookies")

	secret, err := os.ReadFile(cookiePath)
	require.NoError(t, err)
	require.Equal(t, syntheticInstagramCookies, string(secret), "the mounted secret is never written")
}

// An image post's page fetch uses the cookies too.
func TestAnImagePostPageFetchUsesTheCookies(t *testing.T) {
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	installInstagramPost(t, handler, threeImageCarousel(), true)
	seenPath := installCookieRecorder(t)
	installCookieFile(t, handler)

	response := performLinkImport(t, handler, map[string]any{"url": postLink})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	require.GreaterOrEqual(t, len(cookieCopies(t, seenPath)), 2, "metadata and page fetch")
	for _, copyPath := range cookieCopies(t, seenPath) {
		require.NoFileExists(t, copyPath)
	}
}

// Without a cookie file Instagram is fetched anonymously, as before.
func TestWithoutACookieFileInstagramStaysAnonymous(t *testing.T) {
	ytDlpLog := installFakeSocialYtDlp(t, "ig")
	handler, db, _ := newYouTubeTestHandler(t)
	createHouseProfiles(t, db)
	handler.config.LinkCookiesDir = t.TempDir()

	response := performLinkImport(t, handler, map[string]any{"url": "https://www.instagram.com/reel/ABC123xyz/"})
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	calls, err := os.ReadFile(ytDlpLog)
	require.NoError(t, err)
	require.NotContains(t, string(calls), "--cookies")
}

// Instagram's cookies never go to YouTube or TikTok.
func TestOtherSourcesNeverGetInstagramCookies(t *testing.T) {
	t.Run("youtube", func(t *testing.T) {
		ytDlpLog := installFakeYtDlp(t, "ok")
		handler, db, _ := newYouTubeTestHandler(t)
		createHouseProfiles(t, db)
		installCookieFile(t, handler)

		response := performPreviewRequest(t, handler, "https://www.youtube.com/watch?v=abc123def45")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		calls, err := os.ReadFile(ytDlpLog)
		require.NoError(t, err)
		require.NotContains(t, string(calls), "--cookies")
	})
	t.Run("tiktok", func(t *testing.T) {
		ytDlpLog := installFakeSocialYtDlp(t, "tt")
		handler, db, _ := newYouTubeTestHandler(t)
		createHouseProfiles(t, db)
		installCookieFile(t, handler)

		response := performPreviewRequest(t, handler, "https://www.tiktok.com/@creator/video/7000000000000000001")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		calls, err := os.ReadFile(ytDlpLog)
		require.NoError(t, err)
		require.NotContains(t, string(calls), "--cookies")
	})
}

// A login wall despite cookies means the account's login expired, which
// needs a different fix than a missing login.
func TestALoginWallWithCookiesSaysTheCookiesExpired(t *testing.T) {
	t.Run("reel import", func(t *testing.T) {
		installFakeSocialYtDlp(t, "ig_login")
		handler, db, _ := newYouTubeTestHandler(t)
		createHouseProfiles(t, db)
		installCookieFile(t, handler)

		response := performLinkImport(t, handler, map[string]any{"url": "https://www.instagram.com/reel/ABC123xyz/"})
		require.Equal(t, http.StatusBadGateway, response.Code, response.Body.String())
		body := decodeYouTubeError(t, response)
		require.Equal(t, "instagram_cookies_expired", body.Code)
		require.Contains(t, strings.ToLower(body.Error), "expired")
		require.Equal(t, int64(0), countJobs(t, db))
	})
	t.Run("dialog preview", func(t *testing.T) {
		installFakeSocialYtDlp(t, "ig_login")
		handler, db, _ := newYouTubeTestHandler(t)
		createHouseProfiles(t, db)
		installCookieFile(t, handler)

		response := performPreviewRequest(t, handler, "https://www.instagram.com/reel/ABC123xyz/")
		require.Equal(t, http.StatusBadGateway, response.Code, response.Body.String())
		require.Equal(t, "instagram_cookies_expired", decodeYouTubeError(t, response).Code)
	})
	t.Run("post page without media", func(t *testing.T) {
		handler, db, _ := newYouTubeTestHandler(t)
		createHouseProfiles(t, db)
		installInstagramPost(t, handler, nil, true)
		installCookieFile(t, handler)

		response := performLinkImport(t, handler, map[string]any{"url": postLink})
		require.Equal(t, http.StatusBadGateway, response.Code, response.Body.String())
		require.Equal(t, "instagram_cookies_expired", decodeYouTubeError(t, response).Code)
	})
	t.Run("no cookie file keeps login_required", func(t *testing.T) {
		installFakeSocialYtDlp(t, "ig_login")
		handler, db, _ := newYouTubeTestHandler(t)
		createHouseProfiles(t, db)
		handler.config.LinkCookiesDir = t.TempDir()

		response := performLinkImport(t, handler, map[string]any{"url": "https://www.instagram.com/reel/ABC123xyz/"})
		require.Equal(t, http.StatusBadGateway, response.Code, response.Body.String())
		require.Equal(t, "instagram_login_required", decodeYouTubeError(t, response).Code)
	})
}
