package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"lure.local/server/internal/config"
	"lure.local/server/internal/model"
	moderncsqlite "modernc.org/sqlite"
)

type Store struct {
	ORM *gorm.DB
	SQL *sql.DB
}

type BackupService struct {
	SQL *sql.DB
	ORM *gorm.DB
	dir string
}

const (
	sqliteMaxOpenConns = 4
	sqliteMaxIdleConns = 4
)

func Open(cfg config.DatabaseConfig) (*Store, error) {
	var dialector gorm.Dialector
	switch cfg.Driver {
	case "sqlite":
		dialector = sqlite.Open(withSQLiteDefaults(cfg.DSN))
	default:
		return nil, fmt.Errorf("unsupported database driver %q", cfg.Driver)
	}

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("get sql database: %w", err)
	}
	if cfg.Driver == "sqlite" {
		// WAL permits concurrent readers while SQLite still serializes writes.
		// A small pool prevents read requests from forming one global queue without
		// creating dozens of connections that only compete for the same writer lock.
		sqlDB.SetMaxIdleConns(sqliteMaxIdleConns)
		sqlDB.SetMaxOpenConns(sqliteMaxOpenConns)
		sqlDB.SetConnMaxLifetime(0)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	return &Store{ORM: db, SQL: sqlDB}, nil
}

func withSQLiteDefaults(dsn string) string {
	lower := strings.ToLower(dsn)
	parameters := make([]string, 0, 3)
	if !strings.Contains(lower, "_pragma=foreign_keys") {
		parameters = append(parameters, "_pragma=foreign_keys(1)")
	}
	if !strings.Contains(lower, "_pragma=busy_timeout") {
		parameters = append(parameters, "_pragma=busy_timeout(5000)")
	}
	// BEGIN IMMEDIATE acquires SQLite's single writer slot before a transaction
	// reads. This lets busy_timeout queue short write bursts instead of failing
	// later while upgrading a read transaction to a writer.
	if !strings.Contains(lower, "_txlock=") {
		parameters = append(parameters, "_txlock=immediate")
	}
	if len(parameters) == 0 {
		return dsn
	}
	separator := "?"
	if strings.Contains(dsn, "?") {
		separator = "&"
	}
	return dsn + separator + strings.Join(parameters, "&")
}

func (store *Store) Close() error {
	return store.SQL.Close()
}

func NewBackupService(sqlDB *sql.DB, orm *gorm.DB, dir string) *BackupService {
	return &BackupService{SQL: sqlDB, ORM: orm, dir: dir}
}

func (service *BackupService) Create(ctx context.Context) (model.BackupRecord, error) {
	record := model.BackupRecord{Status: "running"}
	if err := service.ORM.WithContext(ctx).Create(&record).Error; err != nil {
		return model.BackupRecord{}, err
	}

	if err := os.MkdirAll(service.dir, 0o750); err != nil {
		return service.fail(ctx, record, fmt.Errorf("create backup directory: %w", err))
	}
	fileName := "lure-" + time.Now().UTC().Format("20060102T150405.000000000Z") + ".db"
	path := filepath.Join(service.dir, fileName)
	conn, err := service.SQL.Conn(ctx)
	if err != nil {
		return service.fail(ctx, record, fmt.Errorf("reserve sqlite connection: %w", err))
	}

	err = conn.Raw(func(driverConn any) error {
		backuper, ok := driverConn.(interface {
			NewBackup(string) (*moderncsqlite.Backup, error)
		})
		if !ok {
			return errors.New("sqlite driver does not support online backup")
		}
		backup, err := backuper.NewBackup(path)
		if err != nil {
			return err
		}
		if _, err := backup.Step(-1); err != nil {
			_ = backup.Finish()
			return err
		}
		return backup.Finish()
	})
	closeErr := conn.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(path)
		return service.fail(ctx, record, fmt.Errorf("backup sqlite database: %w", err))
	}
	info, err := os.Stat(path)
	if err != nil {
		return service.fail(ctx, record, fmt.Errorf("inspect backup: %w", err))
	}
	completedAt := time.Now()
	updates := map[string]any{"status": "completed", "file_name": fileName, "size_bytes": info.Size(), "completed_at": completedAt}
	if err := service.ORM.WithContext(ctx).Model(&record).Updates(updates).Error; err != nil {
		return model.BackupRecord{}, err
	}
	record.Status, record.FileName, record.SizeBytes, record.CompletedAt = "completed", fileName, info.Size(), &completedAt
	return record, nil
}

func (service *BackupService) fail(ctx context.Context, record model.BackupRecord, cause error) (model.BackupRecord, error) {
	completedAt := time.Now()
	reason := cause.Error()
	if len(reason) > 1000 {
		reason = reason[:1000]
	}
	_ = service.ORM.WithContext(ctx).Model(&record).Updates(map[string]any{
		"status": "failed", "failure_reason": reason, "completed_at": completedAt,
	}).Error
	record.Status, record.FailureReason, record.CompletedAt = "failed", reason, &completedAt
	return record, cause
}
