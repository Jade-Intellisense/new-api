package requestlog

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
)

type Entry struct {
	ID            string `json:"id" gorm:"primaryKey;size:36"`
	RequestID     string `json:"request_id" gorm:"size:128;index"`
	UserID        int    `json:"user_id" gorm:"index:idx_request_log_user_time,priority:1"`
	Username      string `json:"username" gorm:"size:191;index"`
	Model         string `json:"model" gorm:"size:191;index"`
	ChannelID     int    `json:"channel_id" gorm:"index"`
	TokenID       int    `json:"token_id"`
	TokenName     string `json:"token_name" gorm:"size:191"`
	Method        string `json:"method" gorm:"size:16"`
	Path          string `json:"path" gorm:"type:text"`
	Status        int    `json:"status"`
	Outcome       string `json:"outcome" gorm:"size:24;index"`
	Protocol      string `json:"protocol" gorm:"size:16"`
	StartedAt     int64  `json:"started_at" gorm:"index;index:idx_request_log_user_time,priority:2"`
	DurationMS    int64  `json:"duration_ms"`
	ExpiresAt     int64  `json:"expires_at" gorm:"index"`
	RequestBytes  int64  `json:"request_bytes"`
	ResponseBytes int64  `json:"response_bytes"`
	StoredBytes   int64  `json:"stored_bytes"`
	State         string `json:"state" gorm:"size:24;index"`
	CaptureError  string `json:"capture_error" gorm:"size:191"`
}

func (Entry) TableName() string { return "request_log_entries" }

type File struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Side        string `json:"side"`
}

type Metadata struct {
	RequestHeaders   map[string][]string `json:"request_headers"`
	ResponseHeaders  map[string][]string `json:"response_headers"`
	Query            string              `json:"query"`
	IP               string              `json:"ip"`
	RequestComplete  bool                `json:"request_complete"`
	ResponseComplete bool                `json:"response_complete"`
	Files            []File              `json:"files"`
	// Logical IDs correlate a Responses WebSocket session with its consume logs.
	LogicalRequestIDs []string `json:"logical_request_ids,omitempty"`
}

func (s *Service) directory(id string) (string, error) {
	if _, err := uuid.Parse(id); err != nil {
		return "", fmt.Errorf("invalid request log id")
	}
	return filepath.Join(s.root, id), nil
}

func (s *Service) deleteEntry(id string) error {
	dir, err := s.directory(id)
	if err != nil {
		return err
	}
	// Retain the row if removal fails so the next cleanup can retry.
	if err = os.RemoveAll(dir); err != nil {
		return err
	}
	return s.db.Where("id = ?", id).Delete(&Entry{}).Error
}
func (s *Service) cleanup() {
	now := time.Now().Unix()
	var entries []Entry
	err := s.db.Where("expires_at < ? OR (state = ? AND started_at < ?)", now, "processing", now-86400).Find(&entries).Error
	if err != nil {
		s.report(err)
		s.cleanupError.Store(true)
		return
	}
	failed := false
	for _, entry := range entries {
		if err = s.deleteEntry(entry.ID); err != nil {
			s.report(err)
			failed = true
		}
	}
	// Unindexed directories are left by interrupted writes or database outages.
	dirs, err := os.ReadDir(s.root)
	if err != nil {
		s.report(err)
		failed = true
	}
	for _, dir := range dirs {
		if _, live := s.live.Load(dir.Name()); live {
			continue
		}
		if !dir.IsDir() {
			continue
		}
		if _, err = uuid.Parse(dir.Name()); err != nil {
			continue
		}
		info, statErr := dir.Info()
		if statErr != nil || time.Since(info.ModTime()) < 48*time.Hour {
			continue
		}
		var count int64
		if err = s.db.Model(&Entry{}).Where("id = ?", dir.Name()).Count(&count).Error; err != nil {
			s.report(err)
			failed = true
			continue
		}
		if count == 0 {
			if err = os.RemoveAll(filepath.Join(s.root, dir.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.report(err)
				failed = true
			}
		}
	}
	s.cleanupError.Store(failed)
	if !failed {
		s.lastCleanup.Store(now)
	}
}
