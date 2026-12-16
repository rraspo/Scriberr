package transcription

import (
	"context"
	"fmt"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"scriberr/internal/models"
	"scriberr/internal/repository"
)

// A new job carries the column default "local" until a tier records where it
// runs, so a processing job would read as a CPU run during language detection
// and audio conversion even when it is about to run on a GPU host.
func TestProcessJobClearsExecutionPathBeforeATierRecordsOne(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.TranscriptionJob{}, &models.MultiTrackFile{}, &models.TranscriptionJobExecution{}))
	repo := repository.NewJobRepository(db)
	ctx := context.Background()
	job := &models.TranscriptionJob{ID: "job-path-reset", AudioPath: "/nonexistent/audio.wav"}
	require.NoError(t, repo.Create(ctx, job))
	require.NoError(t, repo.UpdateExecutionPath(ctx, job.ID, "local-fallback", "stale reason"))
	service := NewUnifiedTranscriptionService(repo, t2Dir(), t2Dir())

	_ = service.ProcessJob(ctx, job.ID)

	stored, err := repo.FindByID(ctx, job.ID)
	require.NoError(t, err)
	require.Equal(t, "", stored.ExecutionPath)
	require.Equal(t, "", stored.ExecutionReason)
}
