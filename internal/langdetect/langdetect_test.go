package langdetect

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"scriberr/internal/models"
)

func profile(id, language string, isDefault, isFallback bool, created time.Time) models.TranscriptionProfile {
	result := models.TranscriptionProfile{ID: id, Name: id, IsDefault: isDefault, IsFallback: isFallback, CreatedAt: created}
	if language != "" {
		result.Parameters.Language = &language
	}
	return result
}

func TestMatchProfilePrefersNonFallbackThenDefaultThenOldest(t *testing.T) {
	now := time.Now()
	profiles := []models.TranscriptionProfile{
		profile("english-fallback", "en", false, true, now.Add(-3*time.Hour)),
		profile("english-new", "en", false, false, now),
		profile("english-old", "en", false, false, now.Add(-time.Hour)),
		profile("spanish-default", "es", true, false, now),
	}

	require.Equal(t, "english-old", MatchProfile(profiles, "en").ID)
	require.Equal(t, "spanish-default", MatchProfile(profiles, "ES").ID)
	require.Equal(t, "english-old", MatchProfile(profiles, "en-US").ID)

	profiles = append(profiles, profile("english-default", "en", true, false, now))
	require.Equal(t, "english-default", MatchProfile(profiles, "en").ID)
}

func TestMatchProfileFallsBackToFallbackProfiles(t *testing.T) {
	profiles := []models.TranscriptionProfile{profile("english-fallback", "en", false, true, time.Now())}
	require.Equal(t, "english-fallback", MatchProfile(profiles, "en").ID)
}

func TestMatchProfileReturnsNilWithoutMatch(t *testing.T) {
	profiles := []models.TranscriptionProfile{profile("spanish", "es", true, false, time.Now()), profile("auto", "", false, false, time.Now())}
	require.Nil(t, MatchProfile(profiles, "de"))
	require.Nil(t, MatchProfile(profiles, ""))
}

func TestConfidentRequiresThreshold(t *testing.T) {
	language, ok := Confident(Result{Language: "en", Probability: 0.95})
	require.True(t, ok)
	require.Equal(t, "en", language)

	_, ok = Confident(Result{Language: "en", Probability: MinProbability - 0.01})
	require.False(t, ok)

	_, ok = Confident(Result{Language: "", Probability: 0.99})
	require.False(t, ok)
}

func TestParseOutputReadsLastJSONLine(t *testing.T) {
	result, err := ParseOutput([]byte("some warning\n{\"language\": \"es\", \"probability\": 0.91}\n"))
	require.NoError(t, err)
	require.Equal(t, Result{Language: "es", Probability: 0.91}, result)

	_, err = ParseOutput([]byte("Traceback: boom\n"))
	require.Error(t, err)
}
