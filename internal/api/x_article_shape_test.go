package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// When X's answer carries no Article text, the log names where things are:
// every key path, arrays as [], and never a value.
func TestJSONKeyPathsNamesEveryKeyAndNoValue(t *testing.T) {
	var answer any
	require.NoError(t, json.Unmarshal([]byte(`{
		"data": {"tweetResult": {"result": {
			"__typename": "Tweet",
			"article": {"article_results": {"result": {
				"title": "secret-title-value",
				"content_state": {"blocks": [{"text": "secret-body-value", "type": "unstyled"}, {"text": "more", "extra": 1}]},
				"empty": {}
			}}}
		}}}
	}`), &answer))

	paths := jsonKeyPaths(answer)
	require.Equal(t, []string{
		"data",
		"data.tweetResult",
		"data.tweetResult.result",
		"data.tweetResult.result.__typename",
		"data.tweetResult.result.article",
		"data.tweetResult.result.article.article_results",
		"data.tweetResult.result.article.article_results.result",
		"data.tweetResult.result.article.article_results.result.content_state",
		"data.tweetResult.result.article.article_results.result.content_state.blocks",
		"data.tweetResult.result.article.article_results.result.content_state.blocks[]",
		"data.tweetResult.result.article.article_results.result.content_state.blocks[].extra",
		"data.tweetResult.result.article.article_results.result.content_state.blocks[].text",
		"data.tweetResult.result.article.article_results.result.content_state.blocks[].type",
		"data.tweetResult.result.article.article_results.result.empty",
		"data.tweetResult.result.article.article_results.result.title",
	}, paths, "sorted, unique, every array item's keys merged")
	joined := strings.Join(paths, " ")
	for _, value := range []string{"secret-title-value", "secret-body-value", "Tweet", "unstyled", "more"} {
		require.NotContains(t, joined, value)
	}
}

// A huge answer is cut to a bounded number of paths so one log line stays small.
func TestJSONKeyPathsIsBounded(t *testing.T) {
	wide := map[string]any{}
	for index := 0; index < 5000; index++ {
		wide[strings.Repeat("k", 1+index%50)+string(rune('a'+index%26))+strings.Repeat("z", index/1300)] = index
	}
	require.LessOrEqual(t, len(jsonKeyPaths(wide)), maxLoggedKeyPaths)
}
