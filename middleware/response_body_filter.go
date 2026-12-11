package middleware

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/response_body_setting"

	"github.com/gin-gonic/gin"
)

// ResponseBodyFilter 是 relay 响应体写回客户端前的唯一出口（tokenfunc 二开）：
// 按请求策略剥离名单字段、把 model 改回客户请求名、按需替换 id。
// JSON 响应整体缓冲后处理；SSE 按行处理 data: 事件；其余类型与压缩过的响应原样透传。
func ResponseBodyFilter() gin.HandlerFunc {
	return func(c *gin.Context) {
		current := response_body_setting.Current()
		if !current.FilterEnabled {
			c.Next()
			return
		}
		writer := &responseBodyFilterWriter{
			ResponseWriter: c.Writer,
			ctx:            c,
			setting:        current,
			status:         http.StatusOK,
		}
		c.Writer = writer
		defer writer.finish()
		c.Next()
	}
}

const (
	responseBodyModeUndecided = iota
	responseBodyModePassthrough
	responseBodyModeBuffer
	responseBodyModeStream
)

type responseBodyFilterWriter struct {
	gin.ResponseWriter
	ctx     *gin.Context
	setting response_body_setting.ResponseBodySetting
	filter  *service.ResponseBodyFilter
	mode    int
	status  int
	// buffered JSON 响应的完整正文
	buffered bytes.Buffer
	// pending SSE 未凑满一行的尾部
	pending []byte
}

// currentFilter 在第一次写出时构造：此时 distributor 已写入原始模型名与 request id。
func (w *responseBodyFilterWriter) currentFilter() *service.ResponseBodyFilter {
	if w.filter == nil {
		w.filter = &service.ResponseBodyFilter{
			StripRules:   response_body_setting.StripRules(),
			OriginModel:  w.ctx.GetString("original_model"),
			RequestID:    common.GetContextKeyString(w.ctx, common.RequestIdKey),
			RestoreModel: w.setting.RestoreModelName,
			ReplaceID:    w.setting.ReplaceResponseID,
		}
	}
	return w.filter
}

func (w *responseBodyFilterWriter) decideMode() {
	if w.mode != responseBodyModeUndecided {
		return
	}
	header := w.ResponseWriter.Header()
	contentType := strings.ToLower(header.Get("Content-Type"))
	switch {
	case header.Get("Content-Encoding") != "" || !w.currentFilter().Active():
		w.mode = responseBodyModePassthrough
	case strings.Contains(contentType, "text/event-stream"):
		w.mode = responseBodyModeStream
	case strings.Contains(contentType, "json"):
		w.mode = responseBodyModeBuffer
	default:
		w.mode = responseBodyModePassthrough
	}
}

func (w *responseBodyFilterWriter) WriteHeader(code int) {
	// gin 的 WriteHeader 只记录状态码、真正发送在首次写正文时，所以这里不判定模式：
	// c.JSON 先设状态码、后设 Content-Type，判定要等到第一次写入。
	if code > 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *responseBodyFilterWriter) WriteHeaderNow() {
	w.decideMode()
	if w.mode == responseBodyModeBuffer {
		return
	}
	w.ResponseWriter.WriteHeaderNow()
}

func (w *responseBodyFilterWriter) Write(data []byte) (int, error) {
	w.decideMode()
	switch w.mode {
	case responseBodyModeBuffer:
		return w.buffered.Write(data)
	case responseBodyModeStream:
		return len(data), w.writeStream(data)
	default:
		return w.ResponseWriter.Write(data)
	}
}

func (w *responseBodyFilterWriter) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

// writeStream 只改写完整的 data: 行，未结束的尾部留到下次写入。
func (w *responseBodyFilterWriter) writeStream(data []byte) error {
	w.pending = append(w.pending, data...)
	end := bytes.LastIndexByte(w.pending, '\n')
	if end < 0 {
		return nil
	}
	complete := w.pending[:end+1]
	var out bytes.Buffer
	for len(complete) > 0 {
		lineEnd := bytes.IndexByte(complete, '\n')
		line := complete[:lineEnd+1]
		complete = complete[lineEnd+1:]
		payload, ok := bytes.CutPrefix(line, []byte("data:"))
		if !ok {
			out.Write(line)
			continue
		}
		content := bytes.TrimSpace(payload)
		if len(content) == 0 || content[0] != '{' {
			out.Write(line)
			continue
		}
		out.WriteString("data: ")
		out.Write(w.currentFilter().Apply(content))
		out.Write(line[len(line)-trailingNewlineLength(line):])
	}
	w.pending = append(w.pending[:0], w.pending[end+1:]...)
	_, err := w.ResponseWriter.Write(out.Bytes())
	return err
}

func trailingNewlineLength(line []byte) int {
	if bytes.HasSuffix(line, []byte("\r\n")) {
		return 2
	}
	return 1
}

func (w *responseBodyFilterWriter) Flush() {
	if w.mode == responseBodyModeBuffer {
		return
	}
	w.ResponseWriter.Flush()
}

func (w *responseBodyFilterWriter) Status() int {
	if w.mode == responseBodyModeBuffer {
		return w.status
	}
	return w.ResponseWriter.Status()
}

func (w *responseBodyFilterWriter) Size() int {
	if w.mode == responseBodyModeBuffer {
		return w.buffered.Len()
	}
	return w.ResponseWriter.Size()
}

// Written 缓冲模式下一旦写过正文就视为已写出，防止后续错误处理再往同一响应追加内容。
func (w *responseBodyFilterWriter) Written() bool {
	if w.mode == responseBodyModeBuffer {
		return w.buffered.Len() > 0
	}
	return w.ResponseWriter.Written()
}

// Unwrap 让 http.ResponseController 能拿到底层连接（流式写超时依赖它）。
func (w *responseBodyFilterWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *responseBodyFilterWriter) finish() {
	switch w.mode {
	case responseBodyModeBuffer:
		body := w.currentFilter().Apply(w.buffered.Bytes())
		if w.ResponseWriter.Header().Get("Content-Length") != "" {
			w.ResponseWriter.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		w.ResponseWriter.WriteHeader(w.status)
		_, _ = w.ResponseWriter.Write(body)
		w.ResponseWriter.Flush()
	case responseBodyModeStream:
		if len(w.pending) > 0 {
			_, _ = w.ResponseWriter.Write(w.pending)
			w.pending = nil
		}
	}
}
