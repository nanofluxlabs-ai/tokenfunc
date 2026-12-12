package service

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/trace_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// vendorKey 渠道（进货）密钥：任何抓包输出里都不能出现
const vendorKey = "sk-vendor-secret-1234567890"

func TestHeadTailKeepsFirstAndLastBytes(t *testing.T) {
	for _, size := range []int{0, 100, captureHalf, captureHalf + 1, 2 * captureHalf, 3*captureHalf + 777} {
		for _, chunk := range []int{1, 1000, captureHalf + 5} {
			t.Run(fmt.Sprintf("size=%d/chunk=%d", size, chunk), func(t *testing.T) {
				data := make([]byte, size)
				for i := range data {
					data[i] = byte(i % 251)
				}
				buffer := &headTail{}
				for rest := data; len(rest) > 0; {
					n := min(chunk, len(rest))
					_, _ = buffer.Write(rest[:n])
					rest = rest[n:]
				}
				got := buffer.snapshot()
				headLen := min(size, captureHalf)
				tailLen := min(size-headLen, captureHalf)
				assert.Equal(t, data[:headLen], append([]byte{}, got.head...))
				assert.Equal(t, data[size-tailLen:], append([]byte{}, got.tail...))
				assert.Equal(t, int64(size), got.total)
				assert.Equal(t, int64(size-headLen-tailLen), got.omitted)
			})
		}
	}
}

func TestDebugCaptureValidation(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	task := func(id string, expiresIn time.Duration) string {
		return fmt.Sprintf(`{"id":%q,"user_id":22,"reason":"stop 截断排查","expires_at":%d}`, id, now.Add(expiresIn).Unix())
	}

	_, err := trace_setting.ParseDebugCaptures(`[{"id":"a","reason":"x","expires_at":1}]`)
	assert.ErrorContains(t, err, "at least one of channel, user or token")
	_, err = trace_setting.ParseDebugCaptures(`[` + task("a", time.Hour) + `,` + task("a", time.Hour) + `]`)
	assert.ErrorContains(t, err, "duplicate id")
	_, err = trace_setting.ParseDebugCaptures(`[{"id":"a","user_id":1,"reason":" ","expires_at":1}]`)
	assert.ErrorContains(t, err, "reason is required")

	normalized, err := trace_setting.PrepareDebugCapturesForSave(`[`+task("live", time.Hour)+`,`+task("expired", -time.Minute)+`]`, now)
	require.NoError(t, err)
	captures, err := trace_setting.ParseDebugCaptures(normalized)
	require.NoError(t, err)
	require.Len(t, captures, 1, "expired tasks are dropped on save")
	assert.Equal(t, "live", captures[0].ID)

	_, err = trace_setting.PrepareDebugCapturesForSave(`[`+task("long", 25*time.Hour)+`]`, now)
	assert.ErrorContains(t, err, "24 hours")

	var many []string
	for i := range trace_setting.MaxActiveDebugCaptures + 1 {
		many = append(many, task(fmt.Sprintf("t%d", i), time.Hour))
	}
	_, err = trace_setting.PrepareDebugCapturesForSave("["+strings.Join(many, ",")+"]", now)
	assert.ErrorContains(t, err, "too many active")

	// 任务过期后每个实例重建请求策略快照仍成功：时间相关规则不进 BuildRequestPolicy
	snapshot, err := model.BuildRequestPolicy(map[string]string{trace_setting.OptionKeyDebugCaptures: `[` + task("old", -48*time.Hour) + `]`})
	require.NoError(t, err)
	assert.NotNil(t, snapshot)
}

// captureRig 组一条与线上一致的中间件链：BodyStorageCleanup 等价收尾 → 鉴权上下文 → DebugCapture → 响应体过滤 → 模拟 relay
type captureRig struct {
	engine *gin.Engine
	output *syncBuffer
}

func newCaptureRig(t *testing.T, captures string, upstreamBody string) *captureRig {
	t.Helper()
	setting := resetTraceSetting(t)
	setting.SummaryMode = trace_setting.SummaryModeOff
	setting.RecordHeaders = false
	setting.DebugCaptures = captures
	previousRedis := common.RedisEnabled
	common.RedisEnabled = false
	// 进度与计数是进程级状态：按本用例的任务 id 清零，保证重复运行（-count=N）互不影响
	parsed, err := trace_setting.ParseDebugCaptures(captures)
	require.NoError(t, err)
	for _, capture := range parsed {
		captureLocalMu.Lock()
		delete(captureLocalProgress, capture.ID)
		captureLocalMu.Unlock()
		counters := captureCounterFor(capture.ID)
		counters.count.Store(0)
		counters.skipped.Store(0)
		counters.dropped.Store(0)
	}
	t.Cleanup(func() { common.RedisEnabled = previousRedis })
	output := captureEventLog(t)
	// 清理按注册的逆序执行：先等后台写出完成，再恢复日志输出，避免写出协程与恢复操作竞争
	t.Cleanup(func() {
		require.Eventually(t, func() bool { return capturePending.Load() == 0 }, 3*time.Second, 10*time.Millisecond)
	})

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		defer common.CleanupBodyStorage(c)
		c.Next()
	})
	engine.Use(func(c *gin.Context) {
		c.Set(common.RequestIdKey, c.GetHeader("X-Test-Rid"))
		c.Set(string(constant.ContextKeyUserId), 22)
		c.Set(string(constant.ContextKeyTokenId), 7)
		c.Next()
	})
	engine.Use(func(c *gin.Context) {
		session := BeginDebugCapture(c)
		if session == nil {
			c.Next()
			return
		}
		defer FinishDebugCapture(c, session)
		c.Next()
	})
	engine.POST("/v1/chat/completions", func(c *gin.Context) {
		storage, err := common.GetBodyStorage(c)
		require.NoError(t, err)
		body, err := storage.Bytes()
		require.NoError(t, err)
		req, err := http.NewRequest(http.MethodPost, "https://vendor.example/v1/chat/completions", bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer sk-upstream-secret")
		// 渠道 header_override 常把供应商密钥放进自定义头：关键词头只记头名（值 ***），无关键词的头按渠道密钥原文擦除
		req.Header.Set("Ocp-Apim-Subscription-Key", vendorKey)
		req.Header.Set("X-Vendor-Route", "pool-a/"+vendorKey)
		resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(upstreamBody))}
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 34, ChannelType: 1, ApiKey: vendorKey}}
		BeginUpstreamAttempt(c)
		CaptureUpstreamResponseTrace(c, info, req, resp)
		upstream, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		// 模拟响应体过滤：去掉上游私有字段，客户端收到的与上游原始响应不同
		c.Data(http.StatusOK, "application/json", bytes.ReplaceAll(upstream, []byte(`,"routing":"vendor-pool-3"`), nil))
	})
	return &captureRig{engine: engine, output: output}
}

func (r *captureRig) send(t *testing.T, rid, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-client-secret")
	req.Header.Set("X-Test-Rid", rid)
	recorder := httptest.NewRecorder()
	r.engine.ServeHTTP(recorder, req)
	require.Equal(t, http.StatusOK, recorder.Code)
}

// captureLines 某个请求写出的 debug_capture 行，按 part 分组
func (r *captureRig) captureLines(rid string) map[string][]gjson.Result {
	parts := map[string][]gjson.Result{}
	for line := range strings.SplitSeq(r.output.String(), "\n") {
		if gjson.Get(line, "event").String() == debugCaptureEvent && gjson.Get(line, "request_id").String() == rid {
			parts[gjson.Get(line, "part").String()] = append(parts[gjson.Get(line, "part").String()], gjson.Parse(line))
		}
	}
	return parts
}

func TestDebugCaptureFourPartsThroughMiddleware(t *testing.T) {
	expires := time.Now().Add(time.Hour).Unix()
	captures := fmt.Sprintf(`[{"id":"cap-user","user_id":22,"channel_id":34,"reason":"t","expires_at":%d},
		{"id":"cap-other-user","user_id":99,"reason":"t","expires_at":%d},
		{"id":"cap-other-channel","channel_id":35,"reason":"t","expires_at":%d}]`, expires, expires, expires)
	upstream := `{"choices":[{"message":{"content":"hello"}}],"routing":"vendor-pool-3"}`
	rig := newCaptureRig(t, captures, upstream)

	big := strings.Repeat("x", 3*captureHalf)
	rig.send(t, "rid-cap", `{"model":"glm","echo":"`+vendorKey+`","messages":[{"role":"user","content":"`+big+`END"}]}`)

	var parts map[string][]gjson.Result
	require.Eventually(t, func() bool {
		parts = rig.captureLines("rid-cap")
		return len(parts) == 4
	}, 3*time.Second, 20*time.Millisecond)

	for part, lines := range parts {
		for _, line := range lines {
			assert.Equal(t, []any{"cap-user"}, line.Get("capture_ids").Value(), part)
			assert.LessOrEqual(t, len(line.Raw), captureLineMax+200, "every line stays under the container log line limit")
			assert.NotContains(t, line.Raw, "sk-client-secret")
			assert.NotContains(t, line.Raw, "sk-upstream-secret")
			assert.NotContains(t, line.Raw, vendorKey, "the channel key never reaches the capture log")
		}
	}
	downReq := parts["down_req"]
	assert.Equal(t, "***", downReq[0].Get("headers.authorization").String())
	assert.True(t, downReq[0].Get("truncated").Bool())
	assert.EqualValues(t, len(`{"model":"glm","echo":"`+vendorKey+`","messages":[{"role":"user","content":"`+big+`END"}]}`)-2*captureHalf, downReq[0].Get("omitted").Int())
	assert.Equal(t, `END"}]}`, lastSegmentSuffix(downReq, 7), "tail keeps the end of the body")

	assert.Contains(t, joinContent(parts["up_resp"]), `"routing":"vendor-pool-3"`, "③ is the raw upstream response")
	assert.NotContains(t, joinContent(parts["down_resp"]), "routing", "④ is what the client actually received")
	assert.EqualValues(t, 200, parts["down_resp"][0].Get("status").Int())
	assert.Equal(t, "https://vendor.example/v1/chat/completions", parts["up_req"][0].Get("upstream_url").String())
	assert.Equal(t, "***", parts["up_req"][0].Get("headers.ocp-apim-subscription-key").String())
	assert.Equal(t, "pool-a/***", parts["up_req"][0].Get("headers.x-vendor-route").String())
	assert.Contains(t, joinContent(parts["up_req"]), `"echo":"***"`, "the key inside the upstream body is scrubbed too")

	require.Eventually(t, func() bool {
		flushCaptureCounters()
		return GetDebugCaptureProgress([]string{"cap-user"})["cap-user"].Count == 1
	}, 3*time.Second, 20*time.Millisecond)
	progress := GetDebugCaptureProgress([]string{"cap-user", "cap-other-user"})
	assert.Equal(t, "rid-cap", progress["cap-user"].LastRequestID)
	assert.Zero(t, progress["cap-other-user"].Count)
	assert.Zero(t, captureInflight.Load(), "concurrency slot released at request end")
}

func TestDebugCaptureSkipsWhenConcurrencyFull(t *testing.T) {
	captures := fmt.Sprintf(`[{"id":"cap-full","user_id":22,"reason":"t","expires_at":%d}]`, time.Now().Add(time.Hour).Unix())
	rig := newCaptureRig(t, captures, `{"choices":[]}`)
	previous := captureMaxConcurrent
	captureMaxConcurrent = 0
	t.Cleanup(func() { captureMaxConcurrent = previous })

	rig.send(t, "rid-skip", `{"model":"glm"}`)
	require.Eventually(t, func() bool {
		flushCaptureCounters()
		return GetDebugCaptureProgress([]string{"cap-full"})["cap-full"].Skipped == 1
	}, 3*time.Second, 20*time.Millisecond)
	assert.Empty(t, rig.captureLines("rid-skip"))
	assert.Zero(t, captureInflight.Load())
}

func joinContent(lines []gjson.Result) string {
	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].Get("seq").Int() != lines[j].Get("seq").Int() {
			return lines[i].Get("seq").Int() < lines[j].Get("seq").Int()
		}
		return lines[i].Get("split").String() < lines[j].Get("split").String()
	})
	var builder strings.Builder
	for _, line := range lines {
		builder.WriteString(line.Get("content").String())
	}
	return builder.String()
}

func lastSegmentSuffix(lines []gjson.Result, n int) string {
	content := joinContent(lines)
	if len(content) < n {
		return content
	}
	return content[len(content)-n:]
}

func TestDebugCaptureReleasesSlotOnPanicAndIsFreeWithoutTasks(t *testing.T) {
	captures := fmt.Sprintf(`[{"id":"cap-panic","user_id":22,"reason":"t","expires_at":%d}]`, time.Now().Add(time.Hour).Unix())
	rig := newCaptureRig(t, captures, `{"choices":[]}`)
	rig.engine.POST("/panic", func(c *gin.Context) {
		BeginUpstreamAttempt(c)
		req, _ := http.NewRequest(http.MethodPost, "https://vendor.example/x", strings.NewReader(`{}`))
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 34}}
		CaptureUpstreamResponseTrace(c, info, req, &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))})
		panic("handler exploded")
	})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/panic", strings.NewReader(`{}`))
	assert.Panics(t, func() { rig.engine.ServeHTTP(recorder, request) })
	assert.Zero(t, captureInflight.Load(), "slot released by the deferred finish even when the handler panics")

	setting := trace_setting.SettingForTest()
	setting.DebugCaptures = "[]"
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	allocs := testing.AllocsPerRun(100, func() {
		if BeginDebugCapture(c) != nil {
			t.Fatal("no session expected without tasks")
		}
	})
	assert.Zero(t, allocs, "no active tasks means zero work on the hot path")
}

func TestDebugCaptureSaveStampsCreatorServerSide(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	before := []trace_setting.DebugCapture{{ID: "old", UserID: 22, Reason: "r", CreatedBy: 7, CreatedAt: 100, ExpiresAt: now.Unix() + 60}}
	after := []trace_setting.DebugCapture{
		{ID: "old", UserID: 22, Reason: "r", CreatedBy: 999, CreatedAt: 1, ExpiresAt: now.Unix() + 60},
		{ID: "new", UserID: 23, Reason: "r", CreatedBy: 999, CreatedAt: 1, ExpiresAt: now.Unix() + 60},
	}
	stamped := trace_setting.StampDebugCaptures(after, before, 5, now)
	assert.Equal(t, [2]any{7, int64(100)}, [2]any{stamped[0].CreatedBy, stamped[0].CreatedAt}, "existing tasks keep their creator")
	assert.Equal(t, [2]any{5, now.Unix()}, [2]any{stamped[1].CreatedBy, stamped[1].CreatedAt}, "new tasks are stamped by the server")
}

func TestCaptureScrubMasksSecretSplitAtHeadTailBoundary(t *testing.T) {
	// 头部以密钥前半段结尾、尾部以后半段开头（中间被省略）：两段残片都要遮掉
	job := &captureJobBase{
		secrets: appendChannelSecrets(nil, vendorKey),
		body:    capturedBody{head: []byte("prefix " + vendorKey[:10]), tail: []byte(vendorKey[12:] + " suffix"), omitted: 100},
	}
	scrubCaptureJob(job)
	assert.Equal(t, "prefix ***", string(job.body.head))
	assert.Equal(t, "*** suffix", string(job.body.tail))

	// 没有省略时头尾相连：密钥跨在切点上也整段替换
	contiguous := &captureJobBase{
		secrets: appendChannelSecrets(nil, vendorKey),
		body:    capturedBody{head: []byte("a " + vendorKey[:10]), tail: []byte(vendorKey[10:] + " b")},
	}
	scrubCaptureJob(contiguous)
	assert.Equal(t, "a *** b", string(contiguous.body.head)+string(contiguous.body.tail))
}
