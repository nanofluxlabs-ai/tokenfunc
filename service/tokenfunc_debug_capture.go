package service

import (
	"bytes"
	"context"
	"encoding/base64"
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
)

// 调用追踪 L3 抓包（TokenFunc 二开）：命中抓包任务的请求，抓四段原文（头 32KB + 尾 32KB）写系统日志
// event:"debug_capture"，经 CLS 采集后按 request_id 查询。设计见 docs/tokenfunc/request-tracing.md §6。
//
// 性能与内存约束（§6.4）：
//   - 请求协程只做有上限的复制，写日志由单个后台协程负责，队列满或超过速率即丢弃并计数；
//   - 后台部分只用复制下来的值，不碰 *gin.Context；会话状态挂在当前请求上，不用全局 map；
//   - 同时抓取的请求数有上限，超出的请求本次不抓并计入 skipped；没有生效任务时零开销。

const (
	debugCaptureEvent = "debug_capture"
	ginKeyCaptureSess = "tokenfunc_debug_capture"

	// captureHalf 每段保留头部与尾部各这么多字节
	captureHalf = 32 << 10
	// captureChunkRaw 每个日志分片的原始字节上限；containerd 会把超过 16KB 的行切成 partial 行
	captureChunkRaw = 8 << 10
	// captureLineMax 单条日志序列化后的上限，超出时继续对半拆分
	captureLineMax = 15000
	// captureReadMax 为取尾部而读完请求体时的读取上限
	captureReadMax = 64 << 20
	// captureProgressGrace 进度在任务过期后继续保留的时间，供界面展示
	captureProgressGrace = 24 * time.Hour
	captureRedisPrefix   = "tokenfunc:debug_capture:"
)

var (
	captureMaxConcurrent  = int64(common.GetEnvOrDefault("TOKENFUNC_CAPTURE_MAX_CONCURRENT", 64))
	captureQueueSize      = common.GetEnvOrDefault("TOKENFUNC_CAPTURE_QUEUE_SIZE", 256)
	captureMaxBytesPerSec = int64(common.GetEnvOrDefault("TOKENFUNC_CAPTURE_MAX_BYTES_PER_SEC", 1<<20))
)

// ---------------- 头尾缓冲 ----------------

// headTail 保留前 captureHalf 字节与最后 captureHalf 字节：尾部是固定大小的环形数组，零扩容
type headTail struct {
	head  []byte
	ring  []byte
	pos   int
	full  bool
	total int64
}

func (b *headTail) Write(p []byte) (int, error) {
	n := len(p)
	b.total += int64(n)
	if room := captureHalf - len(b.head); room > 0 {
		take := min(room, len(p))
		if b.head == nil {
			b.head = make([]byte, 0, captureHalf)
		}
		b.head = append(b.head, p[:take]...)
		p = p[take:]
	}
	if len(p) == 0 {
		return n, nil
	}
	if b.ring == nil {
		b.ring = make([]byte, captureHalf)
	}
	if len(p) >= captureHalf {
		copy(b.ring, p[len(p)-captureHalf:])
		b.pos, b.full = 0, true
		return n, nil
	}
	written := copy(b.ring[b.pos:], p)
	if written < len(p) {
		copy(b.ring, p[written:])
		b.pos, b.full = len(p)-written, true
		return n, nil
	}
	b.pos += written
	if b.pos == captureHalf {
		b.pos, b.full = 0, true
	}
	return n, nil
}

// tail 返回尾部按时间顺序排好的副本
func (b *headTail) tail() []byte {
	if b.ring == nil {
		return nil
	}
	if !b.full {
		return append([]byte(nil), b.ring[:b.pos]...)
	}
	out := make([]byte, 0, captureHalf)
	out = append(out, b.ring[b.pos:]...)
	return append(out, b.ring[:b.pos]...)
}

// snapshot 复制出头尾与被省略的字节数，交给后台写出
func (b *headTail) snapshot() capturedBody {
	head := append([]byte(nil), b.head...)
	tail := b.tail()
	return capturedBody{head: head, tail: tail, total: b.total, omitted: b.total - int64(len(head)) - int64(len(tail))}
}

type capturedBody struct {
	head    []byte
	tail    []byte
	total   int64
	omitted int64
}

// ---------------- 任务匹配与会话 ----------------

// captureSession 一个请求的抓包状态，挂在当前请求的 gin.Context 上，由中间件 defer 统一收尾
type captureSession struct {
	requestID  string
	candidates []trace_setting.DebugCapture
	hits       map[string]struct{}
	// secrets 本请求命中过的渠道密钥片段，写出前从所有段里替换掉
	secrets []string
	slot    bool
	skipped bool
	writer  *captureWriter
}

var captureInflight atomic.Int64

// BeginDebugCapture 中间件在 Distribute 之后调用：用户 / 令牌已知，预筛候选任务；没有候选时返回 nil（零开销）
func BeginDebugCapture(c *gin.Context) *captureSession {
	captures := trace_setting.DebugCaptures()
	if len(captures) == 0 {
		return nil
	}
	now := time.Now()
	userID := c.GetInt(string(constant.ContextKeyUserId))
	tokenID := c.GetInt(string(constant.ContextKeyTokenId))
	var candidates []trace_setting.DebugCapture
	for _, capture := range captures {
		if !capture.Active(now) {
			continue
		}
		if capture.UserID > 0 && capture.UserID != userID {
			continue
		}
		if capture.TokenID > 0 && capture.TokenID != tokenID {
			continue
		}
		candidates = append(candidates, capture)
	}
	if len(candidates) == 0 {
		return nil
	}
	session := &captureSession{requestID: c.GetString(common.RequestIdKey), candidates: candidates}
	session.writer = &captureWriter{ResponseWriter: c.Writer}
	c.Writer = session.writer
	c.Set(ginKeyCaptureSess, session)
	return session
}

// matchAttempt 当前尝试渠道命中的任务；首次命中时申请并发名额，名额不足则本请求不抓并计入 skipped
func (s *captureSession) matchAttempt(channelID int) []string {
	now := time.Now()
	var ids []string
	for _, capture := range s.candidates {
		if capture.Active(now) && (capture.ChannelID == 0 || capture.ChannelID == channelID) {
			ids = append(ids, capture.ID)
		}
	}
	if len(ids) == 0 || s.skipped {
		return nil
	}
	if !s.slot {
		if captureInflight.Add(1) > captureMaxConcurrent {
			captureInflight.Add(-1)
			s.skipped = true
			for _, id := range ids {
				captureCounterFor(id).skipped.Add(1)
			}
			return nil
		}
		s.slot = true
		s.writer.activate()
	}
	if s.hits == nil {
		s.hits = make(map[string]struct{})
	}
	for _, id := range ids {
		s.hits[id] = struct{}{}
	}
	return ids
}

func (s *captureSession) hitIDs() []string {
	ids := make([]string, 0, len(s.hits))
	for id := range s.hits {
		ids = append(ids, id)
	}
	return ids
}

// captureAttempt 每次上游尝试拿到响应（或连接失败）时调用：抓 ② 上游请求，并为 ③ 上游响应挂 tee
func captureAttempt(c *gin.Context, info *relaycommon.RelayInfo, req *http.Request, resp *http.Response) {
	value, ok := c.Get(ginKeyCaptureSess)
	if !ok {
		return
	}
	session, _ := value.(*captureSession)
	if session == nil || info == nil {
		return
	}
	ids := session.matchAttempt(info.ChannelId)
	if len(ids) == 0 {
		return
	}
	attempt := c.GetInt(ginKeyUpstreamAttempt)
	session.secrets = appendChannelSecrets(session.secrets, info.ApiKey)
	base := captureJobBase{ids: ids, requestID: session.requestID, attempt: attempt, channelID: info.ChannelId, secrets: session.secrets}

	if req != nil {
		upReq := base
		upReq.part = "up_req"
		upReq.meta = map[string]any{"method": req.Method, "upstream_url": sanitizeTraceURL(req), "headers": maskedHeaders(req.Header)}
		if req.GetBody == nil {
			// multipart 或不可重放的请求体：拿不到原文，明确标注，避免被误读成空请求体
			upReq.meta["body"] = "unavailable"
		} else {
			if reader, err := req.GetBody(); err == nil {
				buffer := &headTail{}
				_, _ = io.Copy(buffer, io.LimitReader(reader, captureReadMax))
				_ = reader.Close()
				upReq.body = buffer.snapshot()
			}
		}
		enqueueCapture(upReq)
	}

	upResp := base
	upResp.part = "up_resp"
	if resp == nil {
		upResp.meta = map[string]any{"error": "transport_failed"}
		enqueueCapture(upResp)
		return
	}
	upResp.meta = map[string]any{"status": resp.StatusCode, "headers": maskedHeaders(resp.Header)}
	if resp.Body != nil {
		encoding := resp.Header.Get("Content-Encoding")
		resp.Body = &captureTee{body: resp.Body, job: upResp, encoding: encoding}
	}
}

// FinishDebugCapture 中间件 defer 调用（响应体过滤器已写完、请求体尚未清理）：命中过的请求抓 ① ④ 并更新进度
func FinishDebugCapture(c *gin.Context, session *captureSession) {
	if session == nil {
		return
	}
	defer func() {
		if session.slot {
			captureInflight.Add(-1)
		}
	}()
	if len(session.hits) == 0 {
		return
	}
	ids := session.hitIDs()
	base := captureJobBase{ids: ids, requestID: session.requestID, secrets: session.secrets}

	downReq := base
	downReq.part = "down_req"
	downReq.meta = map[string]any{"method": c.Request.Method, "path": c.Request.URL.Path, "headers": maskedHeaders(c.Request.Header)}
	if value, ok := c.Get(common.KeyBodyStorage); ok {
		if storage, _ := value.(common.BodyStorage); storage != nil {
			if reader, err := storage.NewReader(); err == nil {
				buffer := &headTail{}
				_, _ = io.Copy(buffer, io.LimitReader(reader, captureReadMax))
				_ = reader.Close()
				downReq.body = buffer.snapshot()
			}
		}
	}
	enqueueCapture(downReq)

	downResp := base
	downResp.part = "down_resp"
	downResp.meta = map[string]any{"status": session.writer.Status(), "headers": maskedHeaders(session.writer.Header())}
	downResp.body = session.writer.snapshot()
	enqueueCapture(downResp)

	recordCaptureHit(ids, session.requestID)
}

// captureMaxHeaders 每段最多记录的头个数（按名字排序取前若干），保证首行不超长
const captureMaxHeaders = 40

// maskedHeaders 头部转成小写键的 map，凭据类头只记「存在」，值截断，个数封顶
func maskedHeaders(header http.Header) map[string]string {
	names := make([]string, 0, len(header))
	for name, values := range header {
		if len(values) > 0 {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if len(names) > captureMaxHeaders {
		names = names[:captureMaxHeaders]
	}
	out := make(map[string]string, len(names))
	for _, name := range names {
		out[strings.ToLower(name)] = traceHeaderValue(name, strings.Join(header[name], ", "))
	}
	return out
}

// ---------------- writer / resp.Body tee ----------------

// captureWriter 包在响应体过滤器内层（注册在其之前），拿到的是客户端实际收到的字节。
// 只覆盖写入方法，其余（Written / Status / Size / Flush / WriteHeaderNow / Hijack …）经嵌入完整委托。
type captureWriter struct {
	gin.ResponseWriter
	active atomic.Bool
	mu     sync.Mutex
	buffer headTail
}

func (w *captureWriter) activate() {
	w.active.Store(true)
}

func (w *captureWriter) Write(data []byte) (int, error) {
	if w.active.Load() {
		w.mu.Lock()
		_, _ = w.buffer.Write(data)
		w.mu.Unlock()
	}
	return w.ResponseWriter.Write(data)
}

func (w *captureWriter) WriteString(s string) (int, error) {
	if w.active.Load() {
		w.mu.Lock()
		_, _ = w.buffer.Write([]byte(s))
		w.mu.Unlock()
	}
	return w.ResponseWriter.WriteString(s)
}

// Unwrap 让 http.ResponseController 能拿到底层连接
func (w *captureWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *captureWriter) snapshot() capturedBody {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buffer.snapshot()
}

// captureTee 包装上游响应体：读取时进头尾缓冲，Close 时（只一次）入队写出。
// 压缩响应只留头部：压缩流的尾部片段无法单独解压。
type captureTee struct {
	body     io.ReadCloser
	job      captureJobBase
	encoding string
	mu       sync.Mutex
	buffer   headTail
	once     sync.Once
}

func (t *captureTee) Read(p []byte) (int, error) {
	n, err := t.body.Read(p)
	if n > 0 {
		t.mu.Lock()
		if t.encoding == "" || len(t.buffer.head) < captureHalf {
			_, _ = t.buffer.Write(p[:n])
		} else {
			t.buffer.total += int64(n)
		}
		t.mu.Unlock()
	}
	return n, err
}

func (t *captureTee) Close() error {
	err := t.body.Close()
	t.once.Do(func() {
		t.mu.Lock()
		body := t.buffer.snapshot()
		t.mu.Unlock()
		job := t.job
		if t.encoding != "" {
			body.tail, body.omitted = nil, body.total-int64(len(body.head))
			job.meta["content_encoding"] = t.encoding
		}
		job.body = body
		enqueueCapture(job)
	})
	return err
}

// ---------------- 后台写出 ----------------

type captureJobBase struct {
	ids       []string
	secrets   []string
	requestID string
	attempt   int
	channelID int
	part      string
	meta      map[string]any
	body      capturedBody
}

type captureJob struct {
	capture *captureJobBase
}

// captureCounters 单个任务的进度计数：在内存里累加、由写出协程定期刷进 Redis，队列满时也不会丢
type captureCounters struct {
	count   atomic.Int64
	skipped atomic.Int64
	dropped atomic.Int64

	mu            sync.Mutex
	lastRequestID string
	lastAt        int64
	lastDirty     bool
}

var (
	// capturePending 已入队尚未写完的任务数（测试据此等待后台写出完成）
	capturePending   atomic.Int64
	captureQueue     chan captureJob
	captureStartOnce sync.Once
	captureCounterMu sync.Mutex
	captureCounterBy = map[string]*captureCounters{}
	// captureLocalProgress 没有 Redis 时的单实例进度
	captureLocalMu       sync.Mutex
	captureLocalProgress = map[string]map[string]string{}
)

func captureCounterFor(id string) *captureCounters {
	captureCounterMu.Lock()
	defer captureCounterMu.Unlock()
	counters, ok := captureCounterBy[id]
	if !ok {
		counters = &captureCounters{}
		captureCounterBy[id] = counters
	}
	return counters
}

func startCaptureWriter() {
	captureStartOnce.Do(func() {
		captureQueue = make(chan captureJob, captureQueueSize)
		go runCaptureWriter()
	})
}

func enqueueCapture(job captureJobBase) {
	startCaptureWriter()
	capturePending.Add(1)
	select {
	case captureQueue <- captureJob{capture: &job}:
	default:
		capturePending.Add(-1)
		for _, id := range job.ids {
			captureCounterFor(id).dropped.Add(1)
		}
	}
}

// recordCaptureHit 命中任务的请求结束时计数并记下最近一条
func recordCaptureHit(ids []string, requestID string) {
	startCaptureWriter()
	now := time.Now().Unix()
	for _, id := range ids {
		counters := captureCounterFor(id)
		counters.count.Add(1)
		counters.mu.Lock()
		counters.lastRequestID, counters.lastAt, counters.lastDirty = requestID, now, true
		counters.mu.Unlock()
	}
}

// runCaptureWriter 单协程写出：速率超限即丢弃并计数；定期把进度计数刷进 Redis
func runCaptureWriter() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	windowStart := time.Now()
	var windowBytes int64
	for {
		select {
		case job := <-captureQueue:
			processCaptureJob(job, &windowStart, &windowBytes)
			capturePending.Add(-1)
		case <-ticker.C:
			flushCaptureCounters()
		}
	}
}

func processCaptureJob(job captureJob, windowStart *time.Time, windowBytes *int64) {
	if now := time.Now(); now.Sub(*windowStart) >= time.Second {
		*windowStart, *windowBytes = now, 0
	}
	size := int64(len(job.capture.body.head) + len(job.capture.body.tail))
	if *windowBytes+size > captureMaxBytesPerSec && *windowBytes > 0 {
		for _, id := range job.capture.ids {
			captureCounterFor(id).dropped.Add(1)
		}
		return
	}
	*windowBytes += size
	writeCaptureJob(job.capture)
}

// writeCaptureJob 把一段拆成若干 ≤ captureLineMax 的日志行写出；写出前替换掉渠道密钥原文
func writeCaptureJob(job *captureJobBase) {
	defer func() {
		if r := recover(); r != nil {
			common.SysError(fmt.Sprintf("debug capture writer recovered from panic: %v", r))
		}
	}()
	scrubCaptureJob(job)
	type piece struct {
		segment string
		data    []byte
	}
	var pieces []piece
	for _, segment := range []struct {
		name string
		data []byte
	}{{"head", job.body.head}, {"tail", job.body.tail}} {
		for data := segment.data; len(data) > 0; {
			take := min(captureChunkRaw, len(data))
			pieces = append(pieces, piece{segment: segment.name, data: data[:take]})
			data = data[take:]
		}
	}
	base := map[string]any{
		logger.FieldRequestID: job.requestID,
		"capture_ids":         job.ids,
		"part":                job.part,
		"size":                job.body.total,
		"omitted":             job.body.omitted,
		"truncated":           job.body.omitted > 0,
	}
	if job.attempt > 0 {
		base["attempt"] = job.attempt
		base[logger.FieldChannelID] = job.channelID
	}
	if len(pieces) == 0 {
		fields := cloneFields(base)
		fields["seq"], fields["total_seq"] = 1, 1
		for k, v := range job.meta {
			fields[k] = v
		}
		emitCaptureLine(fields)
		return
	}
	for i, p := range pieces {
		fields := cloneFields(base)
		fields["seq"], fields["total_seq"], fields["segment"] = i+1, len(pieces), p.segment
		if i == 0 {
			for k, v := range job.meta {
				fields[k] = v
			}
		}
		emitCaptureContent(fields, p.data)
	}
}

// emitCaptureContent 写一片内容：UTF-8 文本原样，二进制 base64；序列化后超长（转义膨胀）则对半继续拆
func emitCaptureContent(fields map[string]any, data []byte) {
	encoding, content := "utf8", string(data)
	if !utf8.Valid(data) {
		encoding, content = "base64", base64.StdEncoding.EncodeToString(data)
	}
	fields["encoding"], fields["content"] = encoding, content
	if encoded, err := common.Marshal(fields); err == nil && len(encoded) > captureLineMax && len(data) > 1024 {
		mid := len(data) / 2
		for mid > 0 && !utf8.RuneStart(data[mid]) {
			mid--
		}
		left, right := cloneFields(fields), cloneFields(fields)
		left["split"], right["split"] = fieldSplit(fields, "a"), fieldSplit(fields, "b")
		emitCaptureContent(left, data[:mid])
		emitCaptureContent(right, data[mid:])
		return
	}
	emitCaptureLine(fields)
}

// fieldSplit 记录对半拆分的路径（a / b），按 seq + split 字典序即可拼回
func fieldSplit(fields map[string]any, side string) string {
	if prev, ok := fields["split"].(string); ok {
		return prev + side
	}
	return side
}

// emitCaptureLine 写一行；序列化后仍超长（头部过多 / 过长）时去掉 headers 字段再写，保证不被容器日志切行
func emitCaptureLine(fields map[string]any) {
	if _, ok := fields["headers"]; ok {
		if encoded, err := common.Marshal(fields); err == nil && len(encoded) > captureLineMax {
			delete(fields, "headers")
			fields["headers_omitted"] = true
		}
	}
	logger.LogEvent(context.Background(), debugCaptureEvent, fields)
}

func cloneFields(fields map[string]any) map[string]any {
	out := make(map[string]any, len(fields)+4)
	for k, v := range fields {
		out[k] = v
	}
	return out
}

// ---------------- 密钥擦除 ----------------

// captureSecretMinLength 短于该长度的片段不当作密钥擦除，避免误伤正常内容
const captureSecretMinLength = 8

// appendChannelSecrets 收集渠道密钥及其组成片段（AK|SK、多段 JSON 凭据等以常见分隔符拆开）
func appendChannelSecrets(secrets []string, key string) []string {
	key = strings.TrimSpace(key)
	if len(key) < captureSecretMinLength {
		return secrets
	}
	candidates := []string{key}
	candidates = append(candidates, strings.FieldsFunc(key, func(r rune) bool {
		return strings.ContainsRune("|,:;\n\t \"{}", r)
	})...)
	for _, candidate := range candidates {
		if len(candidate) >= captureSecretMinLength && !slices.Contains(secrets, candidate) {
			secrets = append(secrets, candidate)
		}
	}
	// 先替换长的，避免短片段先替换后长串匹配不上
	slices.SortFunc(secrets, func(a, b string) int { return len(b) - len(a) })
	return secrets
}

// scrubCaptureJob 在头值、URL 与正文头尾里把渠道密钥替换成 ***（防止 header_override 等把进货密钥带进日志）
func scrubCaptureJob(job *captureJobBase) {
	if len(job.secrets) == 0 {
		return
	}
	if job.body.omitted == 0 && len(job.body.tail) > 0 {
		// 头尾相连（没有省略）：拼起来替换，避免密钥跨在头尾切点上漏网
		job.body.head = append(job.body.head, job.body.tail...)
		job.body.tail = nil
	}
	for _, secret := range job.secrets {
		needle := []byte(secret)
		job.body.head = bytes.ReplaceAll(job.body.head, needle, []byte("***"))
		job.body.tail = bytes.ReplaceAll(job.body.tail, needle, []byte("***"))
		// 有省略时，密钥可能被切在头部末尾 / 尾部开头：遮掉与密钥前缀 / 后缀重合的残片
		job.body.head = maskSecretPrefixAtEnd(job.body.head, secret)
		job.body.tail = maskSecretSuffixAtStart(job.body.tail, secret)
	}
	for key, value := range job.meta {
		switch v := value.(type) {
		case string:
			job.meta[key] = scrubSecrets(v, job.secrets)
		case map[string]string:
			for name, headerValue := range v {
				v[name] = scrubSecrets(headerValue, job.secrets)
			}
		}
	}
}

// captureFragmentMin 头尾交界处与密钥重合达到这么多字节就遮掉
const captureFragmentMin = 4

// maskSecretPrefixAtEnd data 以密钥的某个前缀结尾（密钥被截断在头部末尾）时把这段遮掉
func maskSecretPrefixAtEnd(data []byte, secret string) []byte {
	for n := min(len(secret)-1, len(data)); n >= captureFragmentMin; n-- {
		if bytes.HasSuffix(data, []byte(secret[:n])) {
			return append(data[:len(data)-n:len(data)-n], "***"...)
		}
	}
	return data
}

// maskSecretSuffixAtStart data 以密钥的某个后缀开头（密钥被截断在尾部开头）时把这段遮掉
func maskSecretSuffixAtStart(data []byte, secret string) []byte {
	for n := min(len(secret)-1, len(data)); n >= captureFragmentMin; n-- {
		if bytes.HasPrefix(data, []byte(secret[len(secret)-n:])) {
			return append([]byte("***"), data[n:]...)
		}
	}
	return data
}

func scrubSecrets(value string, secrets []string) string {
	for _, secret := range secrets {
		value = strings.ReplaceAll(value, secret, "***")
	}
	return value
}

// ---------------- 进度 ----------------

// DebugCaptureProgress 抓包任务进度：已抓请求数、最近一条、并发上限跳过数、丢弃数
type DebugCaptureProgress struct {
	Count         int64  `json:"count"`
	LastRequestID string `json:"last_request_id"`
	LastAt        int64  `json:"last_at"`
	Skipped       int64  `json:"skipped"`
	Dropped       int64  `json:"dropped"`
}

func captureExpireAt(id string) time.Time {
	for _, capture := range trace_setting.DebugCaptures() {
		if capture.ID == id {
			return time.Unix(capture.ExpiresAt, 0).Add(captureProgressGrace)
		}
	}
	return time.Now().Add(captureProgressGrace)
}

// captureDelta 一次刷新要写出的增量
type captureDelta struct {
	count, skipped, dropped int64
	lastRequestID           string
	lastAt                  int64
	lastDirty               bool
}

func flushCaptureCounters() {
	configured := make(map[string]struct{})
	for _, capture := range trace_setting.DebugCaptures() {
		configured[capture.ID] = struct{}{}
	}
	captureCounterMu.Lock()
	deltas := make(map[string]captureDelta, len(captureCounterBy))
	for id, counters := range captureCounterBy {
		delta := captureDelta{count: counters.count.Swap(0), skipped: counters.skipped.Swap(0), dropped: counters.dropped.Swap(0)}
		counters.mu.Lock()
		delta.lastRequestID, delta.lastAt, delta.lastDirty = counters.lastRequestID, counters.lastAt, counters.lastDirty
		counters.lastDirty = false
		counters.mu.Unlock()
		if delta.count != 0 || delta.skipped != 0 || delta.dropped != 0 || delta.lastDirty {
			deltas[id] = delta
		}
		// 任务已从配置中移除：本次刷完后不再保留计数器，避免只增不减
		if _, ok := configured[id]; !ok {
			delete(captureCounterBy, id)
		}
	}
	captureCounterMu.Unlock()
	for id, delta := range deltas {
		if common.RedisEnabled && common.RDB != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			key := captureRedisPrefix + id
			pipe := common.RDB.TxPipeline()
			pipe.HIncrBy(ctx, key, "count", delta.count)
			pipe.HIncrBy(ctx, key, "skipped", delta.skipped)
			pipe.HIncrBy(ctx, key, "dropped", delta.dropped)
			if delta.lastDirty {
				pipe.HSet(ctx, key, "last_request_id", delta.lastRequestID, "last_at", delta.lastAt)
			}
			pipe.ExpireAt(ctx, key, captureExpireAt(id))
			_, err := pipe.Exec(ctx)
			cancel()
			if err != nil {
				// 写 Redis 失败：增量加回去，下次刷新重试，进度不丢
				restoreCaptureDelta(id, delta)
			}
			continue
		}
		captureLocalMu.Lock()
		progress := captureLocalProgress[id]
		if progress == nil {
			progress = map[string]string{}
			captureLocalProgress[id] = progress
		}
		progress["count"] = fmt.Sprint(parseInt64(progress["count"]) + delta.count)
		progress["skipped"] = fmt.Sprint(parseInt64(progress["skipped"]) + delta.skipped)
		progress["dropped"] = fmt.Sprint(parseInt64(progress["dropped"]) + delta.dropped)
		if delta.lastDirty {
			progress["last_request_id"], progress["last_at"] = delta.lastRequestID, fmt.Sprint(delta.lastAt)
		}
		captureLocalMu.Unlock()
	}
}

// restoreCaptureDelta 把刷新失败的增量加回计数器（任务仍在配置中时）
func restoreCaptureDelta(id string, delta captureDelta) {
	counters := captureCounterFor(id)
	counters.count.Add(delta.count)
	counters.skipped.Add(delta.skipped)
	counters.dropped.Add(delta.dropped)
	if delta.lastDirty {
		counters.mu.Lock()
		if !counters.lastDirty {
			counters.lastRequestID, counters.lastAt, counters.lastDirty = delta.lastRequestID, delta.lastAt, true
		}
		counters.mu.Unlock()
	}
}

// GetDebugCaptureProgress 读取任务进度（多实例共享 Redis；没有 Redis 时只有本实例的数据）
func GetDebugCaptureProgress(ids []string) map[string]DebugCaptureProgress {
	out := make(map[string]DebugCaptureProgress, len(ids))
	for _, id := range ids {
		var values map[string]string
		if common.RedisEnabled && common.RDB != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			values, _ = common.RDB.HGetAll(ctx, captureRedisPrefix+id).Result()
			cancel()
		} else {
			captureLocalMu.Lock()
			values = make(map[string]string)
			for k, v := range captureLocalProgress[id] {
				values[k] = v
			}
			captureLocalMu.Unlock()
		}
		out[id] = DebugCaptureProgress{
			Count:         parseInt64(values["count"]),
			LastRequestID: values["last_request_id"],
			LastAt:        parseInt64(values["last_at"]),
			Skipped:       parseInt64(values["skipped"]),
			Dropped:       parseInt64(values["dropped"]),
		}
	}
	return out
}

func parseInt64(value string) int64 {
	var n int64
	_, _ = fmt.Sscan(value, &n)
	return n
}
