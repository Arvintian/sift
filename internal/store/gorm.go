package store

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/Arvintian/sift/internal/model"
)

// Supported drivers.
const (
	DriverSQLite = "sqlite"
	DriverMySQL  = "mysql"
)

// GormStore is a SQL-backed Store implementation using GORM.
// Supported drivers: SQLite (file-based, zero-ops) and MySQL.
type GormStore struct {
	db *gorm.DB
}

// GormOptions configures the SQL store.
type GormOptions struct {
	// Driver selects the database backend: "sqlite" (default) or "mysql".
	Driver string
	// DSN is the sqlite file path (for DriverSQLite) or a go-sql-driver
	// DSN such as "user:pass@tcp(127.0.0.1:3306)/sift?parseTime=true"
	// (for DriverMySQL).
	DSN string
	// Debug enables verbose SQL logging.
	Debug bool
}

// NewGormStore opens (creating if needed) the database and runs
// auto-migration.
func NewGormStore(opts GormOptions) (*GormStore, error) {
	cfg := &gorm.Config{}
	if opts.Debug {
		// Verbose SQL trace, but drop the constant job-queue polling noise
		// from pipeline workers (they would flood debug logs while idle).
		cfg.Logger = quietPollLogger{newSQLLogger(logger.Info)}
	} else {
		// Release: Warn level keeps fast queries (incl. empty-queue polls,
		// which surface as ErrRecordNotFound) out of the logs.
		cfg.Logger = newSQLLogger(logger.Warn)
	}

	var db *gorm.DB
	var err error
	switch opts.Driver {
	case "", DriverSQLite:
		db, err = gorm.Open(
			sqlite.Open(opts.DSN+"?_busy_timeout=5000&_journal_mode=WAL"), cfg)
		if err != nil {
			return nil, fmt.Errorf("open sqlite: %w", err)
		}
	case DriverMySQL:
		db, err = gorm.Open(mysql.Open(opts.DSN), cfg)
		if err != nil {
			return nil, fmt.Errorf("open mysql: %w", err)
		}
	default:
		return nil, fmt.Errorf("unsupported store driver %q", opts.Driver)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	switch opts.Driver {
	case "", DriverSQLite:
		// SQLite performs best with a single writer; WAL allows concurrent reads.
		sqlDB.SetMaxOpenConns(1)
	default:
		sqlDB.SetMaxOpenConns(50)
		sqlDB.SetMaxIdleConns(10)
		sqlDB.SetConnMaxLifetime(time.Hour)
	}

	if err := db.AutoMigrate(
		&modelEntity{}, &datasetEntity{}, &documentEntity{}, &chunkEntity{}, &jobEntity{},
	); err != nil {
		return nil, fmt.Errorf("auto migrate: %w", err)
	}
	return &GormStore{db: db}, nil
}

// Close closes the underlying SQL pool.
func (s *GormStore) Close() error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// newSQLLogger builds the GORM logger used by the store.
func newSQLLogger(level logger.LogLevel) logger.Interface {
	return logger.New(
		log.New(os.Stdout, "\r\n", log.LstdFlags),
		logger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  level,
			IgnoreRecordNotFoundError: true,
		},
	)
}

// quietPollLogger drops traces of the job-queue polling SQL (LeaseJob /
// RecoverStaleJobs), which fire constantly while the queue is idle. Only
// installed in debug mode; fc's result is memoized so the SQL string is
// formatted once per query instead of once in the filter and again in the
// wrapped logger.
type quietPollLogger struct{ logger.Interface }

func (l quietPollLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	sql, rows := fc()
	if strings.Contains(sql, "job_entities") &&
		(strings.Contains(sql, "available_at") || strings.Contains(sql, "locked_until")) {
		return
	}
	cached := func() (string, int64) { return sql, rows }
	l.Interface.Trace(ctx, begin, cached, err)
}

func mapGormErr(err error) error {
	if err == gorm.ErrRecordNotFound {
		return model.ErrNotFound
	}
	return err
}

var _ Store = (*GormStore)(nil)
