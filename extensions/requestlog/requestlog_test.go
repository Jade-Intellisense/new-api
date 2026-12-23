package requestlog

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func fixture(t *testing.T) (*Service, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	s, err := New(db, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(s.Close)
	cfg := s.Config()
	cfg.Enabled = true
	cfg.MinFreeGB = 0
	require.NoError(t, s.SetConfig(cfg))
	engine := gin.New()
	engine.Use(gin.Recovery(), s.Capture)
	return s, engine
}
func finish(t *testing.T, s *Service) Entry {
	t.Helper()
	s.Close()
	var entry Entry
	require.NoError(t, s.db.First(&entry).Error)
	return entry
}
func bodyFile(t *testing.T, s *Service, entry Entry, side string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.root, entry.ID, side+".body"))
	require.NoError(t, err)
	return string(data)
}

func TestClientCapture(t *testing.T) {
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			s, engine := fixture(t)
			request := `{"model":"test","messages":[{"role":"user","content":"hello"}],"api_key":"SECRET","n":0,"stream":false}`
			response := `{"choices":[{"message":{"role":"assistant","content":"world"}}],"access_token":"SECRET","value":9007199254740993}`
			engine.POST("/v1/chat/completions", func(c *gin.Context) {
				c.Set("id", 42)
				common.SetContextKey(c, constant.ContextKeyUserName, "alice")
				common.SetContextKey(c, constant.ContextKeyOriginalModel, "test")
				data, err := io.ReadAll(c.Request.Body)
				require.NoError(t, err)
				assert.Equal(t, request, string(data))
				// Request replacement and response copies must leave the captured client body intact.
				c.Request.Body = io.NopCloser(strings.NewReader(`{"changed":true}`))
				if stream {
					c.Header("Content-Type", "text/event-stream")
					_, err = io.WriteString(c.Writer, "data: "+response+"\n\n")
					require.NoError(t, err)
					c.Writer.Flush()
					_, err = io.Copy(c.Writer, strings.NewReader("data: [DONE]\n\n"))
					require.NoError(t, err)
				} else {
					c.Data(200, "application/json", []byte(response))
				}
			})
			req := httptest.NewRequest("POST", "/v1/chat/completions?key=SECRET&name=ok", strings.NewReader(request))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer SECRET")
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			assert.Contains(t, rec.Body.String(), "SECRET") // Client semantics remain unchanged.
			entry := finish(t, s)
			assert.Equal(t, "ready", entry.State)
			assert.Equal(t, 42, entry.UserID)
			assert.Equal(t, int64(len(request)), entry.RequestBytes)
			assert.NotContains(t, bodyFile(t, s, entry, "request"), "SECRET")
			saved := bodyFile(t, s, entry, "response")
			assert.NotContains(t, saved, "SECRET")
			assert.Contains(t, saved, "9007199254740993")
			if stream {
				assert.Equal(t, "sse", entry.Protocol)
				assert.Contains(t, saved, "[DONE]")
			}
			var meta Metadata
			data, err := os.ReadFile(filepath.Join(s.root, entry.ID, "metadata.json"))
			require.NoError(t, err)
			require.NoError(t, common.Unmarshal(data, &meta))
			assert.Equal(t, "name=ok", meta.Query)
			assert.NotContains(t, meta.RequestHeaders, "Authorization")
		})
	}
}

type deadlineRecorder struct{ *httptest.ResponseRecorder }

func (*deadlineRecorder) SetReadDeadline(time.Time) error { return nil }

func TestEarlyFailureAndPanic(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprint(panics), func(t *testing.T) {
			s, engine := fixture(t)
			engine.POST("/v1/test", func(c *gin.Context) {
				if panics {
					panic("test failure")
				}
				c.AbortWithStatusJSON(401, gin.H{"error": "invalid token"})
			})
			req := httptest.NewRequest("POST", "/v1/test", strings.NewReader(`{"messages":[{"role":"user","content":"hello"}]}`))
			req.Header.Set("Content-Type", "application/json")
			engine.ServeHTTP(&deadlineRecorder{httptest.NewRecorder()}, req)
			entry := finish(t, s)
			assert.Contains(t, bodyFile(t, s, entry, "request"), "hello")
			if panics {
				assert.Equal(t, "incomplete", entry.State)
				assert.Equal(t, "interrupted", entry.Outcome)
			} else {
				assert.Equal(t, 401, entry.Status)
				assert.Equal(t, "failed", entry.Outcome)
				assert.Zero(t, entry.UserID)
			}
		})
	}
}

func TestMediaCapture(t *testing.T) {
	s, engine := fixture(t)
	var request bytes.Buffer
	writer := multipart.NewWriter(&request)
	require.NoError(t, writer.WriteField("model", "transcribe"))
	require.NoError(t, writer.WriteField("api_key", "SECRET"))
	file, err := writer.CreateFormFile("file", "input.wav")
	require.NoError(t, err)
	original := []byte{'R', 'I', 'F', 'F', 0, 1, 2, 3}
	_, err = file.Write(original)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	engine.POST("/v1/audio", func(c *gin.Context) {
		_, err := io.Copy(io.Discard, c.Request.Body)
		require.NoError(t, err)
		c.Data(200, "audio/wav", original)
	})
	req := httptest.NewRequest("POST", "/v1/audio", &request)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	assert.Equal(t, original, rec.Body.Bytes())
	entry := finish(t, s)
	var meta Metadata
	data, err := os.ReadFile(filepath.Join(s.root, entry.ID, "metadata.json"))
	require.NoError(t, err)
	require.NoError(t, common.Unmarshal(data, &meta))
	require.Len(t, meta.Files, 2)
	for _, attachment := range meta.Files {
		saved, e := os.ReadFile(filepath.Join(s.root, entry.ID, attachment.ID))
		require.NoError(t, e)
		assert.Equal(t, original, saved)
	}
	assert.NotContains(t, bodyFile(t, s, entry, "request"), "SECRET")
}

func TestCompressedAndEmbeddedContent(t *testing.T) {
	s, engine := fixture(t)
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	_, err := writer.Write([]byte(`{"api_key":"SECRET","image":"data:image/png;base64,AQIDBA==","url":"https://example.com/file?signature=keep"}`))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	engine.POST("/v1/images", func(c *gin.Context) {
		_, err := io.Copy(io.Discard, c.Request.Body)
		require.NoError(t, err)
		c.Data(200, "application/json", []byte(`{"data":[{"b64_json":"AQIDBA=="}]}`))
	})
	req := httptest.NewRequest("POST", "/v1/images", &compressed)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	engine.ServeHTTP(httptest.NewRecorder(), req)
	entry := finish(t, s)
	assert.Equal(t, "ready", entry.State)
	saved := bodyFile(t, s, entry, "request")
	assert.NotContains(t, saved, "SECRET")
	assert.Contains(t, saved, "signature=keep")
	var meta Metadata
	data, err := os.ReadFile(filepath.Join(s.root, entry.ID, "metadata.json"))
	require.NoError(t, err)
	require.NoError(t, common.Unmarshal(data, &meta))
	require.Len(t, meta.Files, 2)
	for _, attachment := range meta.Files {
		data, err = os.ReadFile(filepath.Join(s.root, entry.ID, attachment.ID))
		require.NoError(t, err)
		assert.Equal(t, []byte{1, 2, 3, 4}, data)
	}
}

func TestStorageFailureAndInterruption(t *testing.T) {
	for _, diskFailure := range []bool{false, true} {
		t.Run(fmt.Sprint(diskFailure), func(t *testing.T) {
			s, engine := fixture(t)
			if diskFailure {
				s.freeBytes = func() (uint64, error) { return 0, fmt.Errorf("test disk unavailable") }
			}
			engine.POST("/v1/test", func(c *gin.Context) {
				_, err := io.Copy(io.Discard, c.Request.Body)
				require.NoError(t, err)
				c.JSON(200, gin.H{"ok": true})
			})
			req := httptest.NewRequest("POST", "/v1/test", strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			if !diskFailure {
				ctx, cancel := context.WithCancel(req.Context())
				cancel()
				req = req.WithContext(ctx)
			}
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			assert.Equal(t, 200, rec.Code)
			entry := finish(t, s)
			assert.Equal(t, "incomplete", entry.State)
			if !diskFailure {
				assert.Equal(t, "interrupted", entry.Outcome)
			}
		})
	}
}

func TestSocketCapture(t *testing.T) {
	s, engine := fixture(t)
	engine.GET("/v1/responses", func(c *gin.Context) {
		socket := SocketFor(c)
		require.NotNil(t, socket)
		socket.Message("request", 1, []byte(`{"type":"response.create","api_key":"SECRET","response":{"model":"test"}}`))
		socket.Message("response", 1, []byte(`{"type":"response.completed","text":"done"}`))
		socket.Message("response", 2, []byte{0, 255, 128})
		socket.Identify(c, "session-ws-0")
	})
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/v1/responses", nil))
	entry := finish(t, s)
	assert.Equal(t, "websocket", entry.Protocol)
	assert.Equal(t, "ready", entry.State)
	assert.NotContains(t, bodyFile(t, s, entry, "request"), "SECRET")
	assert.Contains(t, bodyFile(t, s, entry, "response"), "AP+A")
}

func TestAPIAndCleanup(t *testing.T) {
	s, _ := fixture(t)
	expired := Entry{ID: uuid.NewString(), RequestID: "old", ExpiresAt: time.Now().Add(-time.Hour).Unix(), State: "ready"}
	entry := Entry{ID: uuid.NewString(), RequestID: "current", UserID: 42, Username: "alice", State: "ready", ExpiresAt: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, s.db.Create(&[]Entry{expired, entry}).Error)
	for _, item := range []Entry{expired, entry} {
		dir, _ := s.directory(item.ID)
		require.NoError(t, os.MkdirAll(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(`{"files":[]}`), 0600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "request.body"), []byte(`{"hello":"world"}`), 0600))
	}
	engine := gin.New()
	audited := []string{}
	s.Register(engine, func(c *gin.Context) {
		if c.GetHeader("X-Test-Role") != "root" {
			c.AbortWithStatus(403)
		}
	}, func(_ *gin.Context, action, id string) { audited = append(audited, action) })
	for _, path := range []string{"/api/request-logs", "/api/request-logs/config", "/api/request-logs/stats", "/api/request-logs/" + entry.ID, "/api/request-logs/" + entry.ID + "/body/request", "/api/request-logs/" + entry.ID + "/files/unknown"} {
		for _, role := range []string{"", "user", "admin"} {
			req := httptest.NewRequest("GET", path, nil)
			req.Header.Set("X-Test-Role", role)
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			assert.Equal(t, 403, rec.Code)
		}
	}
	call := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("X-Test-Role", "root")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	rec := call("GET", "/api/request-logs?user_id=42")
	require.Equal(t, 200, rec.Code)
	assert.Contains(t, rec.Body.String(), "alice")
	assert.NotContains(t, rec.Body.String(), "metadata")
	assert.Equal(t, 400, call("GET", "/api/request-logs?user_id=invalid").Code)
	assert.Equal(t, 200, call("GET", "/api/request-logs/"+entry.ID+"/body/request").Code)
	assert.Equal(t, 200, call("GET", "/api/request-logs/"+entry.ID+"/body/request?download=1").Code)
	assert.Equal(t, 404, call("GET", "/api/request-logs/"+entry.ID+"/body/metadata").Code)
	assert.Equal(t, 404, call("GET", "/api/request-logs/"+expired.ID).Code)
	s.cleanup()
	assert.NoDirExists(t, filepath.Join(s.root, expired.ID))
	assert.Equal(t, 200, call("DELETE", "/api/request-logs/"+entry.ID).Code)
	assert.NoDirExists(t, filepath.Join(s.root, entry.ID))
	assert.Contains(t, audited, "request_log.delete")
}

// Optional real-engine DSNs target isolated databases created for this suite.
func TestDatabaseCompatibility(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var dialector gorm.Dialector
			switch dialect {
			case "sqlite":
				path := os.Getenv("REQUESTLOG_TEST_SQLITE_PATH")
				if path == "" {
					path = filepath.Join(t.TempDir(), "compat.db")
				}
				dialector = sqlite.Open(path)
			case "mysql":
				dsn := os.Getenv("REQUESTLOG_TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("REQUESTLOG_TEST_MYSQL_DSN is unset")
				}
				dialector = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("REQUESTLOG_TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("REQUESTLOG_TEST_POSTGRES_DSN is unset")
				}
				dialector = postgres.Open(dsn)
			}
			db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			require.NoError(t, err)
			var version string
			versionSQL := "SELECT version()"
			if dialect == "sqlite" {
				versionSQL = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(versionSQL).Scan(&version).Error)
			t.Logf("database version %s", version)
			var originalOptions []struct {
				Key   string
				Value string
			}
			if db.Migrator().HasTable("options") {
				require.NoError(t, db.Table("options").Where(map[string]any{"key": "RequestLogUpgradeSentinel"}).Delete(&struct{ Key string }{Key: "RequestLogUpgradeSentinel"}).Error)
				require.NoError(t, db.Table("options").Create(map[string]any{"key": "RequestLogUpgradeSentinel", "value": "preserve-用户"}).Error)
				require.NoError(t, db.Table("options").Find(&originalOptions).Error)
			}
			require.NoError(t, db.Migrator().DropTable(&Entry{}, &Config{}))
			for range 2 {
				s, e := New(db, t.TempDir())
				require.NoError(t, e)
				s.Close()
			}
			entry := Entry{ID: uuid.NewString(), UserID: 42, Username: "用户", RequestID: "compat-request", ExpiresAt: time.Now().Add(time.Hour).Unix(), State: "ready"}
			require.NoError(t, db.Create(&entry).Error)
			root := t.TempDir()
			s, err := New(db, root)
			require.NoError(t, err)
			s.Close()
			var actual Entry
			require.NoError(t, db.Where("user_id = ?", 42).First(&actual).Error)
			assert.Equal(t, entry, actual)
			cfg := s.Config()
			cfg.Enabled = true
			require.NoError(t, s.SetConfig(cfg))
			assert.True(t, s.Config().Enabled)
			assert.True(t, db.Migrator().HasIndex(&Entry{}, "idx_request_log_user_time"))
			assert.True(t, db.Migrator().HasIndex(&Entry{}, "idx_request_log_entries_expires_at"))
			require.NoError(t, s.deleteEntry(entry.ID))
			if originalOptions != nil {
				var upgradedOptions []struct {
					Key   string
					Value string
				}
				require.NoError(t, db.Table("options").Find(&upgradedOptions).Error)
				assert.ElementsMatch(t, originalOptions, upgradedOptions)
			}
		})
	}
}

func TestPendingRecoveryAndUntrustedFiles(t *testing.T) {
	s, _ := fixture(t)
	s.Close()
	entry := Entry{ID: uuid.NewString(), RequestID: "recover-me", StartedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix(), State: "processing"}
	dir, _ := s.directory(entry.ID)
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "request.pending"), []byte(`{"messages":[{"content":"recover"}],"api_key":"SECRET"}`), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(`{"request_headers":{"Content-Type":["application/json"]},"request_complete":true,"response_complete":true,"files":[]}`), 0600))
	require.NoError(t, s.db.Create(&entry).Error)
	recovered, err := New(s.db, s.root)
	require.NoError(t, err)
	recovered.Close()
	var result Entry
	require.NoError(t, s.db.First(&result, "id = ?", entry.ID).Error)
	assert.Equal(t, "ready", result.State)
	assert.NotContains(t, bodyFile(t, s, result, "request"), "SECRET")
	assert.NoFileExists(t, filepath.Join(dir, "request.pending"))
	// A stored SVG must remain a download even with MIME parameters.
	file, err := os.CreateTemp(t.TempDir(), "svg")
	require.NoError(t, err)
	defer file.Close()
	_, err = file.WriteString(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest("GET", "/file", nil)
	s.serve(c, file, "image.svg", "image/svg+xml; charset=utf-8")
	assert.Contains(t, rec.Header().Get("Content-Disposition"), "attachment")
	assert.Equal(t, "application/octet-stream", rec.Header().Get("Content-Type"))
}

func TestStreamingErrorIsSearchableAsFailure(t *testing.T) {
	s, engine := fixture(t)
	engine.POST("/v1/responses", func(c *gin.Context) {
		c.Data(200, "text/event-stream", []byte("event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"upstream failed\"}}\n\n"))
	})
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/responses", nil))
	entry := finish(t, s)
	assert.Equal(t, 200, entry.Status)
	assert.Equal(t, "failed", entry.Outcome)
	assert.Contains(t, bodyFile(t, s, entry, "response"), "upstream failed")
}

func TestBodyPaginationPreservesUTF8AndFileRanges(t *testing.T) {
	s, _ := fixture(t)
	entry := Entry{ID: uuid.NewString(), State: "ready", ExpiresAt: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, s.db.Create(&entry).Error)
	dir, _ := s.directory(entry.ID)
	require.NoError(t, os.MkdirAll(dir, 0700))
	text := strings.Repeat("a", 256*1024-1) + "中tail"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "response.body"), []byte(text), 0600))
	fileID := uuid.NewString()
	require.NoError(t, os.WriteFile(filepath.Join(dir, fileID), []byte{1, 2, 3, 4}, 0600))
	metadata, err := common.Marshal(Metadata{Files: []File{{ID: fileID, Name: "sound.wav", ContentType: "audio/wav", Size: 4}}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metadata.json"), metadata, 0600))
	engine := gin.New()
	s.Register(engine, func(c *gin.Context) { c.Next() }, func(*gin.Context, string, string) {})
	var complete strings.Builder
	offset := int64(0)
	for {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", fmt.Sprintf("/api/request-logs/%s/body/response?offset=%d", entry.ID, offset), nil)
		engine.ServeHTTP(rec, req)
		require.Equal(t, 200, rec.Code)
		var page struct {
			Data struct {
				Text       string `json:"text"`
				NextOffset int64  `json:"next_offset"`
				HasMore    bool   `json:"has_more"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &page))
		complete.WriteString(page.Data.Text)
		if !page.Data.HasMore {
			break
		}
		require.Greater(t, page.Data.NextOffset, offset)
		offset = page.Data.NextOffset
	}
	assert.Equal(t, text, complete.String())
	req := httptest.NewRequest("GET", "/api/request-logs/"+entry.ID+"/files/"+fileID, nil)
	req.Header.Set("Range", "bytes=1-2")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	assert.Equal(t, 206, rec.Code)
	assert.Equal(t, []byte{2, 3}, rec.Body.Bytes())
	assert.Equal(t, "bytes 1-2/4", rec.Header().Get("Content-Range"))
}

func TestHeaderlessJSONAndPlainSSE(t *testing.T) {
	s, engine := fixture(t)
	engine.POST("/v1/plain", func(c *gin.Context) {
		_, err := io.Copy(io.Discard, c.Request.Body)
		require.NoError(t, err)
		c.Data(200, "text/event-stream", []byte("data: plain text\n\ndata: [DONE]\n\n"))
	})
	req := httptest.NewRequest("POST", "/v1/plain", strings.NewReader(`{"api_key":"SECRET","key":"business-value"}`))
	engine.ServeHTTP(httptest.NewRecorder(), req)
	entry := finish(t, s)
	assert.Equal(t, "ready", entry.State)
	saved := bodyFile(t, s, entry, "request")
	assert.NotContains(t, saved, "SECRET")
	assert.Contains(t, saved, "business-value")
	assert.Equal(t, "data: plain text\n\ndata: [DONE]\n\n", bodyFile(t, s, entry, "response"))
}
