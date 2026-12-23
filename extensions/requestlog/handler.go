package requestlog

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var errProcessing = errors.New("request log processing failed")

// Register receives host authorization and audit callbacks to keep the extension
// independent of middleware, controllers, relay adaptors and the log database.
func (s *Service) Register(engine *gin.Engine, authorize gin.HandlerFunc, audit func(*gin.Context, string, string)) {
	group := engine.Group("/api/request-logs", authorize)
	group.Use(func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Next() })
	group.GET("", s.list)
	group.GET("/config", func(c *gin.Context) { ok(c, map[string]any{"config": s.Config(), "directory": s.root}) })
	group.PUT("/config", func(c *gin.Context) {
		var cfg Config
		if err := common.DecodeJson(io.LimitReader(c.Request.Body, 4096), &cfg); err != nil {
			failure(c, 400)
			return
		}
		if err := s.SetConfig(cfg); err != nil {
			failure(c, 400)
			return
		}
		audit(c, "request_log.configure", "")
		ok(c, s.Config())
	})
	group.GET("/stats", s.stats)
	group.GET("/:id", func(c *gin.Context) {
		entry, meta, found := s.load(c)
		if !found {
			return
		}
		audit(c, "request_log.view", entry.ID)
		ok(c, map[string]any{"entry": entry, "metadata": meta})
	})
	group.GET("/:id/body/:side", func(c *gin.Context) {
		entry, meta, found := s.load(c)
		if !found {
			return
		}
		side := c.Param("side")
		if side != "request" && side != "response" {
			failure(c, 404)
			return
		}
		dir, _ := s.directory(entry.ID)
		file, err := os.Open(filepath.Join(dir, side+".body"))
		if err != nil {
			failure(c, 404)
			return
		}
		defer file.Close()
		audit(c, "request_log.body", entry.ID)
		if c.Query("download") == "1" {
			s.serve(c, file, side+".txt", "application/octet-stream")
			return
		}
		offset, err := strconv.ParseInt(c.DefaultQuery("offset", "0"), 10, 64)
		if err != nil || offset < 0 {
			failure(c, 400)
			return
		}
		if _, err = file.Seek(offset, io.SeekStart); err != nil {
			failure(c, 400)
			return
		}
		data, err := io.ReadAll(io.LimitReader(file, 256*1024+1))
		if err != nil {
			failure(c, 500)
			return
		}
		more := len(data) > 256*1024
		if more {
			data = data[:256*1024]
			// Only back up over a split trailing rune. Invalid bytes earlier
			// in a text payload must never cause an empty, non-advancing page.
			end := len(data)
			for end > max(len(data)-utf8.UTFMax, 0) && !utf8.RuneStart(data[end-1]) {
				end--
			}
			start := max(end-1, 0)
			if !utf8.FullRune(data[start:]) {
				data = data[:start]
			}
		}
		headers := meta.ResponseHeaders
		if side == "request" {
			headers = meta.RequestHeaders
		}
		ok(c, map[string]any{"text": string(data), "next_offset": offset + int64(len(data)), "has_more": more, "content_type": http.Header(headers).Get("Content-Type")})
	})
	group.GET("/:id/files/:fileID", func(c *gin.Context) {
		entry, meta, found := s.load(c)
		if !found {
			return
		}
		for _, attachment := range meta.Files {
			if attachment.ID != c.Param("fileID") {
				continue
			}
			dir, _ := s.directory(entry.ID)
			if _, err := s.directory(attachment.ID); err != nil {
				failure(c, 404)
				return
			}
			file, err := os.Open(filepath.Join(dir, attachment.ID))
			if err != nil {
				failure(c, 404)
				return
			}
			defer file.Close()
			audit(c, "request_log.download", entry.ID)
			s.serve(c, file, attachment.Name, attachment.ContentType)
			return
		}
		failure(c, 404)
	})
	group.DELETE("/:id", func(c *gin.Context) {
		var entry Entry
		if err := s.db.Where("id = ?", c.Param("id")).First(&entry).Error; err != nil {
			failure(c, 404)
			return
		}
		if entry.State == "processing" {
			failure(c, 409)
			return
		}
		if err := s.deleteEntry(entry.ID); err != nil {
			failure(c, 500)
			return
		}
		audit(c, "request_log.delete", entry.ID)
		ok(c, nil)
	})
}
func ok(c *gin.Context, data any) { c.JSON(200, gin.H{"success": true, "data": data}) }
func failure(c *gin.Context, status int) {
	c.AbortWithStatusJSON(status, gin.H{"success": false, "message": "Request failed"})
}
func (s *Service) list(c *gin.Context) {
	page, err := strconv.Atoi(c.DefaultQuery("p", "1"))
	if err != nil || page < 1 || page > 100000 {
		failure(c, 400)
		return
	}
	size, err := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if err != nil || size < 1 || size > 100 {
		failure(c, 400)
		return
	}
	query := s.db.Model(&Entry{}).Where("expires_at >= ?", time.Now().Unix())
	for _, field := range []string{"username", "model", "token_name", "outcome", "protocol"} {
		if value := c.Query(field); value != "" {
			query = query.Where(field+" = ?", value)
		}
	}
	for _, field := range []string{"user_id", "channel_id"} {
		if value := c.Query(field); value != "" {
			id, e := strconv.Atoi(value)
			if e != nil || id < 0 {
				failure(c, 400)
				return
			}
			query = query.Where(field+" = ?", id)
		}
	}
	for _, bound := range []struct{ key, operator string }{{"start_timestamp", ">="}, {"end_timestamp", "<="}} {
		if value := c.Query(bound.key); value != "" {
			n, e := strconv.ParseInt(value, 10, 64)
			if e != nil || n < 0 {
				failure(c, 400)
				return
			}
			query = query.Where("started_at "+bound.operator+" ?", n)
		}
	}
	if id := c.Query("request_id"); id != "" {
		base, _, _ := strings.Cut(id, "-ws-")
		query = query.Where("request_id IN ?", []string{id, base})
	}
	var total int64
	if err = query.Count(&total).Error; err != nil {
		failure(c, 500)
		return
	}
	entries := []Entry{}
	if err = query.Order("started_at DESC").Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&entries).Error; err != nil {
		failure(c, 500)
		return
	}
	ok(c, gin.H{"items": entries, "total": total})
}
func (s *Service) load(c *gin.Context) (Entry, Metadata, bool) {
	var entry Entry
	meta := Metadata{Files: []File{}}
	if err := s.db.Where("id = ? AND expires_at >= ?", c.Param("id"), time.Now().Unix()).First(&entry).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			failure(c, 404)
		} else {
			failure(c, 500)
		}
		return entry, meta, false
	}
	if entry.State == "processing" {
		failure(c, 409)
		return entry, meta, false
	}
	dir, err := s.directory(entry.ID)
	if err != nil {
		failure(c, 404)
		return entry, meta, false
	}
	f, err := os.Open(filepath.Join(dir, "metadata.json"))
	if err == nil {
		defer f.Close()
		if err = common.DecodeJson(f, &meta); err != nil {
			failure(c, 500)
			return entry, meta, false
		}
	}
	return entry, meta, true
}
func (s *Service) stats(c *gin.Context) {
	var totals struct {
		Count int64
		Bytes int64
	}
	if err := s.db.Model(&Entry{}).Select("COUNT(*) AS count, COALESCE(SUM(stored_bytes), 0) AS bytes").Scan(&totals).Error; err != nil {
		failure(c, 500)
		return
	}
	free, err := s.freeBytes()
	ok(c, gin.H{"count": totals.Count, "stored_bytes": totals.Bytes, "free_bytes": free, "storage_available": err == nil && free >= uint64(s.Config().MinFreeGB)*1_000_000_000, "failures": s.failures.Load(), "last_cleanup": s.lastCleanup.Load(), "cleanup_failed": s.cleanupError.Load()})
}
func (s *Service) serve(c *gin.Context, file *os.File, name, kind string) {
	info, err := file.Stat()
	if err != nil {
		failure(c, 500)
		return
	}
	parsedType, _, err := mime.ParseMediaType(kind)
	if err != nil {
		parsedType = "application/octet-stream"
	}
	kind = parsedType
	disposition := "attachment"
	if c.Query("download") != "1" && (strings.HasPrefix(kind, "image/") && kind != "image/svg+xml" || strings.HasPrefix(kind, "audio/") || strings.HasPrefix(kind, "video/")) {
		disposition = "inline"
	} else {
		kind = "application/octet-stream"
	}
	c.Header("Content-Type", kind)
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Length", fmt.Sprint(info.Size()))
	http.ServeContent(c.Writer, c.Request, name, info.ModTime(), file)
}
