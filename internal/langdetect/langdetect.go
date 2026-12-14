// Package langdetect identifies the spoken language of an audio file so an
// upload without an explicit profile can be routed to the matching profile.
package langdetect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"scriberr/internal/models"
)

// MinProbability is the lowest detection probability that may change a profile.
const MinProbability = 0.7

const (
	detectTimeout   = 3 * time.Minute
	maxStderrBytes  = 500
	detectionScript = `import json, sys
from faster_whisper import WhisperModel, decode_audio
audio = decode_audio(sys.argv[1], sampling_rate=16000)
model = WhisperModel("small", device="cpu", compute_type="int8", cpu_threads=4)
language, probability, _ = model.detect_language(audio, vad_filter=True, language_detection_segments=3, language_detection_threshold=0.9)
print(json.dumps({"language": language, "probability": float(probability)}))
`
)

// Result is a detected language with the model's probability for it.
type Result struct {
	Language    string  `json:"language"`
	Probability float64 `json:"probability"`
}

// Detector detects the spoken language of an audio file.
type Detector interface {
	Detect(ctx context.Context, audioPath string) (Result, error)
}

// Confident returns the normalized language and true when the result is sure
// enough to act on.
func Confident(result Result) (string, bool) {
	language := strings.ToLower(strings.TrimSpace(result.Language))
	if language == "" || result.Probability < MinProbability {
		return "", false
	}
	return language, true
}

// ParseOutput reads the last line of output that is a JSON result with a
// language; earlier lines are library warnings.
func ParseOutput(output []byte) (Result, error) {
	lines := strings.Split(string(output), "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if line == "" {
			continue
		}
		var result Result
		if err := json.Unmarshal([]byte(line), &result); err == nil && result.Language != "" {
			return result, nil
		}
	}
	return Result{}, errors.New("no language result in detector output")
}

// MatchProfile picks the profile for a language tag (en-US, es) by base
// language: non-fallback first, then the default, then the oldest. It returns
// nil when no profile has that language.
func MatchProfile(profiles []models.TranscriptionProfile, language string) *models.TranscriptionProfile {
	base := strings.ToLower(strings.TrimSpace(language))
	if cut := strings.IndexAny(base, "-_"); cut >= 0 {
		base = base[:cut]
	}
	if base == "" {
		return nil
	}
	better := func(candidate, current *models.TranscriptionProfile) bool {
		if candidate.IsFallback != current.IsFallback {
			return !candidate.IsFallback
		}
		if candidate.IsDefault != current.IsDefault {
			return candidate.IsDefault
		}
		return candidate.CreatedAt.Before(current.CreatedAt)
	}
	var best *models.TranscriptionProfile
	for index := range profiles {
		candidate := &profiles[index]
		if candidate.Parameters.Language == nil || strings.ToLower(*candidate.Parameters.Language) != base {
			continue
		}
		if best == nil || better(candidate, best) {
			best = candidate
		}
	}
	return best
}

// WhisperDetector runs faster-whisper's language detection on CPU, inside the
// WhisperX environment, over the first ten minutes of the audio.
type WhisperDetector struct {
	EnvPath string
	TempDir string
}

// Detect cuts the first ten minutes to mono 16 kHz and detects its language.
func (d *WhisperDetector) Detect(ctx context.Context, audioPath string) (Result, error) {
	cut, err := os.CreateTemp(d.TempDir, "langdetect-*.wav")
	if err != nil {
		return Result{}, fmt.Errorf("create temp file: %w", err)
	}
	wavPath := cut.Name()
	_ = cut.Close()
	defer os.Remove(wavPath)

	ctx, cancel := context.WithTimeout(ctx, detectTimeout)
	defer cancel()

	ffmpeg := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-loglevel", "error", "-y", "-t", "600",
		"-i", audioPath, "-ac", "1", "-ar", "16000", wavPath)
	if output, err := ffmpeg.CombinedOutput(); err != nil {
		return Result{}, fmt.Errorf("ffmpeg cut: %w: %s", err, tail(output))
	}

	python := filepath.Join(d.EnvPath, "WhisperX", ".venv", "bin", "python")
	command := exec.CommandContext(ctx, python, "-c", detectionScript, wavPath)
	command.Env = os.Environ()
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return Result{}, fmt.Errorf("language detection: %w: %s", err, tail(stderr.Bytes()))
	}
	return ParseOutput(stdout.Bytes())
}

func tail(output []byte) string {
	if len(output) > maxStderrBytes {
		output = output[len(output)-maxStderrBytes:]
	}
	return strings.TrimSpace(string(output))
}
