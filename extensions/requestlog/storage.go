package requestlog

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/QuantumNous/new-api/common"
)

func (s *Service) finalize(job *capture) {
	defer s.live.Delete(job.entry.ID)
	defer func() {
		if recover() != nil {
			s.report(errProcessing)
			s.db.Model(&Entry{}).Where("id = ?", job.entry.ID).Updates(map[string]any{"state": "incomplete", "capture_error": "processing_error"})
			_ = os.RemoveAll(job.dir)
		}
	}()
	if !job.failed {
		for _, side := range []struct{ name, kind string }{{"request", job.requestType}, {"response", job.responseType}} {
			if err := (payloadCodec{job: job, side: side.name}).archive(side.kind); err != nil {
				job.fail(err)
			}
		}
		data, err := common.Marshal(job.meta)
		if err == nil {
			err = os.WriteFile(filepath.Join(job.dir, "metadata.json"), data, 0600)
		}
		if err != nil {
			job.fail(err)
		}
	}
	// No raw unsanitized payload is ever served, even if processing failed.
	_ = os.Remove(filepath.Join(job.dir, "request.pending"))
	_ = os.Remove(filepath.Join(job.dir, "response.pending"))
	job.entry.State = "ready"
	if job.failed || job.entry.CaptureError != "" {
		job.entry.State = "incomplete"
	}
	_ = filepath.WalkDir(job.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			if info, e := d.Info(); e == nil {
				job.entry.StoredBytes += info.Size()
			}
		}
		return nil
	})
	if err := s.db.Save(&job.entry).Error; err != nil {
		s.report(err)
	}
}

// archiveWriter checks the disk reserve during large post-processing copies.
// Each write is bounded even when a JSON token contains a large base64 string.
type archiveWriter struct {
	file    *os.File
	job     *capture
	checked int
}

func (w *archiveWriter) Write(data []byte) (int, error) {
	total := 0
	for len(data) > 0 {
		size := min(len(data), 64*1024)
		if w.checked >= 8<<20 {
			free, err := w.job.service.freeBytes()
			if err != nil {
				return total, err
			}
			if free < uint64(w.job.cfg.MinFreeGB)*1_000_000_000 {
				return total, fmt.Errorf("request log disk reserve reached")
			}
			w.checked = 0
		}
		n, err := w.file.Write(data[:size])
		total += n
		w.checked += n
		if err != nil {
			return total, err
		}
		if n != size {
			return total, io.ErrShortWrite
		}
		data = data[n:]
	}
	return total, nil
}

// Processing rows and their private pending files form a durable work queue.
// This deployment uses one process per storage directory.
func (s *Service) recoverPending() {
	var entries []Entry
	if err := s.db.Where("state = ?", "processing").Find(&entries).Error; err != nil {
		s.report(err)
		return
	}
	for _, entry := range entries {
		dir, err := s.directory(entry.ID)
		if err != nil {
			s.report(err)
			continue
		}
		job := &capture{service: s, cfg: s.Config(), entry: entry, dir: dir}
		f, err := os.Open(filepath.Join(dir, "metadata.json"))
		if err == nil {
			err = common.DecodeJson(f, &job.meta)
			_ = f.Close()
		}
		if err != nil {
			job.failed = true
			job.entry.CaptureError = "recovery_failed"
		} else {
			job.requestType = http.Header(job.meta.RequestHeaders).Get("Content-Type")
			job.responseType = http.Header(job.meta.ResponseHeaders).Get("Content-Type")
			if entry.Protocol == "websocket" {
				job.socket = true
				job.requestType = "application/x-ndjson"
				job.responseType = "application/x-ndjson"
			}
		}
		s.finalize(job)
	}
}
