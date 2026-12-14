package transcription

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"scriberr/internal/glossary"
	"scriberr/internal/models"
	"scriberr/internal/repository"
)

func useGlossary(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "glossary.txt")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	t.Setenv(glossary.EnvVar, path)
}

func glossaryJobRepo(t *testing.T) repository.JobRepository {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.TranscriptionJob{}))
	return repository.NewJobRepository(db)
}

func TestApplyGlossaryStoresPromptOnJob(t *testing.T) {
	useGlossary(t, "Kubernetes, Argus")
	repo := glossaryJobRepo(t)
	ctx := context.Background()
	job := &models.TranscriptionJob{ID: "job-glossary", AudioPath: "audio.wav"}
	job.Parameters.InitialPrompt = stringPtr("Reunión.")
	require.NoError(t, repo.Create(ctx, job))
	service := NewUnifiedTranscriptionService(repo, t2Dir(), t2Dir())

	service.applyGlossary(ctx, job)

	require.Equal(t, "Reunión. Kubernetes, Argus", *job.Parameters.InitialPrompt)
	stored, err := repo.FindByID(ctx, job.ID)
	require.NoError(t, err)
	require.Equal(t, "Reunión. Kubernetes, Argus", *stored.Parameters.InitialPrompt)
}

func TestApplyGlossaryLeavesJobAloneWithoutFile(t *testing.T) {
	t.Setenv(glossary.EnvVar, filepath.Join(t.TempDir(), "absent.txt"))
	repo := glossaryJobRepo(t)
	ctx := context.Background()
	job := &models.TranscriptionJob{ID: "job-no-glossary", AudioPath: "audio.wav"}
	require.NoError(t, repo.Create(ctx, job))
	service := NewUnifiedTranscriptionService(repo, t2Dir(), t2Dir())

	service.applyGlossary(ctx, job)

	require.Nil(t, job.Parameters.InitialPrompt)
	stored, err := repo.FindByID(ctx, job.ID)
	require.NoError(t, err)
	require.Nil(t, stored.Parameters.InitialPrompt)
}

// A job that falls to another tier runs with the fallback profile's
// parameters, so the glossary must be carried there too.
func TestResolveFallbackCarriesGlossary(t *testing.T) {
	useGlossary(t, "Kubernetes, Argus")
	service := serviceWithFallbacks(fallbackProfile("Spanish", "es", "small"))

	params, _ := service.resolveFallback(context.Background(), stringPtr("es"))

	require.Equal(t, "Kubernetes, Argus", params["initial_prompt"])
}
