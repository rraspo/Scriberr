package transcription

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"scriberr/internal/langdetect"
	"scriberr/internal/models"
	"scriberr/internal/repository"
)

type fakeDetector struct {
	result langdetect.Result
	err    error
	calls  int
	path   string
}

func (f *fakeDetector) Detect(_ context.Context, audioPath string) (langdetect.Result, error) {
	f.calls++
	f.path = audioPath
	return f.result, f.err
}

type languageFixture struct {
	service  *UnifiedTranscriptionService
	jobRepo  repository.JobRepository
	detector *fakeDetector
	spanish  models.TranscriptionProfile
	english  models.TranscriptionProfile
}

func newLanguageFixture(t *testing.T, result langdetect.Result, detectErr error) *languageFixture {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.TranscriptionProfile{}, &models.TranscriptionJob{}))

	spanishLanguage, englishLanguage := "es", "en"
	spanish := models.TranscriptionProfile{ID: "gpu-spanish", Name: "GPU Spanish", IsDefault: true, ExecutionMode: "remote",
		RemoteHost: "gpu-host.example", RemoteUser: "scriberr", RemoteKeyPath: "/keys/id", RemoteWorkDir: "/srv/scriberr-work", CreatedAt: time.Now().Add(-time.Hour)}
	spanish.Parameters.Model = "large-v3"
	spanish.Parameters.Language = &spanishLanguage
	english := models.TranscriptionProfile{ID: "gpu-english", Name: "GPU English", ExecutionMode: "remote",
		RemoteHost: "gpu-host.example", RemoteUser: "scriberr", RemoteKeyPath: "/keys/id", RemoteWorkDir: "/srv/scriberr-work", CreatedAt: time.Now()}
	english.Parameters.Model = "large-v3"
	english.Parameters.Language = &englishLanguage
	englishFallback := models.TranscriptionProfile{ID: "cpu-english", Name: "English", IsFallback: true, ExecutionMode: "remote",
		RemoteHost: "second-gpu.example", RemoteUser: "scriberr", RemoteKeyPath: "/keys/id", RemoteWorkDir: "/srv/second", CreatedAt: time.Now().Add(-2 * time.Hour)}
	englishFallback.Parameters.Model = "small"
	englishFallback.Parameters.Language = &englishLanguage
	for _, profile := range []*models.TranscriptionProfile{&spanish, &english, &englishFallback} {
		require.NoError(t, db.Create(profile).Error)
	}

	jobRepo := repository.NewJobRepository(db)
	service := NewUnifiedTranscriptionService(jobRepo, t2Dir(), t2Dir())
	service.SetProfileRepository(repository.NewProfileRepository(db))
	detector := &fakeDetector{result: result, err: detectErr}
	service.SetLanguageDetector(detector)
	return &languageFixture{service: service, jobRepo: jobRepo, detector: detector, spanish: spanish, english: english}
}

func (f *languageFixture) autoJob(t *testing.T, autoSelected bool) *models.TranscriptionJob {
	t.Helper()
	job := &models.TranscriptionJob{ID: "job-" + strings.ReplaceAll(t.Name(), "/", "-"), AudioPath: "/data/uploads/call.ogg",
		Status: models.StatusProcessing, ProfileAutoSelected: autoSelected}
	job.Parameters = f.spanish.Parameters
	job.ProfileName = &f.spanish.Name
	job.Execution = models.ProfileExecution{Mode: "remote", RemoteHost: "gpu-host.example", RemotePort: 22, RemoteUser: "scriberr",
		RemoteKeyPath: "/keys/id", RemoteWorkDir: "/srv/scriberr-work", ConnectTimeoutSeconds: 10}
	require.NoError(t, f.jobRepo.Create(context.Background(), job))
	return job
}

func TestChooseProfileByLanguageSwitchesToDetectedLanguage(t *testing.T) {
	fixture := newLanguageFixture(t, langdetect.Result{Language: "en", Probability: 0.97}, nil)
	job := fixture.autoJob(t, true)

	fixture.service.chooseProfileByLanguage(context.Background(), job)

	require.Equal(t, 1, fixture.detector.calls)
	require.Equal(t, "/data/uploads/call.ogg", fixture.detector.path)
	require.Equal(t, "GPU English", *job.ProfileName)
	require.Equal(t, "en", *job.Parameters.Language)
	require.Equal(t, "remote", job.Execution.Mode)
	require.Equal(t, "gpu-host.example", job.Execution.RemoteHost)

	stored, err := fixture.jobRepo.FindByID(context.Background(), job.ID)
	require.NoError(t, err)
	require.Equal(t, "GPU English", *stored.ProfileName)
	require.Equal(t, "en", *stored.Parameters.Language)
	require.Equal(t, "gpu-host.example", stored.Execution.RemoteHost)
}

func TestChooseProfileByLanguageKeepsProfileWhenUnsure(t *testing.T) {
	fixture := newLanguageFixture(t, langdetect.Result{Language: "en", Probability: langdetect.MinProbability - 0.05}, nil)
	job := fixture.autoJob(t, true)

	fixture.service.chooseProfileByLanguage(context.Background(), job)

	require.Equal(t, "GPU Spanish", *job.ProfileName)
	require.Equal(t, "es", *job.Parameters.Language)
}

func TestChooseProfileByLanguageKeepsProfileWhenDetectionFails(t *testing.T) {
	fixture := newLanguageFixture(t, langdetect.Result{}, errors.New("model missing"))
	job := fixture.autoJob(t, true)

	fixture.service.chooseProfileByLanguage(context.Background(), job)

	require.Equal(t, "GPU Spanish", *job.ProfileName)
	require.Equal(t, "es", *job.Parameters.Language)
}

func TestChooseProfileByLanguageKeepsProfileWithoutMatchingProfile(t *testing.T) {
	fixture := newLanguageFixture(t, langdetect.Result{Language: "de", Probability: 0.99}, nil)
	job := fixture.autoJob(t, true)

	fixture.service.chooseProfileByLanguage(context.Background(), job)

	require.Equal(t, "GPU Spanish", *job.ProfileName)
}

func TestChooseProfileByLanguageSkipsExplicitlyChosenProfiles(t *testing.T) {
	fixture := newLanguageFixture(t, langdetect.Result{Language: "en", Probability: 0.99}, nil)
	job := fixture.autoJob(t, false)

	fixture.service.chooseProfileByLanguage(context.Background(), job)

	require.Equal(t, 0, fixture.detector.calls)
	require.Equal(t, "GPU Spanish", *job.ProfileName)
}

func TestChooseProfileByLanguageKeepsMatchingProfile(t *testing.T) {
	fixture := newLanguageFixture(t, langdetect.Result{Language: "es", Probability: 0.99}, nil)
	job := fixture.autoJob(t, true)

	fixture.service.chooseProfileByLanguage(context.Background(), job)

	require.Equal(t, "GPU Spanish", *job.ProfileName)
	require.Equal(t, "es", *job.Parameters.Language)
}
