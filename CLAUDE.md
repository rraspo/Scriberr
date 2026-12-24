# Scriberr Fork Guide

## Purpose

This public fork adds parameterized remote WhisperX execution. Each profile can
select `local` or `remote` execution. Remote execution uses SSH and SFTP to
stage work on a user-configured GPU host, with automatic fallback to local
execution when the remote path is unavailable.

## Public repository hygiene

This is a public repository. Its tracked tree must never contain personal or
homelab identifiers, real private-network addresses, personal directory names,
or email addresses, including in tests, fixtures, documentation, and
placeholder copy. Use generic stand-ins such as `gpu-host.example`,
`/srv/scriberr-work`, and `10.0.0.1` only.

All remote connection parameters are configuration values. No host, address,
username, path, credential, or other connection detail may be hardcoded in the
repository.

## Branch policy

The default branch is `master` (owner decision 2026-08-04, overriding the
fork-keeps-upstream-default convention for this repo). Upstream tracking is
unaffected: pull upstream changes by rebasing or merging `upstream/main`.

`master` is exactly what the live container runs. Work commits straight to
`master` and the live image is always built from `master`; a branch or
worktree exists only for the length of a parallel task and is merged and
deleted before its change ships.

## Build baseline

The root `Makefile` defines the complete native application build:

```sh
make build
```

That target builds the two native halves with these underlying commands:

```sh
cd web/frontend && npm ci
cd web/frontend && npm run build
go build -o scriberr cmd/server/main.go
```

The frontend requires Node.js and npm. The backend requires the Go toolchain
declared by `go.mod` (Go 1.26 with the Go 1.26.12 toolchain; the image
builds with `golang:1.26-bookworm`). Do not install a
missing host toolchain as part of baseline verification.

The orchestrator verifies the standard container build from the repository
root with:

```sh
docker build -f Dockerfile .
```

Do not substitute a local Docker build when the Docker socket is unavailable.

## Deploy

- **Targets:** one container on the owner's local fleet, the owner's own transcription tool,
  running a locally built `scriberr-fork:<branch>-<short-sha>` image from a compose stack. It
  holds the owner's real transcripts and profiles. No public or hosted target; the repo
  publishes no image or release.
- **When:** shipping is part of finishing. A change is done when it runs in the local
  container, so a session builds and recreates in the same turn it verifies the change,
  without asking. Build from `master`, tagged `scriberr-fork:master-<short-sha>`.
- **Path:** local fleet, direct (no Mission Control runbook): build the image with an explicit
  traceable tag, back up the DB, edit only the `image:` lines of the stack's compose file,
  recreate. The folder-watcher sidecar is pinned to the identical tag so fork and watcher
  never skew, and runs `watch --source whatsapp` so the WhatsApp audio it uploads is told
  apart from meetings by its job `source`.
- **Hard rules:** never tag or run `latest` (a rollback must name exactly what was running).
  The runtime's Python base and uv are pinned to exact versions in the Dockerfile: the
  WhisperX environments sit on the mounted `whisperx-env` volume, and a different
  interpreter makes the startup check rebuild them (the app does not answer meanwhile, and a
  half-built WhisperX env is repaired with `uv sync --all-extras --dev` in
  `/app/whisperx-env/WhisperX` as uid 1000, then a restart). Bump them only on purpose, with
  that rebuild planned.
  Before every recreate, copy the sqlite DB with its `-wal` and `-shm` siblings into the
  stack's `backups/` folder (the bare `.db` is stale in WAL mode). The compose edit preserves
  `QUEUE_WORKERS=1`, the memory/cpu limits and all data/env/cache mounts. Secrets (HF token env
  file, remote SSH service key mounted read-only) stay out of the image and every tracked file;
  never read or print them. Rollback is restoring the previous `image:` tag and recreating.
- **Owner go required for:** credential or secret changes, and any DB change beyond an
  additive migration (dropping or rewriting columns, tables or rows).
- **Verify:** `docker inspect` shows the new tag on both containers; the root answers 200;
  `docker exec` of `env | grep QUEUE_WORKERS` prints `1`; the backup path is reported.

## Product language

User-interface copy stays in English to match upstream and keep changes
straightforward to merge in a pull request.

## Optional authentication disable mode

Set `DISABLE_AUTH` to `1` or `true` to bypass authentication and run every
request as the single admin user. This is intended only for single-user,
trusted-LAN deployments and defaults to off.

## Transcription profile execution fields

Transcription profiles store execution selection and remote SSH connection
metadata alongside their existing transcription parameters:

- `execution_mode` is text, accepts `local` or `remote`, and defaults to
  `local`. It selects where the profile's transcription workload runs.
- `remote_host` is text containing the SSH host name used for remote execution.
- `remote_port` is an integer SSH port and defaults to `22` when unset.
- `remote_user` is text containing the SSH login user.
- `remote_key_path` is text containing a filesystem path to an SSH private key.
  Profiles never store private key material.
- `remote_work_dir` is text containing the remote staging directory.
- `remote_command_prefix` is optional text prepended to each remote command and
  defaults to empty. It supports SSH servers that need an additional execution
  hop, for example `wsl -d Ubuntu --`.
- `remote_connect_timeout_seconds` is an integer connection timeout and
  defaults to `10` seconds when unset.

The profile create and update APIs require `remote_host`, `remote_user`, and
`remote_key_path` whenever `execution_mode` is `remote`.

A possible follow-up is adding a test-connection action to the transcription
profile form; it is not part of the current execution-field UI.

## Language detection for automatic uploads

A job queued by an upload's auto-transcription, with the user's default profile
and no explicit choice, carries `profile_auto_selected`. Before such a job
transcribes, `internal/langdetect` cuts its first 10 minutes to mono 16 kHz and
runs faster-whisper `small` language detection on the local CPU with VAD (three
speech windows at most). When the probability is at least 0.7, the job switches
to the profile matching that base language (non-fallback first, then default,
then oldest), and its parameters, diarization, profile name and execution
snapshot are replaced and stored before the glossary is applied. A detector
failure, a lower probability or no matching profile keeps the default profile.
An explicit start (`POST .../start`) clears the flag, so a chosen profile is
never replaced.

## Remote WhisperX transport contract

Remote WhisperX execution uses Go-native `golang.org/x/crypto/ssh` only. The
remote contract consists entirely of commands with stdin/stdout streams, so an
SFTP dependency, an `openssh-client` image addition, and Dockerfile divergence
are unnecessary. The executor reads the private key from `remote_key_path` at
job time; key material is never logged or persisted in the database.

The executor submits audio on stdin to one invocation of
`<prefix> <remote_work_dir>/scriberr-remote-job.sh`, retrieves the wrapper's
`output` directory as a tar stream from a second SSH exec, and removes
`<remote_work_dir>/jobs/<job-id>` with a third exec on every success and failure
path. Retrieved files enter the existing WhisperX output parser unchanged, and
remote stderr is written to the job's existing `transcription.log`.

A non-blank `initial_prompt` reaches whisperx's `--initial_prompt` on every
path: the local adapter passes it as an exec argument, and the remote command
adds `--initial-prompt-b64 <text>` encoded as base64url without padding, so it
crosses `cmd.exe`, `wsl` and bash with no quoting. Every GPU host's wrapper
must accept that flag (it rejects unknown flags with exit 2, which fails the
job without fallback), so update the wrappers before an image that sends a new
flag.

When `SCRIBERR_GLOSSARY_FILE` names a readable, non-blank file
(`internal/glossary`), its trimmed text, cut to 600 runes on a word boundary,
is appended after the job's own prompt (separated by a space) when a job
starts processing, and the result is stored in the job's `initial_prompt`. It
is applied again to a fallback profile's prompt, never twice to one prompt,
and the file is re-read for every job because an external runner rewrites it.
A missing or blank file changes nothing.

Host-key verification uses the first conventional known-hosts file available:
`~/.ssh/known_hosts`, then `/etc/ssh/ssh_known_hosts`. When neither exists, the
initial implementation uses `ssh.InsecureIgnoreHostKey`; this is an explicit
single-user LAN deployment trade-off that avoids requiring new configuration
before a host-key management UI or setting exists.

Remote execution moves to the next tier only when the remote service is
unavailable: connection refusal, host lookup failure, SSH authentication
failure, connection timeout, a missing remote wrapper (exit status 127), or
a busy card (exit status 5: the wrapper found no room on a shared GPU within
its wait limit, reason `remote GPU busy`). Once a wrapper runs, its job-level
exit statuses 2, 3, and 4 fail the job without further fallback so
configuration and transcription errors stay visible. Closing the SSH
connection does not stop a wrapper, so a cancelled run first runs
`pkill -f -- '[<first char>]<rest of run ID>'` on the host (the bracket keeps
pkill from matching its own shell), then removes the run directory.

The tiers are: the job's own remote host; then, when the `is_fallback` profile
matching the job's language is itself `remote` on a different host, that
second GPU host with that profile's parameters; then local CPU with the
fallback profile's parameters forced to `cpu`/`int8`, batch size 4. Any local
run, including a GPU profile forced local with `execution_mode=local`, uses
those CPU settings: the container has no GPU, and GPU-sized settings run a long
recording out of its memory. A second GPU host's wrapper keeps the same
contract as the first and may wait for room on its card, but only up to its
limit: a wait that never ends would hold the single queue worker and every
job behind it. Each remote attempt submits under its
own run ID (job ID plus a per-attempt suffix), so a cancelled run's cleanup on
the host never touches the next run's files.

Each transcription job stores `execution_path` as `remote`, `remote-fallback`
(ran on the second GPU host), `local`, or `local-fallback`, plus a short
`execution_reason`, recorded as each tier starts so a running job shows where
it is. Both are cleared when a job starts processing (the column default
`local` would otherwise read as a CPU run during language detection and audio
conversion), so a job shows no path until its first tier records one. Both
fields are returned by the job API. The job view badges every path
(GPU, Fallback GPU, CPU, CPU fallback); a job processing on a CPU tier shows an
amber "Slow path · CPU" badge so a long run never reads as a hang.

Starting a job whose previous run is still stopping returns 409; the stopping
run would otherwise overwrite the restart's status.

## Link import (YouTube, Instagram, TikTok, X)

`linkSource` (`internal/api/link_import.go`) accepts only http(s) links on
`youtube.com`, `www.`/`m.`/`music.youtube.com` or `youtu.be` (source
`youtube`); `instagram.com`/`www.instagram.com` paths `/reel/<id>`,
`/reels/<id>`, `/p/<id>` (source `instagram`); `tiktok.com`/`www.`/`m.` paths
`/@<user>/video/<digits>` and `vm.`/`vt.tiktok.com/<code>` (source `tiktok`).
`x.com`/`www.`/`mobile.x.com` and `twitter.com`/`www.`/`mobile.twitter.com`
paths `/<user>/status/<digits>`, optionally followed by `/photo/<n>` or
`/video/<n>` (source `x`); anything else on those hosts is unsupported.
Metadata comes from one `yt-dlp --dump-json --skip-download` call (null or
`NA` fields count as absent). When `LINK_IMPORT_PROXY` is set, every yt-dlp
call (metadata, preview, download) for an Instagram, TikTok or X link gets
`--proxy <url>`. YouTube links and everything else stay direct, because the
egress proxy forwards only Instagram, TikTok and X hosts. The
URL is never logged because it may carry credentials. When
`<LINK_COOKIES_DIR>/link-cookies-instagram` exists (`LINK_COOKIES_DIR` defaults
to `/run/secrets`; mount the directory read-only rather than the file, so a
refresh written by rename reaches the container), every Instagram
yt-dlp call (metadata, download, visuals re-download, post page fetch) gets
`--cookies` with a per-call temp copy, because yt-dlp rewrites its cookie jar;
the copy is removed after the call and the mounted file is never handed to
yt-dlp. A missing or unreadable file means anonymous. The post image client
never sends cookies; X has its own cookie file (see X posts), and TikTok and
YouTube are anonymous. A login wall despite
cookies is 502 `instagram_cookies_expired`; without cookies it stays
`instagram_login_required`. For Instagram and TikTok, `source_channel` is the author's
`@handle` (Instagram's `channel`, TikTok's `uploader`), the caption is stored
as `source_description`, and an Instagram job is titled with the caption's
first line (Instagram's own title is "Video by <handle>"). Failures are
classified per source: Instagram adds `instagram_login_required` and `instagram_cookies_expired`
(both 502), and both add `rate_limited` (502, Instagram answers 429 after a few quick
anonymous requests). A post whose download has no audio track is still
stored, as a failed job with its caption and the reason, and is not queued.
Thumbnails are fetched only for YouTube.

`POST /api/v1/transcription/links` is the automated callers' import (Buzon):
`{url, external_id?, profile_id?}`; without `profile_id` the profile comes
from the post's language, else English, else Spanish (500 `no_profile`, after
the metadata call only). A repeated `external_id` returns the existing job
with 200 and runs nothing; a new job answers 201. Both return
`{job_id, status, title, source, kind, image_count, profile_name, recording_path, error, preview}`, with
`error` always present (null when none); unsupported links are 400
`unsupported_url`, a body without `url` 400 `invalid_request`.
`GET /api/v1/transcription/links/:id` returns the same body (404
`not_found`). The download still runs inside the request.

The dialog endpoints below take every supported link (unsupported ones are
400 `invalid_url`); the preview's profile suggestion falls back to English,
then Spanish, for Instagram and TikTok, while YouTube keeps the no-language,
no-suggestion rule. Caption-language detection is deliberately not used:
captions are short and full of hashtags and handles. The recording page shows
a "Watch on <YouTube|Instagram|TikTok>" link (`sourceLinkLabel`) beside the
source label. The app shell (`index.html`, `sw.js`, `registerSW.js`, the web
manifest) is served with `Cache-Control: no-cache`; a cached shell or service
worker keeps a phone on the previous deploy's bundle.

`POST /api/v1/transcription/youtube/preview` returns title, channel, duration,
the language as YouTube reports it, yt-dlp's thumbnail URL (the dialog loads
it straight from YouTube; the app sets no CSP) and `suggested_profile_id`: the
profile whose language matches the base language, non-fallback first, then
default, then oldest; null when YouTube gives no language or nothing matches.
Auto-detect is deliberately not used: it misread an English talk that opens
with music as Welsh.

`POST /api/v1/transcription/youtube` requires `profile_id` (400
`profile_required` / `unknown_profile`, checked before yt-dlp runs); the job
is queued with that profile and records `profile_name`. It is stored with
`source` `youtube`, `source_url` (the trimmed link), `source_channel` and the
video title unless a custom title is given. A small thumbnail
(`i.ytimg.com/vi/<id>/mqdefault.jpg`, fetched by validated video id, never an
arbitrary URL) is saved to `<UploadDir>/thumbnails/<job id>.jpg`, served by
`GET /api/v1/transcription/:id/thumbnail`, removed with the job, and shown in
the list tile; a failed fetch leaves the job without one. When enqueueing
fails, the job stays `uploaded` with the reason in `error_message`, and the
response is still 200. A failed download
creates no job, leaves no file, and returns `{error, code}` with code
`invalid_url` (400), `video_unavailable` (422), `youtube_blocked` (502) or
`download_failed` (502). The recording page links back to `source_url` with
the channel name and shows the language and profile any job ran with
(`profile_name` is also set by starting a job with `profile_id`, and cleared
for custom parameters). The download runs inside the HTTP request (a 40-minute
video takes about 30 seconds); once it finishes, the job is saved even if the
browser has gone away. yt-dlp is pinned in the Dockerfile
(`YT_DLP_VERSION`); bump it when YouTube starts answering 403.

### Link visuals

Every link import keeps its video and builds frames a session can read.
yt-dlp downloads the best video up to 720p with audio (`-f
"bv*[height<=720]+ba/b[height<=720]/bv*+ba/b"`, `-k`, `--merge-output-format
mp4`) and extracts `<job>.mp3`; the mp3 is transcribed, the video is
`video_path`. `-k` also keeps the merged streams (`<job>.f<format>.<ext>`),
which are removed right after the download. A post whose audio extraction fails for lack of an audio track
still keeps its video and gets visuals. When a video exists the job gets
`visuals_status` `pending`, and the build runs in a background goroutine
(`internal/api/link_visuals.go`, `link_sheets.go`): `ffprobe` reads the
duration, `frameRateFor` picks 2 frames a second under 20 s, 1 a second up to
600 s, then `600/duration` (about 600 frames in all), and one ffmpeg pass
extracts the even grid from time zero, scaled to 720 px on the long side. The
grid keeps the frames ffmpeg actually produced: the container can run past the
video stream and the fps filter rounds to the nearest frame, so the last
predicted frame may be missing (logged, not an error); only a pass with no
frames fails. Over
600 s, scene changes (`scene>0.3` on keyframes) are added unless within 0.5 s
of a kept time. Frames are stored as `<UploadDir>/visuals/<job>/frames/<n>.jpg`,
numbered in time order. Contact sheets tile 12 consecutive frames (4 columns by
3 rows, 400 px tiles in the first frame's aspect ratio, black letterbox) with
each timestamp burned into its tile's bottom-left corner, saved as JPEG at
`.../sheets/<n>.jpg`. After a successful build the video is deleted when it is
over `maxKeptVideoBytes` (500 MB) and kept otherwise. The build ends `ready` or
`failed` with a short `visuals_error`; it never changes the transcription
status.

- `GET /api/v1/transcription/:id/visuals` returns `{status
  (none|pending|ready|failed), error|null, sheets[], frames[], video|null}`;
  `video` is present only while the file exists. `GET .../frames/:index`,
  `.../sheets/:index` (image/jpeg, immutable cache; a bad index is 404) and
  `.../video` (Range supported) serve the files. All sit in the uncompressed
  route group.
- `POST .../visuals` rebuilds: 404 unknown job, 400 `no_source_link` without a
  supported source link, 409 `visuals_pending`, else 202 with the visuals body.
  It rebuilds from the kept video, otherwise downloads the video again
  without audio extraction. The job's audio, transcript and status are never
  touched; this is how imports from before visuals get them.
- The links status body carries `visuals_status` and `visuals_url`.
- `FailInterruptedVisuals` runs at server start and marks every `pending`
  build `failed` with how to rebuild it.
- Deleting a job removes its `visuals/<job>/` folder and its video.
- The recording page shows a "Frames" strip of the contact sheets (each opens
  full size in a new tab) and a "Video" link; "Building frames…" while
  pending and the muted error when failed.

### Instagram image posts

An Instagram post with no video (a single image or a carousel) makes yt-dlp
fail with "No video formats found". When the metadata call fails that way
(`internal/api/instagram_post.go`), the import takes the post path: yt-dlp runs
with `--write-pages --skip-download` in a temp folder
`<UploadDir>/post-pages-<job>` (removed afterwards, exit status ignored), and
every dump is read twice: as whole JSON (what a logged-in fetch saves, Instagram's
media info answer) and for its `application/json` script blobs (the anonymous
post page). Each is walked for the object whose `code` is the post's shortcode
and that has `image_versions2` or `carousel_media`. No such object is
Instagram's login wall, 502 `instagram_login_required`, when the fetch was
anonymous. With cookies it is 502 `instagram_cookies_expired` only when yt-dlp
reports the account cookies are no longer valid, otherwise 502 `download_failed`
with the answer's key paths logged (keys only). A rate-limit or login refusal in
yt-dlp's stderr keeps its own code. The items are the carousel entries, or the post itself; a
video item contributes its cover image, labelled "n/total video" and is not
transcribed. Only https URLs on `cdninstagram.com`, `fbcdn.net` or their
subdomains are fetched (redirects included), each checked before the first
fetch, through `LINK_IMPORT_PROXY` when set; anything else, a non-200 answer or
an image over 30 MB fails the import with 502 `download_failed`. Images are
stored at full resolution as `<UploadDir>/visuals/<job>/frames/<n>.jpg`
(re-encoded at quality 90 unless already JPEG), labelled "n/total", and tiled
into contact sheets that stamp the label instead of a timestamp.

The job is stored `completed` with `link_kind` `post`, no audio, no profile and
no queueing; the caption is `source_description`, the author's `@handle` the
channel, the title the request's, else the caption's first line, else
"Instagram post". The first image, scaled to 320 px wide, is the thumbnail. The
link status body and `POST /links` carry `kind` (`post` or `video`) and
`image_count`; the dialog preview answers 200 with the same two fields and no
profile suggestion, and the dialog import stores the post whatever profile it
names. `POST .../visuals` on a post fetches the page and images again and never
touches its status.

### X posts

X posts (`internal/api/x_post.go`) are decided by X's anonymous embed endpoint,
`cdn.syndication.twimg.com/tweet-result?id=<status id>&lang=en&token=a`, which
`importLink`, the dialog preview and import and `POST /links` call first (its
token is not validated today, so any value works; the URL is never logged). A
deleted, protected or withheld post (404, another non-200 answer or a
`__typename` other than `Tweet`) is 422 `video_unavailable` with no job and no
yt-dlp call; a network error is 502 `download_failed`. X goes through
`LINK_IMPORT_PROXY` (the egress proxy forwards X hosts): yt-dlp calls, the embed
request, the logged-in API request and the images.

When `<LINK_COOKIES_DIR>/link-cookies-x` exists and holds `auth_token` and `ct0`
for x.com or twitter.com, X yt-dlp calls get the per-call cookie copy like
Instagram, and an Article is read in full (`internal/api/x_article.go`)
through X's logged-in GraphQL `articleReaderModeByTweetIdQuery` on `api.x.com`
(persisted query id and variables from X's web client): the caption is the
title and the whole body (an Article's title is kept whole as the job and preview title, never cut at 80 runes), built from the Article's content blocks with its
tables (markdown entities) in place and falling back to `plain_text`, the images are the cover then the Article's own
images, and the job is not flagged `preview`. A refused session (401, 403 or an
error saying it could not authenticate, is not authorized or needs a csrf
token) is 502 `x_cookies_expired` with no job; any other API trouble (retired
query id, unreadable answer, no article text) falls back to the public preview
with `preview` true and logs the answer's key paths, keys only. The dialog preview reads the full Article too. Cookie
values, the csrf token and the Cookie header are never logged.

A post whose `mediaDetails` holds a `video` or `animated_gif` takes the normal
video path (yt-dlp metadata, download, visuals, profile from the language with
the English then Spanish fallback). Its `source_channel` is `@` plus the
embed's `screen_name`, `source_description` is the post text as yt-dlp gives
it, and the title is its first line without trailing `t.co` links.

Any other post is stored as a completed `post` job like an Instagram image
post: no audio, no profile, never queued, the repeat of an `external_id`
returns the existing job. The caption is `note_tweet`'s full text when present,
else `text`, with each short link replaced by its expanded URL and media links
removed. The `photo` items are the images, in order, labelled `n/N`; a post
with no images is still stored, with no frames and no visuals status. An X
Article shows a logged-out visitor only its title, opening and cover, so the
caption is the post text (when more than the Article's own link), the title,
the opening and "Full article (needs an X login)" with its link, and the cover
is its image (without cookies, or when the API falls back); the links body flags that job `preview` true (every other job
false, derived from the stored caption). The title is the request's, else the caption's first line, else
"X post". Only https URLs on `pbs.twimg.com` are fetched (redirects included),
each checked before the first fetch, through the proxy; anything else is 502
`download_failed` with nothing left behind. The dialog preview of a post
answers 200 with `kind` `post` and `image_count` and downloads no images, and
`POST .../visuals` refetches the embed answer and the images.

## Deep link to a second

`/audio/<job id>?t=<seconds>` (integer or decimal) opens the recording with the
player seeked to that second once its metadata loads, and the transcript
scrolled to the word or segment there, once per value and without autoplay.
Any other `t` is ignored. Meeting reports link decisions this way.

## Job source description

The list and single-job APIs (and the YouTube download response) add
non-persisted `source_kind` and `source_label`. `describeSource`
(`internal/api/source_description.go`) derives them only from data the job
already carries: `source`, title patterns (Android call recordings `Call
<contact>_YYMMDD_HHMMSS`, phone voice-recorder `.m4a` files `<name>
YYMMDD_HHMMSS`, `WhatsApp Ptt`/`WhatsApp Audio`, `Omi `), the audio extension,
`source_channel` and `is_multi_track`. Kinds are youtube, instagram, tiktok, x,
plaud, whatsapp, call, voice_memo, omi, video, multitrack and upload. The list
has a source filter (`source=<value>`, an exact match, except `upload`, which
is every source outside youtube, instagram, tiktok, x, whatsapp, plaud and omi),
and the recording page shows a post's caption under its source header. WhatsApp keeps one plain label:
a forwarded audio cannot be told apart from a voice note, and the sender is not
captured because forwards would make it wrong. Video uploads are stored with
`source` `video` unless the form names a source. `sourceAppearance.ts` maps each kind to
a lucide icon and tint. The list tile shows the saved YouTube thumbnail, else
the kind's icon, with `<source_label> · <date>` under the title, and the
recording page opens with the same source header. Plaud has a single tile, with
no split between calls and recordings.

## LLM and automatic summary

`OLLAMA_ENDPOINTS` (`url=model,url=model`, in order of preference), when set,
replaces the stored LLM configuration: each request goes to the first host
whose `/api/version` answers within three seconds and runs that host's model,
whatever model a template or chat names. `GET /api/v1/llm/config` reports the
endpoint list as an active Ollama configuration, which is what the frontend's
LLM-ready check reads.

Every Ollama request sets `num_ctx` from the length of its own messages
(about three characters per token plus 2048 for the answer, rounded up to a
multiple of 4096, between 4096 and 32768) and `think: false`; Ollama
otherwise truncates long transcripts silently.

A summary template flagged `auto_generate` runs on every job after the queue
marks it completed, on the queue's own after-completion goroutine (one summary
at a time, in completion order), never inside a transcription worker: an LLM
call can take minutes, and with one worker every queued job would sit in
pending behind it. The GPU host's job gate keeps a transcription from starting
while the LLM holds the shared card. The oldest flagged template
wins. The prompt is built exactly as the summary dialog builds it. A failed
automatic summary is logged and leaves the job completed.
