package classroom

import (
	"context"
	"fmt"
	"testing"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/model"
)

func newTestService(t *testing.T) (*Service, *gorm.DB, model.User) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开测试数据库失败: %v", err)
	}

	// 迁移所有相关表
	if err := db.AutoMigrate(
		&model.User{}, &model.Class{}, &model.ClassMembership{},
		&model.AuditLog{}, &model.Training{}, &model.Challenge{},
		&model.TrainingChallenge{}, &model.StudentChallengeProgress{},
		&model.Submission{}, &model.ChallengeRevision{},
	); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	// 创建测试教师
	hash, err := auth.HashPassword("Test123!Password")
	if err != nil {
		t.Fatalf("哈希密码失败: %v", err)
	}
	teacher := model.User{
		Username:     "teacher_test",
		Email:        "teacher@test.local",
		PasswordHash: hash,
		Role:         model.RoleTeacher,
	}
	if err := db.Create(&teacher).Error; err != nil {
		t.Fatalf("创建测试教师失败: %v", err)
	}

	return NewService(db), db, teacher
}

// TestAddExistingIdempotent 测试成员添加的幂等性：重复添加同一用户
func TestAddExistingIdempotent(t *testing.T) {
	service, db, teacher := newTestService(t)
	ctx := context.Background()

	// 创建班级
	summary, err := service.Create(ctx, teacher, "测试班级", "幂等性测试")
	if err != nil {
		t.Fatalf("创建班级失败: %v", err)
	}

	// 创建学生
	hash, _ := auth.HashPassword("test123")
	student := model.User{
		Username:     "student1",
		Email:        "student1@test.local",
		PasswordHash: hash,
		Role:         model.RoleStudent,
	}
	if err := db.Create(&student).Error; err != nil {
		t.Fatalf("创建学生失败: %v", err)
	}

	// 第一次添加
	err = service.AddExisting(ctx, teacher, summary.ID, student.Username)
	if err != nil {
		t.Fatalf("第一次添加失败: %v", err)
	}

	// 第二次添加同一用户（按设计应返回 ErrConflict）
	err = service.AddExisting(ctx, teacher, summary.ID, student.Username)
	if err != ErrConflict {
		t.Errorf("第二次添加 error = %v, 期望 ErrConflict", err)
	}

	// 验证成员只有一个
	var count int64
	db.Model(&model.ClassMembership{}).Where("class_id = ? AND user_id = ?", summary.ID, student.ID).Count(&count)
	if count != 1 {
		t.Errorf("成员数 = %d, 期望 1", count)
	}
}

// TestRemoveMemberIdempotent 测试成员移除的幂等性：重复移除同一用户
func TestRemoveMemberIdempotent(t *testing.T) {
	service, db, teacher := newTestService(t)
	ctx := context.Background()

	// 创建班级
	summary, err := service.Create(ctx, teacher, "测试班级", "移除幂等性")
	if err != nil {
		t.Fatalf("创建班级失败: %v", err)
	}

	// 创建并添加学生
	hash, _ := auth.HashPassword("Test123!Password")
	student := model.User{
		Username:     "student2",
		Email:        "student2@test.local",
		PasswordHash: hash,
		Role:         model.RoleStudent,
	}
	if err := db.Create(&student).Error; err != nil {
		t.Fatalf("创建学生失败: %v", err)
	}
	if err := service.AddExisting(ctx, teacher, summary.ID, student.Username); err != nil {
		t.Fatalf("添加学生失败: %v", err)
	}

	// 第一次移除
	err = service.RemoveMember(ctx, teacher, summary.ID, student.ID)
	if err != nil {
		t.Fatalf("第一次移除失败: %v", err)
	}

	// 第二次移除同一用户（按设计应返回 ErrNotFound）
	err = service.RemoveMember(ctx, teacher, summary.ID, student.ID)
	if err != ErrNotFound {
		t.Errorf("第二次移除 error = %v, 期望 ErrNotFound", err)
	}
}

// TestArchivedClassRejectsWrites 测试归档班级拒绝写操作
func TestArchivedClassRejectsWrites(t *testing.T) {
	service, db, teacher := newTestService(t)
	ctx := context.Background()

	// 创建并归档班级
	summary, err := service.Create(ctx, teacher, "测试班级", "归档测试")
	if err != nil {
		t.Fatalf("创建班级失败: %v", err)
	}

	archived := true
	err = service.Update(ctx, teacher, summary.ID, "归档的班级", "已归档", &archived)
	if err != nil {
		t.Fatalf("归档班级失败: %v", err)
	}

	// 创建学生
	hash, _ := auth.HashPassword("test123")
	student := model.User{
		Username:     "student3",
		Email:        "student3@test.local",
		PasswordHash: hash,
		Role:         model.RoleStudent,
	}
	if err := db.Create(&student).Error; err != nil {
		t.Fatalf("创建学生失败: %v", err)
	}

	err = service.AddExisting(ctx, teacher, summary.ID, student.Username)
	if err != ErrArchived {
		t.Errorf("向归档班级添加成员 error = %v, 期望 ErrArchived", err)
	}
}

func TestArchivedClassIsHiddenFromStudents(t *testing.T) {
	service, db, teacher := newTestService(t)
	ctx := context.Background()

	summary, err := service.Create(ctx, teacher, "历史班级", "归档后不再向学生展示")
	if err != nil {
		t.Fatalf("创建班级失败: %v", err)
	}
	hash, _ := auth.HashPassword("test123")
	student := model.User{Username: "student_archive", Email: "student_archive@test.local", PasswordHash: hash, Role: model.RoleStudent}
	if err := db.Create(&student).Error; err != nil {
		t.Fatalf("创建学生失败: %v", err)
	}
	if err := service.AddExisting(ctx, teacher, summary.ID, student.Username); err != nil {
		t.Fatalf("添加学生失败: %v", err)
	}

	archived := true
	if err := service.Update(ctx, teacher, summary.ID, summary.Name, summary.Description, &archived); err != nil {
		t.Fatalf("归档班级失败: %v", err)
	}
	items, err := service.List(ctx, student)
	if err != nil {
		t.Fatalf("读取学生班级失败: %v", err)
	}
	if len(items) != 0 {
		t.Errorf("归档班级仍向学生展示: %#v", items)
	}
}

// TestNonOwnerTeacherForbidden 测试非本班教师操作返回权限错误
func TestNonOwnerTeacherForbidden(t *testing.T) {
	service, db, teacher := newTestService(t)
	ctx := context.Background()

	// 创建班级
	summary, err := service.Create(ctx, teacher, "测试班级", "权限测试")
	if err != nil {
		t.Fatalf("创建班级失败: %v", err)
	}

	// 创建另一个教师
	hash, _ := auth.HashPassword("test123")
	otherTeacher := model.User{
		Username:     "other_teacher",
		Email:        "other@test.local",
		PasswordHash: hash,
		Role:         model.RoleTeacher,
	}
	if err := db.Create(&otherTeacher).Error; err != nil {
		t.Fatalf("创建其他教师失败: %v", err)
	}

	// 其他教师尝试更新班级
	err = service.Update(ctx, otherTeacher, summary.ID, "篡改名称", "非法操作", nil)
	if err != ErrForbidden {
		t.Errorf("非本班教师更新 error = %v, 期望 ErrForbidden", err)
	}

	// 其他教师尝试查看成员
	_, err = service.Members(ctx, otherTeacher, summary.ID)
	if err != ErrForbidden {
		t.Errorf("非本班教师查看成员 error = %v, 期望 ErrForbidden", err)
	}

	// 创建学生
	student := model.User{
		Username:     "student4",
		Email:        "student4@test.local",
		PasswordHash: hash,
		Role:         model.RoleStudent,
	}
	if err := db.Create(&student).Error; err != nil {
		t.Fatalf("创建学生失败: %v", err)
	}

	// 其他教师尝试添加成员
	err = service.AddExisting(ctx, otherTeacher, summary.ID, student.Username)
	if err != ErrForbidden {
		t.Errorf("非本班教师添加成员 error = %v, 期望 ErrForbidden", err)
	}

	// 其他教师尝试移除成员
	err = service.RemoveMember(ctx, otherTeacher, summary.ID, student.ID)
	if err != ErrForbidden {
		t.Errorf("非本班教师移除成员 error = %v, 期望 ErrForbidden", err)
	}
}

// TestStudentCanOnlyListOwnClasses 测试学生只能列出自己所在的班级
func TestStudentCanOnlyListOwnClasses(t *testing.T) {
	service, db, teacher := newTestService(t)
	ctx := context.Background()

	// 创建两个班级
	class1, _ := service.Create(ctx, teacher, "班级1", "描述1")
	class2, _ := service.Create(ctx, teacher, "班级2", "描述2")

	// 创建学生并加入班级1
	hash, _ := auth.HashPassword("test123")
	student := model.User{
		Username:     "student5",
		Email:        "student5@test.local",
		PasswordHash: hash,
		Role:         model.RoleStudent,
	}
	if err := db.Create(&student).Error; err != nil {
		t.Fatalf("创建学生失败: %v", err)
	}
	service.AddExisting(ctx, teacher, class1.ID, student.Username)

	// 学生列出班级
	classes, err := service.List(ctx, student)
	if err != nil {
		t.Fatalf("学生列出班级失败: %v", err)
	}

	// 应只包含班级1
	if len(classes) != 1 {
		t.Errorf("学生班级数 = %d, 期望 1", len(classes))
	}
	if len(classes) > 0 && classes[0].ID != class1.ID {
		t.Errorf("学生班级 ID = %q, 期望 %q", classes[0].ID, class1.ID)
	}

	// 学生不应看到班级2
	for _, class := range classes {
		if class.ID == class2.ID {
			t.Error("学生不应看到未加入的班级")
		}
	}
}

func TestStudentCanOnlyJoinOneClass(t *testing.T) {
	service, db, teacher := newTestService(t)
	ctx := context.Background()
	first, err := service.Create(ctx, teacher, "第一班", "单班约束")
	if err != nil {
		t.Fatalf("create first class: %v", err)
	}
	second, err := service.Create(ctx, teacher, "第二班", "单班约束")
	if err != nil {
		t.Fatalf("create second class: %v", err)
	}
	student := model.User{Username: "one_class_student", Email: "one@class.test", PasswordHash: "x", Role: model.RoleStudent}
	if err := db.Create(&student).Error; err != nil {
		t.Fatalf("create student: %v", err)
	}
	if err := service.AddExisting(ctx, teacher, first.ID, student.Username); err != nil {
		t.Fatalf("add first membership: %v", err)
	}
	if err := service.AddExisting(ctx, teacher, second.ID, student.Username); err != ErrConflict {
		t.Fatalf("add second membership error = %v, want ErrConflict", err)
	}
	duplicate := model.ClassMembership{ClassID: second.ID, UserID: student.ID, Role: model.RoleStudent}
	if err := db.Create(&duplicate).Error; err == nil {
		t.Fatal("database allowed a student to join a second class")
	}
}

// TestAnalyticsCalculation 测试统计数据计算的正确性
func TestAnalyticsCalculation(t *testing.T) {
	service, db, teacher := newTestService(t)
	ctx := context.Background()

	// 创建班级
	summary, _ := service.Create(ctx, teacher, "测试班级", "统计测试")

	// 创建并添加学生
	hash, _ := auth.HashPassword("test123")
	students := []model.User{
		{Username: "stu1", Email: "stu1@test.local", PasswordHash: hash, Role: model.RoleStudent},
		{Username: "stu2", Email: "stu2@test.local", PasswordHash: hash, Role: model.RoleStudent},
	}
	for _, student := range students {
		db.Create(&student)
		service.AddExisting(ctx, teacher, summary.ID, student.Username)
	}

	// 创建题目
	challenge := model.Challenge{
		OwnerID: teacher.ID,
	}
	db.Create(&challenge)

	// 创建题目版本
	revision := model.ChallengeRevision{
		ChallengeID: challenge.ID,
		Version:     1,
		Title:       "测试题",
		Description: "描述",
		Category:    "web",
		Type:        model.ChallengeTypeStaticContainer,
		Difficulty:  "easy",
		Status:      model.RevisionPublished,
		FlagHash:    "hash123",
	}
	db.Create(&revision)

	// 创建训练
	training := model.Training{
		ClassID: summary.ID,
		Title:   "测试训练",
		Status:  model.TrainingPublished,
	}
	db.Create(&training)

	// 关联题目
	link := model.TrainingChallenge{
		TrainingID:          training.ID,
		ChallengeRevisionID: revision.ID,
	}
	db.Create(&link)

	// 创建进度
	for _, student := range students {
		progress := model.StudentChallengeProgress{
			StudentID:           student.ID,
			TrainingChallengeID: link.ID,
			Status:              model.ProgressPending,
		}
		db.Create(&progress)
	}

	// 获取统计
	analytics, err := service.Analytics(ctx, teacher, summary.ID)
	if err != nil {
		t.Fatalf("Analytics() 失败: %v", err)
	}

	// 验证基本统计
	if analytics.MemberCount != 2 {
		t.Errorf("MemberCount = %d, 期望 2", analytics.MemberCount)
	}
	if analytics.TrainingCount != 1 {
		t.Errorf("TrainingCount = %d, 期望 1", analytics.TrainingCount)
	}
	if analytics.PublishedTrainings != 1 {
		t.Errorf("PublishedTrainings = %d, 期望 1", analytics.PublishedTrainings)
	}
	if analytics.ExpectedCompletions != 2 {
		t.Errorf("ExpectedCompletions = %d, 期望 2 (1题×2学生)", analytics.ExpectedCompletions)
	}
}

// TestMembershipSoftDelete 测试成员关系的软删除行为
func TestMembershipSoftDelete(t *testing.T) {
	service, db, teacher := newTestService(t)
	ctx := context.Background()

	summary, _ := service.Create(ctx, teacher, "测试班级", "软删除测试")

	hash, _ := auth.HashPassword("test123")
	student := model.User{
		Username:     "student_sd",
		Email:        "sd@test.local",
		PasswordHash: hash,
		Role:         model.RoleStudent,
	}
	db.Create(&student)
	service.AddExisting(ctx, teacher, summary.ID, student.Username)

	// 移除成员（硬删除）
	err := service.RemoveMember(ctx, teacher, summary.ID, student.ID)
	if err != nil {
		t.Fatalf("RemoveMember() 失败: %v", err)
	}

	// 验证记录已被硬删除（Unscoped 查询也找不到）
	var count int64
	db.Unscoped().Model(&model.ClassMembership{}).Where("class_id = ? AND user_id = ?", summary.ID, student.ID).Count(&count)
	if count != 0 {
		t.Errorf("硬删除后记录数 = %d, 期望 0", count)
	}

	// 可以重新添加
	err = service.AddExisting(ctx, teacher, summary.ID, student.Username)
	if err != nil {
		t.Errorf("重新添加失败: %v", err)
	}
}
