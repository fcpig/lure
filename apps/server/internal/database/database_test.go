package database

import (
	"fmt"
	"testing"

	"gorm.io/gorm"
	"lure.local/server/internal/config"
	"lure.local/server/internal/model"
)

func TestSQLiteMigrationCreatesPhaseOneSchema(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)", t.Name())
	store, err := Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if err := store.Migrate(); err != nil {
		t.Fatalf("migrate database: %v", err)
	}
	if err := store.Migrate(); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
	if err := store.RequireCurrentSchema(); err != nil {
		t.Fatalf("require current schema: %v", err)
	}
	if version, err := store.SchemaVersion(); err != nil || version != migrations[len(migrations)-1].version {
		t.Fatalf("schema version = %d, error = %v", version, err)
	}
	if got := store.SQL.Stats().MaxOpenConnections; got != sqliteMaxOpenConns {
		t.Fatalf("max open connections = %d, want %d", got, sqliteMaxOpenConns)
	}

	for _, entity := range model.Schema() {
		if !store.ORM.Migrator().HasTable(entity) {
			t.Fatalf("missing table for %T", entity)
		}
	}
	if store.ORM.Migrator().HasTable("learning_events") {
		t.Fatal("removed learning_events table still exists after migration")
	}
}

func TestRequireCurrentSchemaRejectsUninitializedDatabase(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	store, err := Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if err := store.RequireCurrentSchema(); err == nil {
		t.Fatal("expected uninitialized database to be rejected")
	}
}

func TestRemoveAccessLogReceiptChallengeRetiresTargetAndPreservesHistory(t *testing.T) {
	store := NewTestStore(t)
	teacher := MustCreateUser(t, store.ORM, "retired_challenge_teacher", model.RoleTeacher)
	student := MustCreateUser(t, store.ORM, "retired_challenge_student", model.RoleStudent)
	class := MustCreateClass(t, store.ORM, teacher.ID, "题目迁移班级", "")
	training := MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "题目迁移题单", nil, nil, model.TrainingPublished)

	retired := MustCreateChallenge(t, store.ORM, teacher.ID, "访问日志里的回执", "misc")
	if err := store.ORM.Model(&retired).Update("code", "017").Error; err != nil {
		t.Fatalf("set retired code: %v", err)
	}
	retiredRevision := MustCreateRevision(t, store.ORM, retired.ID, teacher.ID, "flag{retired}", model.ChallengeTypeURL)
	if err := store.ORM.Model(&retiredRevision).Update("title", "访问日志里的回执").Error; err != nil {
		t.Fatalf("name retired revision: %v", err)
	}
	retiredBinding := MustAddTrainingChallenge(t, store.ORM, training.ID, retiredRevision.ID, 100, 1)
	progress := model.StudentChallengeProgress{StudentID: student.ID, TrainingChallengeID: retiredBinding.ID, Status: model.ProgressPending}
	if err := store.ORM.Create(&progress).Error; err != nil {
		t.Fatalf("create retired progress: %v", err)
	}
	if err := store.ORM.Create(&model.Submission{ProgressID: progress.ID, Result: model.SubmissionWrong, AnswerHash: "wrong"}).Error; err != nil {
		t.Fatalf("create retired submission: %v", err)
	}

	if err := removeAccessLogReceiptChallenge(store.ORM); err != nil {
		t.Fatalf("remove retired challenge: %v", err)
	}

	for name, check := range map[string]struct {
		entity any
		id     string
	}{
		"challenge":          {entity: &model.Challenge{}, id: retired.ID},
		"training binding":   {entity: &model.TrainingChallenge{}, id: retiredBinding.ID},
		"student progress":   {entity: &model.StudentChallengeProgress{}, id: progress.ID},
		"student submission": {entity: &model.Submission{}, id: progress.ID},
	} {
		query := store.ORM.Model(check.entity)
		if name == "student submission" {
			query = query.Where("progress_id = ?", check.id)
		} else {
			query = query.Where("id = ?", check.id)
		}
		var count int64
		if err := query.Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("%s count after retirement = %d, error = %v", name, count, err)
		}
	}
	if err := store.ORM.First(&retired, "id = ?", retired.ID).Error; err != nil || retired.CurrentRevisionID != nil {
		t.Fatalf("retired challenge remains publicly current: %#v, error = %v", retired, err)
	}

	var remaining int64
	if err := store.ORM.Model(&model.Challenge{}).Where("system_owned = ?", true).Count(&remaining).Error; err != nil || remaining != int64(len(containerCatalogV3())+1) {
		t.Fatalf("unrelated built-in challenge count = %d, error = %v", remaining, err)
	}
}

func TestCatalogResetRetiresSystemEntriesAndPreservesHistory(t *testing.T) {
	store := NewTestStore(t)
	teacher := MustCreateUser(t, store.ORM, "catalog_reset_teacher", model.RoleTeacher)
	student := MustCreateUser(t, store.ORM, "catalog_reset_student", model.RoleStudent)
	class := MustCreateClass(t, store.ORM, teacher.ID, "题库清理班级", "")
	training := MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "题库清理题单", nil, nil, model.TrainingPublished)

	retired := model.Challenge{Code: "legacy", OwnerID: teacher.ID, SystemOwned: true, Visibility: model.ChallengeVisibilityPublic}
	if err := store.ORM.Create(&retired).Error; err != nil {
		t.Fatalf("create retired challenge: %v", err)
	}
	revision := MustCreateRevision(t, store.ORM, retired.ID, teacher.ID, "flag{retired}", model.ChallengeTypeStaticContainer)
	link := MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 100, 1)
	progress := model.StudentChallengeProgress{StudentID: student.ID, TrainingChallengeID: link.ID, Status: model.ProgressPending}
	if err := store.ORM.Create(&progress).Error; err != nil {
		t.Fatalf("create retired progress: %v", err)
	}
	if err := store.ORM.Create(&model.Submission{ProgressID: progress.ID, Result: model.SubmissionWrong, AnswerHash: "wrong"}).Error; err != nil {
		t.Fatalf("create retired submission: %v", err)
	}

	if err := removeAllChallengesExceptPythonProfile(store.ORM); err != nil {
		t.Fatalf("reset catalog: %v", err)
	}

	if err := store.ORM.First(&retired, "id = ?", retired.ID).Error; err != nil || retired.CurrentRevisionID != nil {
		t.Fatalf("retired challenge remains publicly current: %#v err=%v", retired, err)
	}
	for name, query := range map[string]*gorm.DB{
		"retired revision": store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", revision.ID),
		"training binding": store.ORM.Model(&model.TrainingChallenge{}).Where("id = ?", link.ID),
		"progress":         store.ORM.Model(&model.StudentChallengeProgress{}).Where("id = ?", progress.ID),
		"submission":       store.ORM.Model(&model.Submission{}).Where("progress_id = ?", progress.ID),
	} {
		var count int64
		if err := query.Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("%s after reset=%d err=%v", name, count, err)
		}
	}
	var activeSystemChallenges []model.Challenge
	if err := store.ORM.Where("system_owned = ? AND current_revision_id IS NOT NULL", true).Find(&activeSystemChallenges).Error; err != nil || len(activeSystemChallenges) != 1 || activeSystemChallenges[0].Code != "017" {
		t.Fatalf("active system challenges=%#v err=%v", activeSystemChallenges, err)
	}
}

func TestSealosChallengeMigrationPreservesExistingChallengeDomain(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)", t.Name())
	store, err := Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	owner := model.User{Username: "reset_teacher", Email: "reset_teacher@lure.local", PasswordHash: "test", Role: model.RoleTeacher}
	if err := store.ORM.Create(&owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	class := model.Class{Name: "保留班级", OwnerID: owner.ID}
	if err := store.ORM.Create(&class).Error; err != nil {
		t.Fatalf("create class: %v", err)
	}
	training := model.Training{ClassID: class.ID, Title: "保留训练", Status: model.TrainingDraft}
	if err := store.ORM.Create(&training).Error; err != nil {
		t.Fatalf("create training: %v", err)
	}
	challenge := model.Challenge{Code: "WEB-OLD", OwnerID: owner.ID}
	if err := store.ORM.Create(&challenge).Error; err != nil {
		t.Fatalf("create legacy challenge: %v", err)
	}
	revision := model.ChallengeRevision{ChallengeID: challenge.ID, Version: 1, Title: "旧题目", Description: "old", Category: "web", Type: model.ChallengeTypeStaticContainer, Difficulty: "easy", Status: model.RevisionPublished}
	if err := store.ORM.Create(&revision).Error; err != nil {
		t.Fatalf("create legacy revision: %v", err)
	}
	if err := store.ORM.Model(&challenge).Update("current_revision_id", revision.ID).Error; err != nil {
		t.Fatalf("set current revision: %v", err)
	}
	binding := model.TrainingChallenge{TrainingID: training.ID, ChallengeRevisionID: revision.ID, Position: 1}
	if err := store.ORM.Create(&binding).Error; err != nil {
		t.Fatalf("create legacy training binding: %v", err)
	}

	if err := installSealosChallengeSchema(store.ORM); err != nil {
		t.Fatalf("upgrade challenge domain: %v", err)
	}
	for name, entity := range map[string]any{
		"challenge": &challenge, "revision": &revision, "training binding": &binding,
	} {
		var count int64
		if err := store.ORM.Model(entity).Where("id = ?", entityID(entity)).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("%s count after upgrade = %d, error = %v", name, count, err)
		}
	}
	for name, entity := range map[string]any{"owner": &owner, "class": &class, "training": &training} {
		var count int64
		if err := store.ORM.Model(entity).Where("id = ?", entityID(entity)).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("%s was not preserved: count = %d, error = %v", name, count, err)
		}
	}
}

func entityID(entity any) string {
	switch value := entity.(type) {
	case *model.User:
		return value.ID
	case *model.Class:
		return value.ID
	case *model.Training:
		return value.ID
	case *model.Challenge:
		return value.ID
	case *model.ChallengeRevision:
		return value.ID
	case *model.TrainingChallenge:
		return value.ID
	default:
		return ""
	}
}

func TestSQLiteForeignKeysRejectOrphansAndCascadeOwnedRows(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	store, err := Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(); err != nil {
		t.Fatalf("migrate database: %v", err)
	}

	orphan := model.Session{UserID: "missing-user", TokenHash: "orphan-token"}
	if err := store.ORM.Create(&orphan).Error; err == nil {
		t.Fatal("session with missing user was accepted")
	}

	user := model.User{Username: "fk_user", Email: "fk_user@lure.local", PasswordHash: "test", Role: model.RoleStudent}
	if err := store.ORM.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	session := model.Session{UserID: user.ID, TokenHash: "valid-token"}
	if err := store.ORM.Create(&session).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := store.ORM.Delete(&user).Error; err != nil {
		t.Fatalf("delete user: %v", err)
	}
	var sessionCount int64
	if err := store.ORM.Model(&model.Session{}).Where("id = ?", session.ID).Count(&sessionCount).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	if sessionCount != 0 {
		t.Fatalf("session count after user delete = %d, want 0", sessionCount)
	}

	rows, err := store.SQL.Query("PRAGMA foreign_key_check")
	if err != nil {
		t.Fatalf("foreign_key_check: %v", err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("foreign_key_check reported an integrity violation")
	}
}

func TestForeignKeyMigrationUpgradesVersionFiveDatabase(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	store, err := Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	legacySchema := []string{
		`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at DATETIME NOT NULL)`,
		`CREATE TABLE users (
			id char(36) PRIMARY KEY, created_at datetime, updated_at datetime,
			username varchar(64) NOT NULL, email varchar(255) NOT NULL,
			password_hash varchar(255) NOT NULL, role varchar(24) NOT NULL,
			disabled numeric NOT NULL DEFAULT false
		)`,
		`CREATE TABLE sessions (
			id char(36) PRIMARY KEY, created_at datetime, updated_at datetime,
			user_id char(36) NOT NULL, token_hash varchar(64) NOT NULL, expires_at datetime NOT NULL
		)`,
		`INSERT INTO users(id, username, email, password_hash, role, disabled)
		 VALUES ('legacy-user', 'legacy_user', 'legacy@lure.local', 'test', 'student', false)`,
		`INSERT INTO sessions(id, user_id, token_hash, expires_at)
		 VALUES ('legacy-session', 'legacy-user', 'legacy-token', '2099-01-01T00:00:00Z')`,
	}
	for version := 1; version <= 5; version++ {
		legacySchema = append(legacySchema, fmt.Sprintf(
			"INSERT INTO schema_migrations(version, name, applied_at) VALUES (%d, 'legacy', CURRENT_TIMESTAMP)", version))
	}
	for _, statement := range legacySchema {
		if _, err := store.SQL.Exec(statement); err != nil {
			t.Fatalf("prepare version-five database: %v\n%s", err, statement)
		}
	}

	if err := store.Migrate(); err != nil {
		t.Fatalf("upgrade version-five database: %v", err)
	}
	if version, err := store.SchemaVersion(); err != nil || version != migrations[len(migrations)-1].version {
		t.Fatalf("schema version = %d, error = %v", version, err)
	}
	if err := store.ORM.Create(&model.Session{UserID: "missing-user", TokenHash: "post-upgrade-orphan"}).Error; err == nil {
		t.Fatal("upgraded sessions table accepted a missing user")
	}
}
