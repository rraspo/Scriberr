// Package glossary appends a shared vocabulary list to a transcription
// initial prompt so recurring names and terms are recognised.
package glossary

import (
	"os"
	"strings"
	"unicode"
)

const (
	// EnvVar names the environment variable holding the glossary file path.
	EnvVar = "SCRIBERR_GLOSSARY_FILE"
	// MaxLength is the longest glossary text, in runes, added to a prompt.
	MaxLength = 600
)

// FromEnv applies the glossary file named by EnvVar to prompt.
func FromEnv(prompt *string) *string {
	return Apply(os.Getenv(EnvVar), prompt)
}

// Apply appends the glossary file's text to prompt. The file is read on every
// call because an external runner rewrites it. A missing, unreadable or blank
// file leaves the prompt unchanged.
func Apply(path string, prompt *string) *string {
	if path == "" {
		return prompt
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return prompt
	}
	text := truncate(strings.TrimSpace(string(content)))
	if text == "" {
		return prompt
	}
	if prompt == nil || strings.TrimSpace(*prompt) == "" {
		return &text
	}
	if strings.Contains(*prompt, text) {
		return prompt
	}
	combined := strings.TrimSpace(*prompt) + " " + text
	return &combined
}

func truncate(text string) string {
	runes := []rune(text)
	if len(runes) <= MaxLength {
		return text
	}
	if unicode.IsSpace(runes[MaxLength]) {
		return strings.TrimSpace(string(runes[:MaxLength]))
	}
	cut := MaxLength
	for cut > 0 && !unicode.IsSpace(runes[cut-1]) {
		cut--
	}
	return strings.TrimSpace(string(runes[:cut]))
}
