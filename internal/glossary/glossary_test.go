package glossary

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeGlossary(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "glossary.txt")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func stringPointer(value string) *string { return &value }

func TestApplyLeavesPromptUnchangedWithoutPath(t *testing.T) {
	require.Nil(t, Apply("", nil))
	require.Equal(t, "Hola.", *Apply("", stringPointer("Hola.")))
}

func TestApplyLeavesPromptUnchangedWhenFileIsMissing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.txt")
	require.Nil(t, Apply(missing, nil))
	require.Equal(t, "Hola.", *Apply(missing, stringPointer("Hola.")))
}

func TestApplyLeavesPromptUnchangedWhenFileIsBlank(t *testing.T) {
	path := writeGlossary(t, "  \n\t \n")
	require.Nil(t, Apply(path, nil))
}

func TestApplyUsesTrimmedGlossaryWhenProfileHasNoPrompt(t *testing.T) {
	path := writeGlossary(t, "\n  Kubernetes, Argus, Scriberr  \n")
	result := Apply(path, nil)
	require.NotNil(t, result)
	require.Equal(t, "Kubernetes, Argus, Scriberr", *result)
}

func TestApplyTreatsBlankProfilePromptAsAbsent(t *testing.T) {
	path := writeGlossary(t, "Kubernetes")
	require.Equal(t, "Kubernetes", *Apply(path, stringPointer("   ")))
}

func TestApplyAppendsGlossaryAfterProfilePrompt(t *testing.T) {
	path := writeGlossary(t, "Kubernetes, Argus")
	require.Equal(t, "Reunión de equipo. Kubernetes, Argus", *Apply(path, stringPointer("Reunión de equipo.")))
}

func TestApplyCutsLongGlossaryOnWordBoundary(t *testing.T) {
	words := make([]string, 0, 200)
	for len(strings.Join(words, " ")) < 1000 {
		words = append(words, "Vocabulario")
	}
	path := writeGlossary(t, strings.Join(words, " "))

	result := *Apply(path, nil)

	require.LessOrEqual(t, len(result), MaxLength)
	require.Greater(t, len(result), MaxLength-len("Vocabulario ")-1)
	for _, word := range strings.Split(result, " ") {
		require.Equal(t, "Vocabulario", word, "the cut must not split a word")
	}
}

func TestApplyCutsMultibyteTextWithoutBreakingRunes(t *testing.T) {
	path := writeGlossary(t, strings.Repeat("ñandú ", 300))

	result := *Apply(path, nil)

	require.LessOrEqual(t, len([]rune(result)), MaxLength)
	for _, word := range strings.Split(result, " ") {
		require.Equal(t, "ñandú", word)
	}
}

func TestApplyIsIdempotent(t *testing.T) {
	path := writeGlossary(t, "Kubernetes, Argus")
	once := Apply(path, stringPointer("Reunión."))
	twice := Apply(path, once)
	require.Equal(t, *once, *twice)
}

func TestFromEnvReadsConfiguredFile(t *testing.T) {
	t.Setenv(EnvVar, writeGlossary(t, "Kubernetes"))
	require.Equal(t, "Kubernetes", *FromEnv(nil))
}

func TestFromEnvIsNoOpWhenUnset(t *testing.T) {
	t.Setenv(EnvVar, "")
	require.Nil(t, FromEnv(nil))
}
