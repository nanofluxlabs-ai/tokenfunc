package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/trace_setting"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// 调用追踪 L2 骨架（TokenFunc 二开）：每次上游尝试结束时写一条系统日志 event:"upstream_request"，
// 记录下游请求 / 上游请求 / 上游响应三段的形态（参数、结构、长度、finish、usage），不含任何原文，
// 经 CLS 采集后按 request_id + attempt 查询。设计见 docs/tokenfunc/request-tracing.md §5。
//
// 并发约束：流式处理在客户端断开时会从另一个协程关闭 resp.Body，所以收尾逻辑只使用创建时复制下来的值，
// 不访问 *gin.Context（gin 的 Context 来自对象池，请求结束后会被复用）。

const (
	ginKeyUpstreamAttempt = "tokenfunc_upstream_attempt"

	// skeletonBodyMax 请求体超过该大小时只记顶层数值参数
	skeletonBodyMax = 4 << 20
	// skeletonMax 骨架 JSON 序列化后上限
	skeletonMax = 4096
	// skeletonMessagesKeep 消息超过 2 倍该值时只保留首尾各这么多条
	skeletonMessagesKeep = 20
	// skeletonResponseBufferMax 非流式响应最多缓冲这么多字节用于解析形态
	skeletonResponseBufferMax = 2 << 20
	// skeletonLineMax SSE 单行最多缓冲这么多字节，超出的行跳过
	skeletonLineMax = 1 << 20
	// skeletonEnumMax 枚举类字符串参数原样保留时的长度上限
	skeletonEnumMax = 64
)

// skeletonEnumKeys 取值是枚举 / 模型名、不含客户内容的字符串参数，原样保留
var skeletonEnumKeys = map[string]struct{}{
	"model": {}, "type": {}, "effort": {}, "summary": {}, "reasoning_effort": {}, "service_tier": {},
	"tool_choice": {}, "truncation": {}, "verbosity": {}, "mode": {}, "role": {}, "format": {},
	"response_mime_type": {}, "responseMimeType": {}, "media_resolution": {}, "mediaResolution": {},
}

// skeletonPresenceKeys 终端用户 / 会话标识与客户业务 schema：只记「存在」
var skeletonPresenceKeys = map[string]struct{}{
	"user": {}, "user_id": {}, "safety_identifier": {}, "prompt_cache_key": {}, "previous_response_id": {},
	"json_schema": {}, "schema": {}, "responseSchema": {}, "response_schema": {}, "parameters": {},
	"input_schema": {}, "cached_content": {}, "cachedContent": {}, "conversation": {},
}

// skeletonStopKeys stop 序列只记类型与个数：stop 这次的问题（字符串 vs 数组）靠形态即可看出
var skeletonStopKeys = map[string]struct{}{"stop": {}, "stop_sequences": {}, "stopSequences": {}}

// skeletonMetaKeys 统计消息总字符数时跳过的结构字段
var skeletonMetaKeys = map[string]struct{}{
	"type": {}, "role": {}, "id": {}, "tool_use_id": {}, "call_id": {}, "tool_call_id": {}, "name": {},
	"signature": {}, "media_type": {}, "mime_type": {}, "mimeType": {}, "data": {}, "url": {}, "detail": {},
	"cache_control": {}, "status": {}, "index": {},
}

// skeletonMediaTypes 计为媒体的内容块类型（另记数量与字节数）
var skeletonMediaTypes = map[string]struct{}{
	"image": {}, "image_url": {}, "input_image": {}, "document": {}, "input_audio": {}, "input_file": {},
	"file": {}, "inlineData": {}, "fileData": {}, "audio": {},
}

// skeletonRecord 一次上游尝试的骨架素材，在请求协程里复制好，收尾时不再访问 gin.Context
type skeletonRecord struct {
	requestID         string
	attempt           int
	channelID         int
	channelType       int
	url               string
	method            string
	headerNames       []string
	headers           map[string]string
	upstreamRequestID string
	start             time.Time
	status            int
	isStream          bool
	downProtocol      string
	upProtocol        string
	downStorage       common.BodyStorage
	upGetBody         func() (io.ReadCloser, error)
}

// skeletonMode 当前尝试渠道的骨架档位：渠道覆盖优先于全局
func skeletonMode(c *gin.Context) string {
	if value, ok := c.Get(string(constant.ContextKeyChannelTraceOverride)); ok {
		if override, _ := value.(*trace_setting.TraceOverride); override != nil && override.SkeletonMode != "" {
			return override.SkeletonMode
		}
	}
	return trace_setting.Current().SkeletonMode
}

// newSkeletonRecord 在请求协程里复制骨架需要的上下文
func newSkeletonRecord(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request, status int) *skeletonRecord {
	rec := &skeletonRecord{
		requestID:         c.GetString(common.RequestIdKey),
		attempt:           c.GetInt(ginKeyUpstreamAttempt),
		upstreamRequestID: c.GetString(common.UpstreamRequestIdKey),
		status:            status,
		start:             time.Now(),
	}
	if value, ok := c.Get(ginKeyUpstreamAttemptStart); ok {
		if start, ok := value.(time.Time); ok {
			rec.start = start
		}
	}
	if info != nil {
		rec.channelID = info.ChannelId
		rec.channelType = info.ChannelType
		rec.isStream = info.IsStream
		rec.downProtocol = string(info.RelayFormat)
		rec.upProtocol = string(info.GetFinalRequestRelayFormat())
	}
	if req != nil {
		rec.method = req.Method
		rec.upGetBody = req.GetBody
		if req.URL != nil {
			rec.url = sanitizeTraceURL(req)
		}
		matcher := trace_setting.RequestHeaderMatcher()
		for name, values := range req.Header {
			rec.headerNames = append(rec.headerNames, strings.ToLower(name))
			if len(values) == 0 || !(matcher.Match(name) || trace_setting.IsCredentialHeader(name)) {
				continue
			}
			if rec.headers == nil {
				rec.headers = make(map[string]string)
			}
			rec.headers[strings.ToLower(name)] = traceHeaderValue(name, values[0])
		}
		slices.Sort(rec.headerNames)
	}
	if value, ok := c.Get(common.KeyBodyStorage); ok {
		rec.downStorage, _ = value.(common.BodyStorage)
	}
	// 渠道 header_override 可能把密钥放进自定义头或 URL：出现渠道密钥原文的一律替换
	if info != nil {
		if secrets := appendChannelSecrets(nil, info.ApiKey); len(secrets) > 0 {
			rec.url = scrubSecrets(rec.url, secrets)
			for name, value := range rec.headers {
				rec.headers[name] = scrubSecrets(value, secrets)
			}
		}
	}
	return rec
}

// sanitizeTraceURL 上游 URL 只保留 scheme + host + path，query 只保留参数名（值可能是密钥）
func sanitizeTraceURL(req *http.Request) string {
	u := req.URL
	out := u.Scheme + "://" + u.Host + u.Path
	if u.RawQuery == "" {
		return out
	}
	names := make([]string, 0)
	for name := range u.Query() {
		names = append(names, name)
	}
	slices.Sort(names)
	return out + "?" + strings.Join(names, "&")
}

// attachSkeleton 收到上游响应时调用：按档位决定是否记录，需要时把 resp.Body 换成边读边统计形态的 tee。
// errors 档只记录上游状态码 >= 400 的尝试（这类响应体很小），避免为正常流量解析响应。
func attachSkeleton(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request, resp *http.Response) {
	mode := skeletonMode(c)
	if mode == trace_setting.SkeletonModeOff || resp == nil || resp.Body == nil {
		return
	}
	if mode == trace_setting.SkeletonModeErrors && resp.StatusCode < http.StatusBadRequest {
		return
	}
	tee := &skeletonTee{
		body:    resp.Body,
		rec:     newSkeletonRecord(c, info, req, resp.StatusCode),
		stream:  strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream"),
		encoded: resp.Header.Get("Content-Encoding") != "",
	}
	resp.Body = tee
}

// RecordUpstreamAttemptFailure 上游连接失败（没有响应）时调用：errors / all 档都记录一条骨架，命中抓包任务时抓上游请求
func RecordUpstreamAttemptFailure(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request) {
	if c == nil {
		return
	}
	if skeletonMode(c) != trace_setting.SkeletonModeOff {
		emitSkeleton(newSkeletonRecord(c, info, req, 0), &responseShape{transportFailed: true})
	}
	captureAttempt(c, info, req, nil)
}

// skeletonTee 包装上游响应体：读取时累积响应形态，Close 时写骨架日志（只写一次）
type skeletonTee struct {
	body    io.ReadCloser
	rec     *skeletonRecord
	stream  bool
	encoded bool

	mu       sync.Mutex
	shape    responseShape
	line     []byte
	skipLine bool
	buf      []byte
	once     sync.Once
}

func (t *skeletonTee) Read(p []byte) (int, error) {
	n, err := t.body.Read(p)
	t.mu.Lock()
	if n > 0 && !t.encoded {
		t.consume(p[:n])
	}
	if err != nil && err != io.EOF {
		t.shape.readFailed = true
	}
	t.mu.Unlock()
	return n, err
}

func (t *skeletonTee) Close() error {
	err := t.body.Close()
	t.once.Do(func() {
		t.mu.Lock()
		if !t.stream && !t.encoded && len(t.buf) > 0 {
			t.shape.feedBody(t.buf)
		}
		shape := t.shape
		t.buf, t.line = nil, nil
		t.mu.Unlock()
		shape.encoded = t.encoded
		emitSkeleton(t.rec, &shape)
	})
	return err
}

// consume 流式按行解析 SSE 的 data 行；非流式缓冲到上限后整体解析
func (t *skeletonTee) consume(chunk []byte) {
	if !t.stream {
		if len(t.buf)+len(chunk) > skeletonResponseBufferMax {
			t.shape.truncated = true
			return
		}
		t.buf = append(t.buf, chunk...)
		return
	}
	for len(chunk) > 0 {
		idx := bytes.IndexByte(chunk, '\n')
		if idx < 0 {
			if !t.skipLine {
				if len(t.line)+len(chunk) > skeletonLineMax {
					t.skipLine, t.line, t.shape.truncated = true, t.line[:0], true
				} else {
					t.line = append(t.line, chunk...)
				}
			}
			return
		}
		if !t.skipLine {
			t.line = append(t.line, chunk[:idx]...)
			t.shape.feedSSELine(t.line)
		}
		t.line, t.skipLine = t.line[:0], false
		chunk = chunk[idx+1:]
	}
}

// responseShape 上游响应形态的累积结果
type responseShape struct {
	finish          string
	errorType       string
	textChars       int
	reasoningChars  int
	toolArgChars    int
	toolCalls       int
	events          int
	usage           map[string]any
	truncated       bool
	readFailed      bool
	encoded         bool
	transportFailed bool
	nonJSON         bool
}

func (r *responseShape) feedSSELine(line []byte) {
	text := strings.TrimSpace(string(line))
	payload, ok := strings.CutPrefix(text, "data:")
	if !ok {
		return
	}
	payload = strings.TrimSpace(payload)
	if payload == "" || payload == "[DONE]" {
		return
	}
	if !gjson.Valid(payload) {
		r.nonJSON = true
		return
	}
	r.events++
	r.feed(gjson.Parse(payload))
}

func (r *responseShape) feedBody(body []byte) {
	if !gjson.ValidBytes(body) {
		r.nonJSON = true
		return
	}
	r.feed(gjson.ParseBytes(body))
}

// responsesDuplicateEvents Responses API 的这些事件会重复携带前面 delta 已经出现过的内容，不重复计数
var responsesDuplicateEvents = map[string]struct{}{
	"response.completed": {}, "response.done": {}, "response.incomplete": {}, "response.failed": {},
	"response.output_item.done": {}, "response.content_part.done": {}, "response.output_text.done": {},
	"response.reasoning_summary_text.done": {}, "response.reasoning_text.done": {},
	"response.function_call_arguments.done": {}, "response.reasoning_summary_part.done": {},
	"response.created": {}, "response.in_progress": {},
}

// feed 协议无关地累积一个 JSON 对象（OpenAI Chat / Claude Messages / Responses / Gemini）
func (r *responseShape) feed(obj gjson.Result) {
	if errObj := obj.Get("error"); errObj.Exists() && errObj.Type != gjson.Null {
		// 只记错误类型 / 代码，不记 message（可能回显客户内容）
		r.errorType = firstNonEmpty(errObj.Get("type").String(), errObj.Get("code").String(), errObj.Get("status").String(), "error")
	}
	for _, path := range []string{"usage", "usageMetadata", "response.usage", "message.usage"} {
		if usage := obj.Get(path); usage.IsObject() {
			if r.usage == nil {
				r.usage = map[string]any{}
			}
			collectNumericLeaves(usage, "", r.usage)
		}
	}
	for _, path := range []string{"choices.#.finish_reason", "candidates.#.finishReason"} {
		for _, value := range obj.Get(path).Array() {
			if value.String() != "" {
				r.finish = value.String()
			}
		}
	}
	for _, path := range []string{"stop_reason", "delta.stop_reason", "message.stop_reason"} {
		if value := obj.Get(path).String(); value != "" {
			r.finish = value
		}
	}
	event := obj.Get("type").String()
	if strings.HasPrefix(event, "response.") {
		if status := obj.Get("response.status").String(); status != "" && status != "in_progress" {
			r.finish = status
		}
		if _, duplicate := responsesDuplicateEvents[event]; duplicate {
			return
		}
		delta := utf8.RuneCountInString(obj.Get("delta").String())
		switch {
		case event == "response.function_call_arguments.delta":
			r.toolArgChars += delta
		case strings.Contains(event, "reasoning") && strings.HasSuffix(event, ".delta"):
			r.reasoningChars += delta
		case strings.HasSuffix(event, "output_text.delta"):
			r.textChars += delta
		case event == "response.output_item.added" && obj.Get("item.type").String() == "function_call":
			r.toolCalls++
		}
		return
	}
	r.walk(obj, 0)
}

// walk 统计正文 / 推理 / 工具调用的字符数与次数
func (r *responseShape) walk(value gjson.Result, depth int) {
	if depth > 8 {
		return
	}
	if value.IsArray() {
		for _, item := range value.Array() {
			r.walk(item, depth+1)
		}
		return
	}
	if !value.IsObject() {
		return
	}
	switch value.Get("type").String() {
	case "tool_use", "function_call", "server_tool_use":
		r.toolCalls++
	}
	if value.Get("functionCall").Exists() {
		r.toolCalls++
	}
	thought := value.Get("thought").Bool()
	value.ForEach(func(key, child gjson.Result) bool {
		name := key.String()
		if child.Type == gjson.String {
			length := utf8.RuneCountInString(child.String())
			switch name {
			case "text":
				if thought {
					r.reasoningChars += length
				} else {
					r.textChars += length
				}
			case "content":
				r.textChars += length
			case "thinking", "reasoning_content", "reasoning":
				r.reasoningChars += length
			case "partial_json", "arguments":
				r.toolArgChars += length
			}
			return true
		}
		if name == "tool_calls" && child.IsArray() {
			for _, call := range child.Array() {
				if call.Get("id").String() != "" {
					r.toolCalls++
				}
			}
		}
		if name == "usage" || name == "usageMetadata" || name == "error" {
			return true
		}
		r.walk(child, depth+1)
		return true
	})
}

func (r *responseShape) toMap(status int) map[string]any {
	out := map[string]any{"status": status}
	if r.transportFailed {
		out["error"] = "transport_failed"
		return out
	}
	if r.encoded {
		out["encoded"] = true
		return out
	}
	if r.finish != "" {
		out["finish"] = r.finish
	}
	if r.errorType != "" {
		out["error"] = r.errorType
	}
	if r.textChars > 0 {
		out["text"] = r.textChars
	} else {
		out["text"] = "absent"
	}
	if r.reasoningChars > 0 {
		out["reasoning"] = r.reasoningChars
	}
	if r.toolCalls > 0 {
		out["tool_calls"] = r.toolCalls
	}
	if r.toolArgChars > 0 {
		out["tool_args"] = r.toolArgChars
	}
	if len(r.usage) > 0 {
		out["usage"] = r.usage
	}
	if r.events > 0 {
		out["events"] = r.events
	}
	if r.truncated {
		out["truncated"] = true
	}
	if r.readFailed {
		out["read_failed"] = true
	}
	if r.nonJSON {
		out["non_json"] = true
	}
	return out
}

// collectNumericLeaves 把 usage 里的数值字段拍平成 a.b 形式
func collectNumericLeaves(value gjson.Result, prefix string, out map[string]any) {
	value.ForEach(func(key, child gjson.Result) bool {
		name := key.String()
		if prefix != "" {
			name = prefix + "." + name
		}
		switch {
		case child.Type == gjson.Number:
			out[name] = child.Value()
		case child.IsObject() && prefix == "":
			collectNumericLeaves(child, name, out)
		}
		return true
	})
}

// skeletonJob 交给后台协程的骨架素材：请求体已在请求协程里取好，后台只做解析、序列化与写日志
type skeletonJob struct {
	rec      *skeletonRecord
	shape    responseShape
	upBody   []byte
	upOK     bool
	downBody []byte
	downOK   bool
	// overBudget 在途字节超出预算：不带请求体，骨架里标注 skipped
	overBudget bool
	bytes      int64
	latency    int64
}

const (
	skeletonWorkers   = 2
	skeletonQueueSize = 256
	// skeletonInflightBudget 队列中请求体（上游副本 + 下游引用）的在途总字节上限。
	// 下游引用让已关闭的内存存储数组继续存活、不在内存统计里，必须单独封顶
	skeletonInflightBudget = 64 << 20
)

var (
	skeletonQueue     chan *skeletonJob
	skeletonStartOnce sync.Once
	// skeletonDropped 后台队列满时丢弃的骨架数（只做观测）
	skeletonDropped atomic.Int64
	// skeletonPending 已入队尚未写完的骨架数（测试据此等待）
	skeletonPending atomic.Int64
	// skeletonInflightBytes 队列中请求体的在途字节
	skeletonInflightBytes atomic.Int64
)

// emitSkeleton 在请求协程里只做必须同步的部分：取上游请求体（经 GetBody 重读，请求体存储会在请求结束时关闭）
// 与下游请求体的只读引用；解析形态、序列化与写日志交给后台，避免拖慢客户端拿到响应。
func emitSkeleton(rec *skeletonRecord, shape *responseShape) {
	job := &skeletonJob{rec: rec, shape: *shape, latency: time.Since(rec.start).Milliseconds()}
	if rec.upGetBody != nil {
		if reader, err := rec.upGetBody(); err == nil {
			job.upBody, _ = io.ReadAll(io.LimitReader(reader, skeletonBodyMax+1))
			_ = reader.Close()
			job.upOK = true
		}
	}
	if rec.downStorage != nil && (!rec.downStorage.IsDisk() || rec.downStorage.Size() <= skeletonBodyMax) {
		// 内存存储返回只读切片且关闭时不清空底层数组，后台读取安全
		if body, err := rec.downStorage.Bytes(); err == nil {
			job.downBody, job.downOK = body, true
		}
	}
	job.bytes = int64(len(job.upBody) + len(job.downBody))
	if skeletonInflightBytes.Add(job.bytes) > skeletonInflightBudget {
		// 超出在途预算：放下请求体（只记响应形态与元信息），避免日志写得慢时请求体在队列里堆积
		skeletonInflightBytes.Add(-job.bytes)
		job.upBody, job.downBody, job.bytes = nil, nil, 0
		job.upOK, job.downOK, job.overBudget = false, false, true
	}
	skeletonStartOnce.Do(func() {
		skeletonQueue = make(chan *skeletonJob, skeletonQueueSize)
		for range skeletonWorkers {
			go runSkeletonWorker()
		}
	})
	skeletonPending.Add(1)
	select {
	case skeletonQueue <- job:
	default:
		skeletonPending.Add(-1)
		skeletonInflightBytes.Add(-job.bytes)
		skeletonDropped.Add(1)
	}
}

func runSkeletonWorker() {
	for job := range skeletonQueue {
		writeSkeleton(job)
		skeletonInflightBytes.Add(-job.bytes)
		job.upBody, job.downBody = nil, nil
		skeletonPending.Add(-1)
	}
}

// writeSkeleton 组装 down / up / resp 三段并写系统日志
func writeSkeleton(job *skeletonJob) {
	defer func() {
		if r := recover(); r != nil {
			common.SysError(fmt.Sprintf("trace skeleton recovered from panic: %v", r))
		}
	}()
	rec := job.rec
	skeleton := map[string]any{"resp": job.shape.toMap(rec.status)}
	up := map[string]any{"protocol": rec.upProtocol, "body": "unavailable"}
	if job.overBudget {
		up["body"] = "skipped_over_budget"
	}
	if job.upOK {
		up = RequestShape(job.upBody, rec.upProtocol)
	}
	skeleton["up"] = up
	if job.downOK {
		down := RequestShape(job.downBody, rec.downProtocol)
		if !shapesEqualIgnoringProtocol(down, up) {
			skeleton["down"] = down
		}
	}
	encoded := fitSkeleton(skeleton)

	fields := map[string]any{
		logger.FieldRequestID: rec.requestID,
		"attempt":             rec.attempt,
		logger.FieldChannelID: rec.channelID,
		"channel_type":        rec.channelType,
		"upstream_url":        rec.url,
		"method":              rec.method,
		"up_header_names":     rec.headerNames,
		"is_stream":           rec.isStream,
		"status":              rec.status,
		"latency_ms":          job.latency,
		"skeleton":            encoded,
	}
	if len(rec.headers) > 0 {
		fields["up_headers"] = rec.headers
	}
	if rec.upstreamRequestID != "" {
		fields[logger.FieldUpstreamReqID] = rec.upstreamRequestID
	}
	logger.LogEvent(context.Background(), logger.EventUpstreamRequest, fields)
}

// fitSkeleton 序列化骨架并保证不超过上限：依次压缩消息序列、丢弃下游段、只保留顶层数值参数
func fitSkeleton(skeleton map[string]any) string {
	encoded, _ := common.Marshal(skeleton)
	if len(encoded) <= skeletonMax {
		return string(encoded)
	}
	for _, key := range []string{"down", "up"} {
		if shape, ok := skeleton[key].(map[string]any); ok {
			for field, value := range shape {
				if seq, ok := value.(messageSequence); ok {
					shape[field] = seq.compact(5)
				}
			}
		}
	}
	if encoded, _ = common.Marshal(skeleton); len(encoded) <= skeletonMax {
		return string(encoded)
	}
	delete(skeleton, "down")
	if encoded, _ = common.Marshal(skeleton); len(encoded) <= skeletonMax {
		return string(encoded)
	}
	if up, ok := skeleton["up"].(map[string]any); ok {
		for field, value := range up {
			switch value.(type) {
			case string, float64, bool, nil, int:
			default:
				delete(up, field)
			}
		}
		up["trimmed"] = true
	}
	encoded, _ = common.Marshal(skeleton)
	return string(encoded)
}

func shapesEqualIgnoringProtocol(a, b map[string]any) bool {
	if a == nil || b == nil {
		return false
	}
	ca, cb := make(map[string]any, len(a)), make(map[string]any, len(b))
	for k, v := range a {
		if k != "protocol" {
			ca[k] = v
		}
	}
	for k, v := range b {
		if k != "protocol" {
			cb[k] = v
		}
	}
	ea, _ := common.Marshal(ca)
	eb, _ := common.Marshal(cb)
	return string(ea) == string(eb)
}

// RequestShape 计算请求体的形态：参数原样或只记类型，消息只记角色与内容块类型序列，不含任何原文
func RequestShape(body []byte, protocol string) map[string]any {
	shape := map[string]any{"protocol": protocol}
	if len(body) == 0 {
		shape["body"] = "empty"
		return shape
	}
	if len(body) > skeletonBodyMax {
		shape["bytes"] = len(body)
		// 超大请求体只取顶层数值参数，避免完整遍历
		for _, key := range []string{"model", "max_tokens", "max_completion_tokens", "max_output_tokens", "stream", "temperature"} {
			if value := gjson.GetBytes(body, key); value.Exists() {
				shape[key] = scalarShape(key, value)
			}
		}
		return shape
	}
	if !gjson.ValidBytes(body) {
		shape["body"] = "non_json"
		shape["bytes"] = len(body)
		return shape
	}
	stats := &messageStats{}
	gjson.ParseBytes(body).ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		switch name {
		case "messages", "input", "contents":
			if value.IsArray() {
				shape[name] = buildMessageSequence(value, stats)
			} else {
				shape[name] = contentShape(value, stats)
			}
		case "system", "instructions", "systemInstruction", "system_instruction", "prompt":
			shape[name] = contentShape(value, stats)
		case "tools":
			shape[name] = toolsShape(value)
		default:
			shape[name] = valueShape(name, value, 0)
		}
		return true
	})
	if stats.chars > 0 {
		shape["chars"] = stats.chars
	}
	if stats.mediaCount > 0 {
		shape["media"] = fmt.Sprintf("%d, %d bytes", stats.mediaCount, stats.mediaBytes)
	}
	return shape
}

// valueShape 非消息字段：数值 / 布尔原样，枚举字符串原样，其余字符串只记类型，标识与 schema 只记存在
func valueShape(key string, value gjson.Result, depth int) any {
	if _, ok := skeletonPresenceKeys[key]; ok {
		return "present"
	}
	if _, ok := skeletonStopKeys[key]; ok {
		if value.IsArray() {
			return fmt.Sprintf("array[%d]", len(value.Array()))
		}
		return gjsonTypeName(value)
	}
	switch {
	case value.IsObject():
		if depth >= 3 {
			return "object"
		}
		out := map[string]any{}
		value.ForEach(func(k, v gjson.Result) bool {
			out[k.String()] = valueShape(k.String(), v, depth+1)
			return true
		})
		return out
	case value.IsArray():
		return fmt.Sprintf("array[%d]", len(value.Array()))
	}
	return scalarShape(key, value)
}

func scalarShape(key string, value gjson.Result) any {
	switch value.Type {
	case gjson.Number, gjson.True, gjson.False, gjson.Null:
		return value.Value()
	case gjson.String:
		if _, ok := skeletonEnumKeys[key]; ok && len(value.String()) <= skeletonEnumMax {
			return value.String()
		}
		return "string"
	}
	return gjsonTypeName(value)
}

func gjsonTypeName(value gjson.Result) string {
	switch {
	case value.IsArray():
		return "array"
	case value.IsObject():
		return "object"
	}
	switch value.Type {
	case gjson.String:
		return "string"
	case gjson.Number:
		return "number"
	case gjson.True, gjson.False:
		return "bool"
	}
	return "null"
}

// toolsShape 工具只记数量与类型，不记名称与参数 schema
func toolsShape(value gjson.Result) string {
	if !value.IsArray() {
		return gjsonTypeName(value)
	}
	counts := map[string]int{}
	var order []string
	add := func(kind string, n int) {
		if _, ok := counts[kind]; !ok {
			order = append(order, kind)
		}
		counts[kind] += n
	}
	for _, tool := range value.Array() {
		switch {
		case tool.Get("functionDeclarations").IsArray():
			add("function", len(tool.Get("functionDeclarations").Array()))
		case tool.Get("type").String() != "":
			add(tool.Get("type").String(), 1)
		case tool.Get("function").Exists():
			add("function", 1)
		case tool.IsObject() && tool.Get("name").Exists():
			add("custom", 1)
		default:
			for key := range tool.Map() {
				add(key, 1)
				break
			}
		}
	}
	parts := make([]string, 0, len(order))
	for _, kind := range order {
		parts = append(parts, fmt.Sprintf("%d %s", counts[kind], kind))
	}
	return strings.Join(parts, ", ")
}

// messageStats 消息内容的总字符数与媒体统计
type messageStats struct {
	chars      int
	mediaCount int
	mediaBytes int
}

// messageSequence 消息序列：总条数与每条「角色[内容块类型]」
type messageSequence struct {
	total   int
	entries []string
}

func (s messageSequence) compact(keep int) messageSequence {
	if len(s.entries) <= keep*2 {
		return s
	}
	entries := append([]string{}, s.entries[:keep]...)
	entries = append(entries, fmt.Sprintf("... (%d omitted) ...", len(s.entries)-keep*2))
	entries = append(entries, s.entries[len(s.entries)-keep:]...)
	return messageSequence{total: s.total, entries: entries}
}

func (s messageSequence) MarshalJSON() ([]byte, error) {
	return common.Marshal(fmt.Sprintf("%d: %s", s.total, strings.Join(s.entries, ", ")))
}

func buildMessageSequence(value gjson.Result, stats *messageStats) messageSequence {
	items := value.Array()
	seq := messageSequence{total: len(items)}
	for _, item := range items {
		countMessageChars(item, stats, 0)
		role := item.Get("role").String()
		if role == "" {
			role = item.Get("type").String()
		}
		if role == "" {
			role = "item"
		}
		seq.entries = append(seq.entries, role+"["+strings.Join(compressBlockTypes(messageBlockTypes(item)), ",")+"]")
	}
	return seq.compact(skeletonMessagesKeep)
}

// messageBlockTypes 一条消息的内容块类型（OpenAI / Claude / Responses / Gemini 通用）
func messageBlockTypes(item gjson.Result) []string {
	var blocks []string
	if reasoning := item.Get("reasoning_content"); reasoning.Type == gjson.String && reasoning.String() != "" {
		blocks = append(blocks, "reasoning")
	}
	content := item.Get("content")
	switch {
	case content.Type == gjson.String:
		blocks = append(blocks, "text")
	case content.IsArray():
		for _, block := range content.Array() {
			if kind := block.Get("type").String(); kind != "" {
				blocks = append(blocks, kind)
			} else {
				blocks = append(blocks, "block")
			}
		}
	}
	for _, part := range item.Get("parts").Array() {
		switch {
		case part.Get("thought").Bool():
			blocks = append(blocks, "thought")
		case part.Get("text").Exists():
			blocks = append(blocks, "text")
		default:
			for key := range part.Map() {
				blocks = append(blocks, key)
				break
			}
		}
	}
	if calls := item.Get("tool_calls"); calls.IsArray() {
		for range calls.Array() {
			blocks = append(blocks, "tool_call")
		}
	}
	return blocks
}

// compressBlockTypes 连续相同的类型合并为 type×N
func compressBlockTypes(blocks []string) []string {
	var out []string
	for i := 0; i < len(blocks); {
		j := i
		for j < len(blocks) && blocks[j] == blocks[i] {
			j++
		}
		if j-i > 1 {
			out = append(out, fmt.Sprintf("%s×%d", blocks[i], j-i))
		} else {
			out = append(out, blocks[i])
		}
		i = j
	}
	return out
}

// contentShape system / instructions / prompt 等：字符串记为 text，数组记内容块类型
func contentShape(value gjson.Result, stats *messageStats) any {
	countMessageChars(value, stats, 0)
	switch {
	case value.Type == gjson.String:
		return "text"
	case value.IsArray():
		var blocks []string
		for _, block := range value.Array() {
			if kind := block.Get("type").String(); kind != "" {
				blocks = append(blocks, kind)
			} else {
				blocks = append(blocks, gjsonTypeName(block))
			}
		}
		return "[" + strings.Join(compressBlockTypes(blocks), ",") + "]"
	case value.IsObject():
		return "[" + strings.Join(compressBlockTypes(messageBlockTypes(value)), ",") + "]"
	}
	return gjsonTypeName(value)
}

// countMessageChars 累计消息里文本字段的字符数；媒体块计数并按 data / url 估算字节
func countMessageChars(value gjson.Result, stats *messageStats, depth int) {
	if depth > 8 {
		return
	}
	switch {
	case value.Type == gjson.String:
		stats.chars += utf8.RuneCountInString(value.String())
	case value.IsArray():
		for _, item := range value.Array() {
			countMessageChars(item, stats, depth+1)
		}
	case value.IsObject():
		kind := value.Get("type").String()
		if _, media := skeletonMediaTypes[kind]; media {
			stats.mediaCount++
			stats.mediaBytes += mediaPayloadBytes(value)
			return
		}
		value.ForEach(func(key, child gjson.Result) bool {
			name := key.String()
			if _, media := skeletonMediaTypes[name]; media {
				stats.mediaCount++
				stats.mediaBytes += mediaPayloadBytes(child)
				return true
			}
			if _, meta := skeletonMetaKeys[name]; meta {
				return true
			}
			countMessageChars(child, stats, depth+1)
			return true
		})
	}
}

// mediaPayloadBytes 媒体块里 data / url（含 data: URL）的长度
func mediaPayloadBytes(value gjson.Result) int {
	total := 0
	for _, path := range []string{"data", "url", "source.data", "image_url.url", "image_url", "file_data", "input_audio.data", "fileUri"} {
		if v := value.Get(path); v.Type == gjson.String {
			total += len(v.String())
		}
	}
	return total
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
