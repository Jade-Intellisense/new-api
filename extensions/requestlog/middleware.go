package requestlog

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const contextKey = "requestlog.capture"

type capture struct {
	mu            sync.Mutex
	service       *Service
	cfg           Config
	entry         Entry
	meta          Metadata
	dir           string
	request       *os.File
	response      *os.File
	requestType   string
	responseType  string
	readBytes     int64
	contentLength int64
	requestEOF    bool
	closed        bool
	failed        bool
	socket        bool
	checkedBytes  int64
}

// Middleware runs at the relay route tag, before authentication and distribution.
func Middleware(c *gin.Context) {
	s := active.Load()
	if s == nil {
		c.Next()
		return
	}
	s.Capture(c)
}

func (s *Service) Capture(c *gin.Context) {
	cfg := s.Config()
	if !cfg.Enabled {
		c.Next()
		return
	}
	job := &capture{service: s, cfg: cfg, contentLength: c.Request.ContentLength,
		entry: Entry{ID: uuid.NewString(), RequestID: c.GetString(common.RequestIdKey), Method: c.Request.Method, Path: c.Request.URL.Path, StartedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Duration(cfg.RetentionDays) * 24 * time.Hour).Unix(), Protocol: "http", State: "processing"},
		meta:  Metadata{RequestHeaders: safeHeaders(c.Request.Header), IP: c.ClientIP(), Query: safeQuery(c.Request.URL.Query()), Files: []File{}}, requestType: c.GetHeader("Content-Type")}
	if job.entry.RequestID == "" {
		job.entry.RequestID = common.NewRequestId()
	}
	start := time.Now()
	job.dir, _ = s.directory(job.entry.ID)
	s.live.Store(job.entry.ID, true)
	free, err := s.freeBytes()
	if err != nil || free < uint64(cfg.MinFreeGB)*1_000_000_000 {
		job.failed = true
		job.entry.CaptureError = "storage_unavailable"
		if err == nil {
			err = errors.New("request log disk reserve reached")
		}
		s.report(err)
	} else if err = os.MkdirAll(job.dir, 0700); err != nil {
		job.fail(err)
	}
	if !job.failed {
		if cfg.SaveRequest {
			job.request, err = os.OpenFile(filepath.Join(job.dir, "request.pending"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
			if err != nil {
				job.fail(err)
			}
		}
		if cfg.SaveResponse {
			job.response, err = os.OpenFile(filepath.Join(job.dir, "response.pending"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
			if err != nil {
				job.fail(err)
			}
		}
	}
	c.Set(contextKey, job)
	var requestReader *captureReader
	if c.Request.Body != nil {
		requestReader = &captureReader{ReadCloser: c.Request.Body, job: job}
		c.Request.Body = requestReader
	}
	original := c.Writer
	writer := &responseWriter{ResponseWriter: original, job: job}
	c.Writer = writer
	defer func() {
		panicked := recover()
		defer func() {
			if panicked != nil {
				panic(panicked)
			}
		}()
		if !job.socket && !job.requestEOF && job.request != nil && !job.failed && requestReader != nil {
			maxMB := constant.MaxRequestBodyMB
			if maxMB <= 0 {
				maxMB = 32
			}
			remaining := max(int64(maxMB)<<20-job.readBytes, 0)
			controller := http.NewResponseController(original)
			deadline := time.Now().Add(time.Second)
			if end, ok := c.Request.Context().Deadline(); ok && end.Before(deadline) {
				deadline = end
			}
			// Unknown response writers cannot safely interrupt a stalled body.
			if err := controller.SetReadDeadline(deadline); err == nil {
				_, readErr := io.CopyN(io.Discard, requestReader, remaining+1)
				if readErr == io.EOF {
					_ = controller.SetReadDeadline(time.Time{})
				}
			}
		}
		// This also runs while unwinding a handler panic. The outer recovery writes
		// its own response afterwards, so explicitly report an incomplete capture.
		job.mu.Lock()
		job.closed = true
		if job.request != nil {
			if err := job.request.Close(); err != nil {
				job.fail(err)
			}
		}
		if job.response != nil {
			if err := job.response.Close(); err != nil {
				job.fail(err)
			}
		}
		job.identify(c)
		job.entry.Status = writer.Status()
		if panicked != nil && !writer.Written() {
			job.entry.Status = http.StatusInternalServerError
		}
		job.entry.DurationMS = time.Since(start).Milliseconds()
		job.responseType = writer.Header().Get("Content-Type")
		job.meta.ResponseHeaders = safeHeaders(writer.Header())
		job.meta.RequestComplete = job.requestEOF || job.contentLength == 0 || (job.contentLength > 0 && job.readBytes == job.contentLength)
		job.meta.ResponseComplete = !writer.failed && c.Request.Context().Err() == nil && panicked == nil
		job.entry.Outcome = "success"
		if job.entry.Status >= 400 {
			job.entry.Outcome = "failed"
		}
		if writer.failed || c.Request.Context().Err() != nil || panicked != nil {
			job.entry.Outcome = "interrupted"
		}
		if job.socket {
			job.entry.Protocol = "websocket"
			job.entry.Status = http.StatusSwitchingProtocols
			job.meta.RequestComplete = true
			job.requestType = "application/x-ndjson"
			job.responseType = "application/x-ndjson"
		} else if strings.Contains(job.responseType, "text/event-stream") {
			job.entry.Protocol = "sse"
		}
		if !job.meta.RequestComplete || !job.meta.ResponseComplete {
			job.entry.CaptureError = "incomplete"
		}
		job.mu.Unlock()
		if !job.failed {
			data, err := common.Marshal(job.meta)
			if err == nil {
				err = os.WriteFile(filepath.Join(job.dir, "metadata.json"), data, 0600)
			}
			if err != nil {
				job.fail(err)
			}
		}
		c.Writer = original
		if err := s.db.Create(&job.entry).Error; err != nil {
			s.report(err)
			s.live.Delete(job.entry.ID)
			_ = os.RemoveAll(job.dir)
			return
		}
		select {
		case s.queue <- job:
		default:
			s.live.Delete(job.entry.ID)
			s.report(errors.New("request log processing queue is full"))
			s.db.Model(&Entry{}).Where("id = ?", job.entry.ID).Updates(map[string]any{"state": "incomplete", "capture_error": "queue_full"})
			// Pending payloads have not been scrubbed and are never exposed by the API.
			_ = os.RemoveAll(job.dir)
		}
	}()
	c.Next()
}
func (j *capture) fail(err error) {
	j.failed = true
	j.entry.CaptureError = "storage_error"
	j.service.report(err)
}
func (j *capture) identify(c *gin.Context) {
	j.entry.UserID = c.GetInt("id")
	j.entry.Username = common.GetContextKeyString(c, constant.ContextKeyUserName)
	j.entry.Model = common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
	j.entry.ChannelID = common.GetContextKeyInt(c, constant.ContextKeyChannelId)
	j.entry.TokenID = common.GetContextKeyInt(c, constant.ContextKeyTokenId)
	j.entry.TokenName = c.GetString("token_name")
}
func (j *capture) write(side string, p []byte) {
	var file *os.File
	if side == "request" {
		j.entry.RequestBytes += int64(len(p))
		file = j.request
	} else {
		j.entry.ResponseBytes += int64(len(p))
		file = j.response
	}
	if j.closed || j.failed || file == nil {
		return
	}
	j.checkedBytes += int64(len(p))
	if j.checkedBytes >= 8<<20 {
		j.checkedBytes = 0
		free, err := j.service.freeBytes()
		if err != nil || free < uint64(j.cfg.MinFreeGB)*1_000_000_000 {
			j.fail(errors.New("request log disk reserve reached"))
			return
		}
	}
	if _, err := file.Write(p); err != nil {
		j.fail(err)
	}
}

type captureReader struct {
	io.ReadCloser
	job *capture
}

func (r *captureReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	r.job.mu.Lock()
	defer r.job.mu.Unlock()
	if !r.job.closed {
		r.job.readBytes += int64(n)
		r.job.write("request", p[:n])
		if err == io.EOF {
			r.job.requestEOF = true
		}
	}
	return n, err
}

type responseWriter struct {
	gin.ResponseWriter
	job    *capture
	failed bool
}

func (w *responseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.job.mu.Lock()
	defer w.job.mu.Unlock()
	w.job.write("response", p[:n])
	if err != nil {
		w.failed = true
	}
	return n, err
}
func (w *responseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *responseWriter) WriteString(p string) (int, error) { return w.Write([]byte(p)) }
func (w *responseWriter) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{w}, r)
}

// Socket retains only the recorder, never a pooled Gin context. It is safe for
// concurrent WebSocket readers and writers and becomes inert after finalization.
type Socket struct{ job *capture }

func SocketFor(c *gin.Context) *Socket {
	value, ok := c.Get(contextKey)
	if !ok {
		return nil
	}
	job, ok := value.(*capture)
	if !ok {
		return nil
	}
	job.mu.Lock()
	job.socket = true
	job.mu.Unlock()
	return &Socket{job: job}
}
func (s *Socket) Message(side string, kind int, payload []byte) {
	if s == nil {
		return
	}
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	if s.job.closed {
		return
	}
	message, encoding := string(payload), "text"
	if kind == 2 && !utf8.Valid(payload) {
		message = base64.StdEncoding.EncodeToString(payload)
		encoding = "base64"
	}
	data, err := common.Marshal(map[string]any{"kind": kind, "time": time.Now().UnixMilli(), "data": message, "encoding": encoding})
	if err != nil {
		s.job.fail(fmt.Errorf("websocket log encoding failed"))
		return
	}
	s.job.write(side, append(data, '\n'))
}
func (s *Socket) Identify(c *gin.Context, id string) {
	if s == nil {
		return
	}
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	if s.job.closed {
		return
	}
	s.job.identify(c)
	s.job.meta.LogicalRequestIDs = append(s.job.meta.LogicalRequestIDs, id)
}

func safeHeaders(h http.Header) map[string][]string {
	result := make(map[string][]string)
	for key, values := range h {
		lower := strings.ToLower(key)
		if credentialKey(key) || strings.Contains(lower, "token") || strings.Contains(lower, "secret") || strings.Contains(lower, "signature") || strings.Contains(lower, "credential") || strings.Contains(lower, "session") || strings.Contains(lower, "auth") || lower == "sec-websocket-protocol" || lower == "sec-websocket-key" {
			continue
		}
		result[key] = append([]string(nil), values...)
	}
	return result
}
