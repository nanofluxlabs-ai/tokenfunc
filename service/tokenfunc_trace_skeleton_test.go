package service

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/trace_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const stopCaseClientBody = `{"model":"glm-5.3","max_tokens":2048,"stop_sequences":["DONE"],
 "metadata":{"user_id":"device-abc_session-123"},
 "messages":[{"role":"user","content":"Output exactly the single word DONE. No explanation."}]}`

func TestRequestShapeKeepsFormNotContent(t *testing.T) {
	down := RequestShape([]byte(stopCaseClientBody), "claude")
	up := RequestShape([]byte(`{"model":"glm-5.3","max_tokens":2048,"stop":"DONE","user":"u-1",
		"response_format":{"type":"json_schema","json_schema":{"name":"secret_schema","schema":{"type":"object"}}},
		"tools":[{"type":"function","function":{"name":"lookup_customer","parameters":{}}},{"type":"web_search"}],
		"custom_note":"private text",
		"messages":[{"role":"user","content":"Output exactly the single word DONE. No explanation."}]}`), "openai")

	assert.Equal(t, "array[1]", down["stop_sequences"])
	assert.Equal(t, "string", up["stop"], "string vs array is what the stop incident needed")
	assert.Equal(t, map[string]any{"user_id": "present"}, down["metadata"])
	assert.Equal(t, "present", up["user"])
	assert.Equal(t, map[string]any{"type": "json_schema", "json_schema": "present"}, up["response_format"])
	assert.Equal(t, "1 function, 1 web_search", up["tools"])
	assert.Equal(t, "string", up["custom_note"], "unknown string fields keep only their type")
	assert.Equal(t, "glm-5.3", up["model"])
	assert.EqualValues(t, 2048, up["max_tokens"])
	assert.Equal(t, 52, up["chars"])

	encoded, err := common.Marshal(map[string]any{"down": down, "up": up})
	require.NoError(t, err)
	for _, secret := range []string{"DONE", "Output exactly", "device-abc", "secret_schema", "lookup_customer", "private text", "u-1"} {
		assert.NotContains(t, string(encoded), secret)
	}
	assert.Contains(t, string(encoded), `"1: user[text]"`)
}

func TestRequestShapeMessageSequence(t *testing.T) {
	var messages []string
	messages = append(messages, `{"role":"system","content":"sys"}`)
	for i := range 60 {
		if i%2 == 0 {
			messages = append(messages, `{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"},{"type":"tool_result","tool_use_id":"t2","content":"ok"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]}`)
		} else {
			messages = append(messages, `{"role":"assistant","content":[{"type":"thinking","thinking":"hm","signature":"sig"},{"type":"text","text":"x"},{"type":"tool_use","id":"t1","name":"read","input":{}},{"type":"tool_use","id":"t2","name":"read","input":{}}]}`)
		}
	}
	body := `{"messages":[` + strings.Join(messages, ",") + `]}`
	shape := RequestShape([]byte(body), "claude")
	encoded, err := common.Marshal(shape["messages"])
	require.NoError(t, err)
	sequence := string(encoded)
	assert.True(t, strings.HasPrefix(sequence, `"61: system[text], user[tool_result×2,image], assistant[thinking,text,tool_use×2]`), sequence)
	assert.Contains(t, sequence, "... (21 omitted) ...")
	assert.Equal(t, "30, 120 bytes", shape["media"])
}

func TestResponseShapeAcrossProtocols(t *testing.T) {
	cases := []struct {
		name   string
		stream bool
		body   string
		want   map[string]any
	}{
		{
			name: "openai chat thinking cut by stop",
			body: `{"choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_content":"The user has asked me to output exactly the single word \""},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":13}}`,
			want: map[string]any{"status": 200, "finish": "stop", "text": "absent", "reasoning": 57, "usage": map[string]any{"prompt_tokens": float64(20), "completion_tokens": float64(13)}},
		},
		{
			name:   "claude messages stream",
			stream: true,
			body: "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"content\":[],\"usage\":{\"input_tokens\":10}}}\n\n" +
				"data: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"abcd\"}}\n\n" +
				"data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"t\",\"name\":\"n\",\"input\":{}}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"a\\\":1}\"}}\n\n" +
				"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":7}}\n\n",
			want: map[string]any{"status": 200, "finish": "tool_use", "text": "absent", "reasoning": 4, "tool_calls": 1, "tool_args": 7, "events": 6,
				"usage": map[string]any{"input_tokens": float64(10), "output_tokens": float64(7)}},
		},
		{
			name:   "responses stream does not double count completed output",
			stream: true,
			body: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n" +
				"data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"why\"}\n\n" +
				"data: {\"type\":\"response.output_text.done\",\"text\":\"hello\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"hello\"}]}],\"usage\":{\"input_tokens\":3,\"output_tokens\":2}}}\n\n",
			want: map[string]any{"status": 200, "finish": "completed", "text": 5, "reasoning": 3, "events": 4,
				"usage": map[string]any{"input_tokens": float64(3), "output_tokens": float64(2)}},
		},
		{
			name: "upstream error keeps type not message",
			body: `{"error":{"message":"your prompt 'secret' is invalid","type":"invalid_request_error"}}`,
			want: map[string]any{"status": 200, "error": "invalid_request_error", "text": "absent"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tee := &skeletonTee{body: io.NopCloser(strings.NewReader(tc.body)), stream: tc.stream, rec: &skeletonRecord{status: 200}}
			// 小块读取，覆盖 SSE 行跨块拼接
			buf := make([]byte, 7)
			for {
				if _, err := tee.Read(buf); err != nil {
					break
				}
			}
			if !tc.stream {
				tee.shape.feedBody(tee.buf)
			}
			assert.Equal(t, tc.want, tee.shape.toMap(200))
		})
	}
}

// syncBuffer 并发安全的日志缓冲：抓包由后台协程写出，测试协程同时读取
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitSkeletonIdle 骨架由后台协程写出：等写完再断言
func waitSkeletonIdle(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { return skeletonPending.Load() == 0 }, 3*time.Second, 5*time.Millisecond)
}

// captureEventLog 把 info 级日志重定向到缓冲区
func captureEventLog(t *testing.T) *syncBuffer {
	t.Helper()
	output := &syncBuffer{}
	previousJSON := common.LogFormatJSON
	common.LogWriterMu.Lock()
	previousWriter := gin.DefaultWriter
	gin.DefaultWriter = output
	common.LogWriterMu.Unlock()
	common.LogFormatJSON = true
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultWriter = previousWriter
		common.LogWriterMu.Unlock()
		common.LogFormatJSON = previousJSON
	})
	return output
}

func TestSkeletonEmittedPerModeWithoutRawContent(t *testing.T) {
	cases := []struct {
		mode     string
		override string
		status   int
		emitted  bool
	}{
		{mode: trace_setting.SkeletonModeErrors, status: 200, emitted: false},
		{mode: trace_setting.SkeletonModeErrors, status: 500, emitted: true},
		{mode: trace_setting.SkeletonModeAll, status: 200, emitted: true},
		{mode: trace_setting.SkeletonModeAll, override: trace_setting.SkeletonModeOff, status: 500, emitted: false},
		{mode: trace_setting.SkeletonModeOff, override: trace_setting.SkeletonModeAll, status: 200, emitted: true},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s_%s_%d", tc.mode, tc.override, tc.status), func(t *testing.T) {
			setting := resetTraceSetting(t)
			setting.SkeletonMode = tc.mode
			output := captureEventLog(t)
			var override *trace_setting.TraceOverride
			if tc.override != "" {
				override = &trace_setting.TraceOverride{SkeletonMode: tc.override}
			}
			c := newTraceTestContext(t, override)
			c.Set(common.RequestIdKey, "rid-1")
			storage, err := common.CreateBodyStorage([]byte(stopCaseClientBody))
			require.NoError(t, err)
			t.Cleanup(func() { _ = storage.Close() })
			c.Set(common.KeyBodyStorage, storage)

			upBody := `{"model":"glm-5.3","max_tokens":2048,"stop":["DONE"],"messages":[{"role":"user","content":"Output exactly the single word DONE. No explanation."}]}`
			// 与 DoApiRequest 一致用 http.NewRequest：它为字节类请求体设置 GetBody，骨架靠它重读上游请求体
			req, err := http.NewRequest(http.MethodPost, "https://vendor.example/v1/chat/completions?key=sk-secret", strings.NewReader(upBody))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer sk-upstream-secret")
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 34, ChannelType: 1}, RelayFormat: types.RelayFormatClaude, FinalRequestRelayFormat: types.RelayFormatOpenAI}
			resp := &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": {"application/json"}},
				Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"","reasoning_content":"thinking DONE text"},"finish_reason":"stop"}]}`))}

			BeginUpstreamAttempt(c)
			CaptureUpstreamResponseTrace(c, info, req, resp)
			_, _ = io.ReadAll(resp.Body)
			require.NoError(t, resp.Body.Close())
			waitSkeletonIdle(t)

			var line string
			for l := range strings.SplitSeq(output.String(), "\n") {
				if gjson.Get(l, "event").String() == logger.EventUpstreamRequest {
					line = l
				}
			}
			if !tc.emitted {
				assert.Empty(t, line)
				return
			}
			require.NotEmpty(t, line)
			assert.Equal(t, "rid-1", gjson.Get(line, "request_id").String())
			assert.EqualValues(t, 1, gjson.Get(line, "attempt").Int())
			assert.Equal(t, "https://vendor.example/v1/chat/completions?key", gjson.Get(line, "upstream_url").String())
			assert.Equal(t, "present", gjson.Get(line, "up_headers.authorization").String())
			skeleton := gjson.Parse(gjson.Get(line, "skeleton").String())
			assert.Equal(t, "array[1]", skeleton.Get("down.stop_sequences").String())
			assert.Equal(t, "array[1]", skeleton.Get("up.stop").String())
			assert.Equal(t, "absent", skeleton.Get("resp.text").String())
			for _, secret := range []string{"DONE", "Output exactly", "sk-secret", "sk-upstream-secret", "device-abc"} {
				assert.NotContains(t, line, secret)
			}
		})
	}
}

// 客户端断开时流式处理会从另一个协程关闭 resp.Body：读与关并发，骨架只写一次且无数据竞争（配合 -race）
func TestSkeletonTeeConcurrentReadAndClose(t *testing.T) {
	output := captureEventLog(t)
	reader, writer := io.Pipe()
	tee := &skeletonTee{body: reader, stream: true, rec: &skeletonRecord{requestID: "rid-race", status: 200}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 16)
		for {
			if _, err := tee.Read(buf); err != nil {
				return
			}
		}
	}()
	for range 50 {
		_, _ = writer.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n"))
	}
	require.NoError(t, tee.Close())
	_ = tee.Close()
	_ = writer.Close()
	<-done
	waitSkeletonIdle(t)
	assert.Equal(t, 1, strings.Count(output.String(), `"event":"upstream_request"`))
}

// 队列中请求体在途字节超出预算时不再带请求体，骨架里标注 skipped_over_budget
func TestSkeletonDropsBodiesOverInflightBudget(t *testing.T) {
	output := captureEventLog(t)
	skeletonInflightBytes.Add(skeletonInflightBudget)
	t.Cleanup(func() { skeletonInflightBytes.Add(-skeletonInflightBudget) })
	body := []byte(`{"model":"m","messages":[]}`)
	rec := &skeletonRecord{requestID: "rid-budget", status: 500, upProtocol: "openai",
		upGetBody: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }}
	emitSkeleton(rec, &responseShape{})
	waitSkeletonIdle(t)
	var line string
	for l := range strings.SplitSeq(output.String(), "\n") {
		if gjson.Get(l, "request_id").String() == "rid-budget" {
			line = l
		}
	}
	require.NotEmpty(t, line)
	assert.Equal(t, "skipped_over_budget", gjson.Parse(gjson.Get(line, "skeleton").String()).Get("up.body").String())
	assert.EqualValues(t, skeletonInflightBudget, skeletonInflightBytes.Load(), "the rejected job releases its share of the budget")
}
