package adapters

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"scriberr/internal/models"
	"scriberr/internal/transcription/interfaces"
)

func localArgs(t *testing.T, params map[string]interface{}) []string {
	t.Helper()
	adapter := NewWhisperXAdapter(t.TempDir())
	base := map[string]interface{}{"model": "small", "device": "cpu", "compute_type": "int8", "batch_size": 4, "task": "transcribe"}
	for key, value := range params {
		base[key] = value
	}
	args, err := adapter.buildWhisperXArgs(interfaces.AudioInput{FilePath: "/audio/in.wav"}, base, "/out")
	require.NoError(t, err)
	return args
}

func TestLocalWhisperXArgsPassInitialPrompt(t *testing.T) {
	args := localArgs(t, map[string]interface{}{"initial_prompt": "Kubernetes, Argus, Ñandú"})

	index := -1
	for i, arg := range args {
		if arg == "--initial_prompt" {
			index = i
		}
	}
	require.NotEqual(t, -1, index, "--initial_prompt missing from %v", args)
	require.Equal(t, "Kubernetes, Argus, Ñandú", args[index+1])
}

func TestLocalWhisperXArgsOmitBlankInitialPrompt(t *testing.T) {
	for _, prompt := range []interface{}{nil, "", "   "} {
		params := map[string]interface{}{}
		if prompt != nil {
			params["initial_prompt"] = prompt
		}
		require.NotContains(t, localArgs(t, params), "--initial_prompt")
	}
}

// The prompt travels base64url-encoded without padding so it survives every
// shell hop (cmd.exe, wsl, bash) with no quoting.
func TestRemoteSubmitCommandPassesInitialPromptAsBase64(t *testing.T) {
	prompt := "Reunión: Kubernetes, Argus & 'Scriberr' \"x\" $HOME"
	executor := NewRemoteWhisperXExecutor(nil, models.ProfileExecution{RemoteWorkDir: "/srv/scriberr-work", RemoteCommandPrefix: "wsl -d Ubuntu --"})

	command := executor.submitCommand("job-1", map[string]interface{}{"model": "small", "initial_prompt": prompt})

	encoded := base64.RawURLEncoding.EncodeToString([]byte(prompt))
	require.Equal(t, "wsl -d Ubuntu -- /srv/scriberr-work/scriberr-remote-job.sh --job-id job-1 --model small --initial-prompt-b64 "+encoded, command)
	require.False(t, strings.ContainsAny(encoded, "'\" $&+/="))
}

func TestRemoteSubmitCommandOmitsBlankInitialPrompt(t *testing.T) {
	executor := NewRemoteWhisperXExecutor(nil, models.ProfileExecution{RemoteWorkDir: "/srv/scriberr-work"})
	for _, prompt := range []interface{}{nil, "", "  "} {
		params := map[string]interface{}{"model": "small"}
		if prompt != nil {
			params["initial_prompt"] = prompt
		}
		require.Equal(t, "/srv/scriberr-work/scriberr-remote-job.sh --job-id job-1 --model small", executor.submitCommand("job-1", params))
	}
}
