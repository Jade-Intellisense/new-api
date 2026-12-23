// Package requestlog records the client side of relay traffic independently of
// provider adaptors and billing. Hosts supply the database and authorization.
package requestlog

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shirou/gopsutil/disk"
	"gorm.io/gorm"
)

type Config struct {
	ID            int  `json:"-" gorm:"primaryKey"`
	Enabled       bool `json:"enabled"`
	SaveRequest   bool `json:"save_request"`
	SaveResponse  bool `json:"save_response"`
	SaveMedia     bool `json:"save_media"`
	RetentionDays int  `json:"retention_days"`
	MinFreeGB     int  `json:"min_free_gb"`
}

func (Config) TableName() string { return "request_log_config" }

type Service struct {
	db           *gorm.DB
	root         string
	config       atomic.Pointer[Config]
	configMu     sync.Mutex
	queue        chan *capture
	stop         chan struct{}
	done         chan struct{}
	closeOnce    sync.Once
	failures     atomic.Int64
	lastCleanup  atomic.Int64
	cleanupError atomic.Bool
	live         sync.Map
	freeBytes    func() (uint64, error)
}

var active atomic.Pointer[Service]

// New owns only its two tables and storage directory. It never migrates host tables.
func New(db *gorm.DB, root string) (*Service, error) {
	if db == nil {
		return nil, fmt.Errorf("request log database is unavailable")
	}
	if root == "" {
		root = os.Getenv("REQUEST_LOG_DIR")
		if root == "" {
			root = "./request-logs"
		}
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	if err = db.AutoMigrate(&Entry{}, &Config{}); err != nil {
		return nil, err
	}
	cfg := Config{ID: 1, SaveRequest: true, SaveResponse: true, SaveMedia: true, RetentionDays: 30, MinFreeGB: 10}
	if err = db.Where("id = ?", 1).FirstOrCreate(&cfg).Error; err != nil {
		return nil, err
	}
	s := &Service{db: db, root: root, queue: make(chan *capture, 64), stop: make(chan struct{}), done: make(chan struct{})}
	s.config.Store(&cfg)
	s.freeBytes = func() (uint64, error) {
		stat, err := disk.Usage(root)
		if err != nil {
			return 0, err
		}
		return stat.Free, nil
	}
	s.recoverPending()
	s.cleanup()
	go s.run()
	return s, nil
}

func Activate(s *Service)         { active.Store(s) }
func (s *Service) Close()         { s.closeOnce.Do(func() { close(s.stop); <-s.done }) }
func (s *Service) Config() Config { return *s.config.Load() }
func (s *Service) SetConfig(cfg Config) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()
	if cfg.RetentionDays < 1 || cfg.RetentionDays > 3650 || cfg.MinFreeGB < 0 || cfg.MinFreeGB > 1048576 {
		return fmt.Errorf("invalid request log configuration")
	}
	cfg.ID = 1
	if err := s.db.Save(&cfg).Error; err != nil {
		return err
	}
	s.config.Store(&cfg)
	return nil
}
func (s *Service) report(err error) {
	s.failures.Add(1)
	// Report the first failure and then once per hundred failures without payloads.
	if n := s.failures.Load(); n == 1 || n%100 == 0 {
		common.SysError(common.LogText("request log storage failure (%d): %s", n, err))
	}
}
func (s *Service) run() {
	defer close(s.done)
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case job := <-s.queue:
			s.finalize(job)
		case <-ticker.C:
			s.cleanup()
		case <-s.stop:
			for {
				select {
				case job := <-s.queue:
					s.finalize(job)
				default:
					return
				}
			}
		}
	}
}
