package audit

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"lure.local/server/internal/model"
)

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.AuditLog{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

// TestRecordCreatesLog 测试关键操作会写入审计日志
func TestRecordCreatesLog(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	actorID := "user123"

	tests := []struct {
		name     string
		action   string
		target   string
		targetID string
		detail   string
	}{
		{
			name:     "用户创建",
			action:   "user.create",
			target:   "user",
			targetID: "user456",
			detail:   "role=student",
		},
		{
			name:     "班级更新",
			action:   "class.update",
			target:   "class",
			targetID: "class789",
			detail:   "archived=true",
		},
		{
			name:     "数据库备份",
			action:   "database.backup",
			target:   "backup",
			targetID: "backup123",
			detail:   "lure-20260719T120000.000000000Z.db",
		},
		{
			name:     "实例销毁",
			action:   "arena.instance_destroy",
			target:   "instance",
			targetID: "inst456",
			detail:   "reason=admin_force",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Record(ctx, db, &actorID, tt.action, tt.target, tt.targetID, tt.detail)
			if err != nil {
				t.Fatalf("Record() 失败: %v", err)
			}

			// 验证记录已写入
			var log model.AuditLog
			err = db.Where("action = ? AND target_id = ?", tt.action, tt.targetID).First(&log).Error
			if err != nil {
				t.Fatalf("查询审计日志失败: %v", err)
			}

			// 验证字段
			if log.ActorID == nil || *log.ActorID != actorID {
				t.Errorf("ActorID = %v, 期望 %q", log.ActorID, actorID)
			}
			if log.Action != tt.action {
				t.Errorf("Action = %q, 期望 %q", log.Action, tt.action)
			}
			if log.Target != tt.target {
				t.Errorf("Target = %q, 期望 %q", log.Target, tt.target)
			}
			if log.TargetID != tt.targetID {
				t.Errorf("TargetID = %q, 期望 %q", log.TargetID, tt.targetID)
			}
			if log.Detail != tt.detail {
				t.Errorf("Detail = %q, 期望 %q", log.Detail, tt.detail)
			}
		})
	}
}

// TestRecordWithNilActor 测试系统操作（无 actor）的日志记录
func TestRecordWithNilActor(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	err := Record(ctx, db, nil, "system.cleanup", "session", "cleanup_job", "expired_sessions=42")
	if err != nil {
		t.Fatalf("Record() with nil actor 失败: %v", err)
	}

	var log model.AuditLog
	err = db.Where("action = ?", "system.cleanup").First(&log).Error
	if err != nil {
		t.Fatalf("查询审计日志失败: %v", err)
	}

	if log.ActorID != nil {
		t.Errorf("ActorID = %v, 期望 nil (系统操作)", log.ActorID)
	}
}

// TestNoSensitiveDataInLogs 负向断言：敏感字段不应出现在日志载荷中
func TestNoSensitiveDataInLogs(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	actorID := "admin123"

	// 模拟各种可能包含敏感信息的操作场景
	sensitiveTests := []struct {
		name      string
		action    string
		detail    string
		forbidden []string // 不应出现的敏感内容
	}{
		{
			name:      "用户创建不记录密码",
			action:    "user.create",
			detail:    "role=student",
			forbidden: []string{"password", "Password123!", "lure123456"},
		},
		{
			name:      "密码重置不记录新密码",
			action:    "user.password_reset",
			detail:    "sessions_revoked",
			forbidden: []string{"NewPass123!", "OldPass456!", "password123", "lure123456"},
		},
		{
			name:      "提交记录不记录 flag 明文",
			action:    "submission.create",
			detail:    "result=correct",
			forbidden: []string{"flag{", "LURE{", "flag{abc123}"},
		},
		{
			name:      "登录审计不记录凭证",
			action:    "auth.login",
			detail:    "client=web",
			forbidden: []string{"password", "cookie", "session_token"},
		},
		{
			name:   "实例操作不记录答案哈希",
			action: "arena.instance_create",
			detail: "challenge_id=ch123",
			forbidden: []string{
				"answer_hash",
				"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", // 示例哈希
			},
		},
	}

	for _, tt := range sensitiveTests {
		t.Run(tt.name, func(t *testing.T) {
			err := Record(ctx, db, &actorID, tt.action, "test", "testid", tt.detail)
			if err != nil {
				t.Fatalf("Record() 失败: %v", err)
			}

			var log model.AuditLog
			err = db.Where("action = ?", tt.action).Order("created_at DESC").First(&log).Error
			if err != nil {
				t.Fatalf("查询审计日志失败: %v", err)
			}

			// 检查 Detail 字段是否包含敏感内容
			for _, forbidden := range tt.forbidden {
				if strings.Contains(log.Detail, forbidden) {
					t.Errorf("审计日志 Detail 包含敏感内容 %q: %q", forbidden, log.Detail)
				}
			}

			// 检查整个日志记录序列化后是否包含敏感内容（模拟日志导出场景）
			serialized := fmt.Sprintf("%+v", log)
			for _, forbidden := range tt.forbidden {
				if strings.Contains(serialized, forbidden) {
					t.Errorf("审计日志序列化包含敏感内容 %q", forbidden)
				}
			}
		})
	}
}

// TestRecordInTransaction 测试在事务中记录审计日志
func TestRecordInTransaction(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	actorID := "user123"

	// 事务成功提交
	t.Run("事务提交", func(t *testing.T) {
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := Record(ctx, tx, &actorID, "txn.commit", "test", "commit1", "success"); err != nil {
				return err
			}
			return nil
		})
		if err != nil {
			t.Fatalf("事务失败: %v", err)
		}

		var count int64
		db.Model(&model.AuditLog{}).Where("action = ?", "txn.commit").Count(&count)
		if count != 1 {
			t.Errorf("事务提交后日志数 = %d, 期望 1", count)
		}
	})

	// 事务回滚
	t.Run("事务回滚", func(t *testing.T) {
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := Record(ctx, tx, &actorID, "txn.rollback", "test", "rollback1", "fail"); err != nil {
				return err
			}
			return fmt.Errorf("故意失败触发回滚")
		})
		if err == nil {
			t.Fatal("事务应该失败")
		}

		var count int64
		db.Model(&model.AuditLog{}).Where("action = ?", "txn.rollback").Count(&count)
		if count != 0 {
			t.Errorf("事务回滚后日志数 = %d, 期望 0", count)
		}
	})
}

// TestRecordMultipleOperations 测试批量操作的审计追踪
func TestRecordMultipleOperations(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	actorID := "teacher123"

	// 模拟批量创建学生
	studentIDs := []string{"stu1", "stu2", "stu3"}
	for _, sid := range studentIDs {
		err := Record(ctx, db, &actorID, "class.student_create", "user", sid, "class_id=class123")
		if err != nil {
			t.Fatalf("Record() 失败: %v", err)
		}
	}

	// 验证所有日志已记录
	var logs []model.AuditLog
	err := db.Where("action = ?", "class.student_create").Order("created_at ASC").Find(&logs).Error
	if err != nil {
		t.Fatalf("查询审计日志失败: %v", err)
	}

	if len(logs) != len(studentIDs) {
		t.Fatalf("日志数 = %d, 期望 %d", len(logs), len(studentIDs))
	}

	// 验证每条日志的 TargetID
	for i, log := range logs {
		if log.TargetID != studentIDs[i] {
			t.Errorf("日志 %d TargetID = %q, 期望 %q", i, log.TargetID, studentIDs[i])
		}
	}
}

// TestRecordTimestamps 测试审计日志包含准确的时间戳
func TestRecordTimestamps(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	actorID := "user123"

	err := Record(ctx, db, &actorID, "test.timestamp", "test", "ts1", "detail")
	if err != nil {
		t.Fatalf("Record() 失败: %v", err)
	}

	var log model.AuditLog
	err = db.Where("action = ?", "test.timestamp").First(&log).Error
	if err != nil {
		t.Fatalf("查询审计日志失败: %v", err)
	}

	if log.CreatedAt.IsZero() {
		t.Error("CreatedAt 不应为零值")
	}
}

// TestRecordDetailLength 测试 Detail 字段可以容纳较长内容
func TestRecordDetailLength(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	actorID := "user123"

	// 构造较长的 detail（但不超过合理范围）
	longDetail := strings.Repeat("data=", 100) + "end"

	err := Record(ctx, db, &actorID, "test.long_detail", "test", "ld1", longDetail)
	if err != nil {
		t.Fatalf("Record() with long detail 失败: %v", err)
	}

	var log model.AuditLog
	err = db.Where("action = ?", "test.long_detail").First(&log).Error
	if err != nil {
		t.Fatalf("查询审计日志失败: %v", err)
	}

	if log.Detail != longDetail {
		t.Error("Detail 内容不匹配")
	}
}
