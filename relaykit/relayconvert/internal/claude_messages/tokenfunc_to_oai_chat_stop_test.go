package claudemessages

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/samber/lo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 验证 Claude stop_sequences 转 OpenAI stop 时始终是数组：单元素也不能降成字符串，
// 否则只接受数组的上游会返回 400（stop must be an array of strings）。
func TestClaudeMessagesRequestToOpenAIChatStopIsAlwaysArray(t *testing.T) {
	tests := []struct {
		name     string
		stop     []string
		wantJSON string // 期望的 stop 字段 JSON；空串表示不应出现该字段
	}{
		{name: "no stop sequences omits field", stop: nil, wantJSON: ""},
		{name: "single stop sequence stays array", stop: []string{"</block>"}, wantJSON: `["</block>"]`},
		{name: "multiple stop sequences stay array", stop: []string{"a", "b"}, wantJSON: `["a","b"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ClaudeMessagesRequestToOpenAIChat(context.Background(), dto.ClaudeRequest{
				Model:         "claude-test",
				MaxTokens:     lo.ToPtr(uint(64)),
				StopSequences: tt.stop,
				Messages:      []dto.ClaudeMessage{{Role: "user", Content: "hi"}},
			}, &convmeta.Values{})
			require.NoError(t, err)

			body, err := json.Marshal(got)
			require.NoError(t, err)
			var fields map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(body, &fields))

			raw, ok := fields["stop"]
			if tt.wantJSON == "" {
				assert.False(t, ok, "stop 字段不应出现")
				return
			}
			require.True(t, ok, "stop 字段缺失")
			assert.JSONEq(t, tt.wantJSON, string(raw))
		})
	}
}
