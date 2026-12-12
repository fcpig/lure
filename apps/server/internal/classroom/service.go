package classroom

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/model"
)

var (
	ErrInvalidInput = errors.New("invalid class input")
	ErrForbidden    = errors.New("class access forbidden")
	ErrNotFound     = errors.New("class not found")
	ErrConflict     = errors.New("class membership conflict")
	ErrArchived     = errors.New("class is archived")
)

type Service struct{ db *gorm.DB }

type Summary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	OwnerID     string `json:"ownerId"`
	Archived    bool   `json:"archived"`
	MemberCount int64  `json:"memberCount"`
}

type Member struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

type Analytics struct {
	ClassID             string              `json:"classId"`
	MemberCount         int                 `json:"memberCount"`
	TrainingCount       int                 `json:"trainingCount"`
	PublishedTrainings  int                 `json:"publishedTrainings"`
	ExpectedCompletions int                 `json:"expectedCompletions"`
	SolvedCount         int                 `json:"solvedCount"`
	WrongSubmissions    int                 `json:"wrongSubmissions"`
	CompletionRate      float64             `json:"completionRate"`
	AverageSolveMinutes float64             `json:"averageSolveMinutes"`
	Trainings           []TrainingAnalytics `json:"trainings"`
	Students            []StudentAnalytics  `json:"students"`
}

type TrainingAnalytics struct {
	ID                  string  `json:"id"`
	Title               string  `json:"title"`
	Status              string  `json:"status"`
	ChallengeCount      int     `json:"challengeCount"`
	ExpectedCompletions int     `json:"expectedCompletions"`
	SolvedCount         int     `json:"solvedCount"`
	WrongSubmissions    int     `json:"wrongSubmissions"`
	CompletionRate      float64 `json:"completionRate"`
}

type StudentAnalytics struct {
	ID               string `json:"id"`
	Username         string `json:"username"`
	SolvedCount      int    `json:"solvedCount"`
	WrongSubmissions int    `json:"wrongSubmissions"`
}

type CategoryAnalytics struct {
	Category       string  `json:"category"`
	AttemptedCount int     `json:"attemptedCount"`
	SolvedCount    int     `json:"solvedCount"`
	CompletionRate float64 `json:"completionRate"`
}

type DailySolveAnalytics struct {
	Date        string `json:"date"`
	SolvedCount int    `json:"solvedCount"`
}

type CompletedChallenge struct {
	Title           string    `json:"title"`
	Category        string    `json:"category"`
	SolvedAt        time.Time `json:"solvedAt"`
	SubmissionCount int       `json:"submissionCount"`
}

type SmartStudentAnalytics struct {
	ID                  string               `json:"id"`
	Username            string               `json:"username"`
	SolvedCount         int                  `json:"solvedCount"`
	WrongSubmissions    int                  `json:"wrongSubmissions"`
	CompletedChallenges []CompletedChallenge `json:"completedChallenges"`
}

type SmartAnalytics struct {
	ClassID             string                  `json:"classId"`
	MemberCount         int                     `json:"memberCount"`
	SolvedCount         int                     `json:"solvedCount"`
	WrongSubmissions    int                     `json:"wrongSubmissions"`
	CompletionRate      float64                 `json:"completionRate"`
	AverageSolveMinutes float64                 `json:"averageSolveMinutes"`
	Categories          []CategoryAnalytics     `json:"categories"`
	DailySolves         []DailySolveAnalytics   `json:"dailySolves"`
	Students            []SmartStudentAnalytics `json:"students"`
}

func NewService(db *gorm.DB) *Service { return &Service{db: db} }

func (service *Service) List(ctx context.Context, actor model.User) ([]Summary, error) {
	type summaryRow struct {
		model.Class
		MemberCount int64 `gorm:"column:member_count"`
	}
	query := service.db.WithContext(ctx).Model(&model.Class{}).
		Select("classes.*, (SELECT COUNT(*) FROM class_memberships WHERE class_memberships.class_id = classes.id) AS member_count")
	switch actor.Role {
	case model.RoleTeacher:
		query = query.Where("owner_id = ?", actor.ID)
	case model.RoleStudent:
		query = query.Joins("JOIN class_memberships ON class_memberships.class_id = classes.id").Where("class_memberships.user_id = ? AND classes.archived = ?", actor.ID, false)
	default:
		return nil, ErrForbidden
	}
	var classes []summaryRow
	if err := query.Order("classes.created_at DESC").Scan(&classes).Error; err != nil {
		return nil, err
	}
	result := make([]Summary, 0, len(classes))
	for _, class := range classes {
		result = append(result, Summary{ID: class.ID, Name: class.Name, Description: class.Description, OwnerID: class.OwnerID, Archived: class.Archived, MemberCount: class.MemberCount})
	}
	return result, nil
}

func (service *Service) Students(ctx context.Context, actor model.User) ([]Member, error) {
	if actor.Role != model.RoleTeacher {
		return nil, ErrForbidden
	}
	var result []Member
	err := service.db.WithContext(ctx).Model(&model.User{}).
		Select("id, username, email").Where("role = ? AND disabled = ?", model.RoleStudent, false).
		Order("username").Scan(&result).Error
	return result, err
}

func (service *Service) Create(ctx context.Context, actor model.User, name, description string) (Summary, error) {
	return service.CreateWithStudents(ctx, actor, name, description, nil)
}

func (service *Service) CreateWithStudents(ctx context.Context, actor model.User, name, description string, studentIDs []string) (Summary, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if actor.Role != model.RoleTeacher || len(name) < 2 || len(name) > 120 || len(description) > 1000 || len(studentIDs) > 55 {
		return Summary{}, ErrInvalidInput
	}
	studentIDs = uniqueStrings(studentIDs)
	class := model.Class{Name: name, Description: description, OwnerID: actor.ID}
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&class).Error; err != nil {
			return err
		}
		if len(studentIDs) > 0 {
			var students []model.User
			if err := tx.Where("id IN ? AND role = ? AND disabled = ?", studentIDs, model.RoleStudent, false).Find(&students).Error; err != nil {
				return err
			}
			if len(students) != len(studentIDs) {
				return ErrInvalidInput
			}
			var assignedCount int64
			if err := tx.Model(&model.ClassMembership{}).Where("user_id IN ?", studentIDs).Count(&assignedCount).Error; err != nil {
				return err
			}
			if assignedCount > 0 {
				return ErrConflict
			}
			for _, student := range students {
				membership := model.ClassMembership{ClassID: class.ID, UserID: student.ID, Role: model.RoleStudent}
				if err := tx.Create(&membership).Error; err != nil {
					return err
				}
			}
		}
		return audit.Record(ctx, tx, &actor.ID, "class.create", "class", class.ID, class.Name)
	})
	return Summary{ID: class.ID, Name: class.Name, Description: class.Description, OwnerID: class.OwnerID, MemberCount: int64(len(studentIDs))}, err
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func (service *Service) Update(ctx context.Context, actor model.User, classID, name, description string, archived *bool) error {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if actor.Role != model.RoleTeacher || len(name) < 2 || len(name) > 120 || len(description) > 1000 {
		return ErrInvalidInput
	}
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		class, err := authorizedClass(tx, actor, classID)
		if err != nil {
			return err
		}
		if class.Archived {
			return ErrArchived
		}
		updates := map[string]any{"name": name, "description": description}
		if archived != nil {
			updates["archived"] = *archived
		}
		if err := tx.Model(&class).Updates(updates).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "class.update", "class", class.ID, class.Name)
	})
}

func (service *Service) Members(ctx context.Context, actor model.User, classID string) ([]Member, error) {
	if _, err := authorizedClass(service.db.WithContext(ctx), actor, classID); err != nil {
		return nil, err
	}
	var result []Member
	err := service.db.WithContext(ctx).Model(&model.User{}).
		Select("users.id, users.username, users.email").
		Joins("JOIN class_memberships ON class_memberships.user_id = users.id").
		Where("class_memberships.class_id = ?", classID).Order("users.username").Scan(&result).Error
	return result, err
}

func (service *Service) Analytics(ctx context.Context, actor model.User, classID string) (Analytics, error) {
	if _, err := authorizedClass(service.db.WithContext(ctx), actor, classID); err != nil {
		return Analytics{}, err
	}
	result := Analytics{ClassID: classID, Trainings: []TrainingAnalytics{}, Students: []StudentAnalytics{}}
	var members []model.User
	if err := service.db.WithContext(ctx).Model(&model.User{}).
		Joins("JOIN class_memberships ON class_memberships.user_id = users.id").
		Where("class_memberships.class_id = ?", classID).Order("users.username").Find(&members).Error; err != nil {
		return Analytics{}, err
	}
	result.MemberCount = len(members)
	studentIndex := make(map[string]int, len(members))
	for _, member := range members {
		studentIndex[member.ID] = len(result.Students)
		result.Students = append(result.Students, StudentAnalytics{ID: member.ID, Username: member.Username})
	}
	var trainings []model.Training
	if err := service.db.WithContext(ctx).Where("class_id = ?", classID).Order("created_at DESC").Find(&trainings).Error; err != nil {
		return Analytics{}, err
	}
	result.TrainingCount = len(trainings)
	trainingIndex := make(map[string]int, len(trainings))
	trainingIDs := make([]string, 0, len(trainings))
	for _, item := range trainings {
		if item.Status == model.TrainingPublished {
			result.PublishedTrainings++
		}
		trainingIndex[item.ID] = len(result.Trainings)
		trainingIDs = append(trainingIDs, item.ID)
		result.Trainings = append(result.Trainings, TrainingAnalytics{ID: item.ID, Title: item.Title, Status: item.Status})
	}
	if len(trainingIDs) == 0 {
		return result, nil
	}
	var links []model.TrainingChallenge
	if err := service.db.WithContext(ctx).Where("training_id IN ?", trainingIDs).Find(&links).Error; err != nil {
		return Analytics{}, err
	}
	linkTraining := make(map[string]string, len(links))
	linkIDs := make([]string, 0, len(links))
	for _, link := range links {
		linkTraining[link.ID] = link.TrainingID
		linkIDs = append(linkIDs, link.ID)
		index := trainingIndex[link.TrainingID]
		result.Trainings[index].ChallengeCount++
	}
	for index := range result.Trainings {
		expected := result.Trainings[index].ChallengeCount * result.MemberCount
		result.Trainings[index].ExpectedCompletions = expected
		result.ExpectedCompletions += expected
	}
	if len(linkIDs) == 0 {
		return result, nil
	}
	var progresses []model.StudentChallengeProgress
	if err := service.db.WithContext(ctx).Where("training_challenge_id IN ?", linkIDs).Find(&progresses).Error; err != nil {
		return Analytics{}, err
	}
	progressStudent := make(map[string]string, len(progresses))
	progressTraining := make(map[string]string, len(progresses))
	progressIDs := make([]string, 0, len(progresses))
	var totalSolveMinutes float64
	var timedSolves int
	for _, progress := range progresses {
		if _, ok := studentIndex[progress.StudentID]; !ok {
			continue
		}
		trainingID, ok := linkTraining[progress.TrainingChallengeID]
		if !ok {
			continue
		}
		progressIDs = append(progressIDs, progress.ID)
		progressStudent[progress.ID], progressTraining[progress.ID] = progress.StudentID, trainingID
		if progress.SolvedAt == nil {
			continue
		}
		result.SolvedCount++
		result.Trainings[trainingIndex[trainingID]].SolvedCount++
		student := &result.Students[studentIndex[progress.StudentID]]
		student.SolvedCount++
		if progress.SolvedAt.After(progress.CreatedAt) {
			totalSolveMinutes += progress.SolvedAt.Sub(progress.CreatedAt).Minutes()
			timedSolves++
		}
	}
	if len(progressIDs) > 0 {
		type submissionRow struct {
			ProgressID string
			Result     string
		}
		var submissions []submissionRow
		if err := service.db.WithContext(ctx).Model(&model.Submission{}).
			Select("progress_id, result").Where("progress_id IN ? AND result = ?", progressIDs, model.SubmissionWrong).
			Scan(&submissions).Error; err != nil {
			return Analytics{}, err
		}
		for _, submission := range submissions {
			studentID, studentOK := progressStudent[submission.ProgressID]
			trainingID, trainingOK := progressTraining[submission.ProgressID]
			if !studentOK || !trainingOK {
				continue
			}
			result.WrongSubmissions++
			result.Trainings[trainingIndex[trainingID]].WrongSubmissions++
			result.Students[studentIndex[studentID]].WrongSubmissions++
		}
	}
	if result.ExpectedCompletions > 0 {
		result.CompletionRate = float64(result.SolvedCount) / float64(result.ExpectedCompletions)
	}
	if timedSolves > 0 {
		result.AverageSolveMinutes = totalSolveMinutes / float64(timedSolves)
	}
	for index := range result.Trainings {
		item := &result.Trainings[index]
		if item.ExpectedCompletions > 0 {
			item.CompletionRate = float64(item.SolvedCount) / float64(item.ExpectedCompletions)
		}
	}
	sort.SliceStable(result.Students, func(i, j int) bool {
		if result.Students[i].SolvedCount == result.Students[j].SolvedCount {
			return result.Students[i].Username < result.Students[j].Username
		}
		return result.Students[i].SolvedCount > result.Students[j].SolvedCount
	})
	return result, nil
}

// SmartAnalytics reuses deterministic judging records to produce the small,
// chart-ready dataset used by the teacher dashboard. It does not inspect AI
// conversations or collect any extra student activity stream.
func (service *Service) SmartAnalytics(ctx context.Context, actor model.User, classID string) (SmartAnalytics, error) {
	base, err := service.Analytics(ctx, actor, classID)
	if err != nil {
		return SmartAnalytics{}, err
	}
	result := SmartAnalytics{
		ClassID: classID, MemberCount: base.MemberCount, SolvedCount: base.SolvedCount, WrongSubmissions: base.WrongSubmissions,
		CompletionRate: base.CompletionRate, AverageSolveMinutes: base.AverageSolveMinutes,
		Categories:  []CategoryAnalytics{},
		DailySolves: []DailySolveAnalytics{}, Students: []SmartStudentAnalytics{},
	}
	studentIndex := make(map[string]int, len(base.Students))
	for _, student := range base.Students {
		studentIndex[student.ID] = len(result.Students)
		result.Students = append(result.Students, SmartStudentAnalytics{
			ID: student.ID, Username: student.Username, SolvedCount: student.SolvedCount,
			WrongSubmissions: student.WrongSubmissions,
			CompletedChallenges: []CompletedChallenge{},
		})
	}

	type progressRow struct {
		StudentID       string
		Status          string
		Title           string
		Category        string
		SolvedAt        *time.Time
		SubmissionCount int
	}
	var rows []progressRow
	err = service.db.WithContext(ctx).Table("student_challenge_progresses AS progress").
		Select("progress.student_id, progress.status, revisions.title, revisions.category, progress.solved_at, COUNT(submissions.id) AS submission_count").
		Joins("JOIN training_challenges AS links ON links.id = progress.training_challenge_id").
		Joins("JOIN trainings ON trainings.id = links.training_id").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Joins("LEFT JOIN submissions ON submissions.progress_id = progress.id").
		Where("trainings.class_id = ?", classID).Group("progress.id").Order("progress.solved_at DESC").Scan(&rows).Error
	if err != nil {
		return SmartAnalytics{}, err
	}

	type categoryLink struct{ Category string }
	var links []categoryLink
	if err := service.db.WithContext(ctx).Table("training_challenges AS links").
		Select("revisions.category").
		Joins("JOIN trainings ON trainings.id = links.training_id").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Where("trainings.class_id = ?", classID).Scan(&links).Error; err != nil {
		return SmartAnalytics{}, err
	}
	categoryExpected := map[string]int{}
	categoryStats := map[string]*CategoryAnalytics{}
	for _, link := range links {
		categoryExpected[link.Category] += base.MemberCount
		if categoryStats[link.Category] == nil {
			categoryStats[link.Category] = &CategoryAnalytics{Category: link.Category}
		}
	}

	zone := time.FixedZone("CST", 8*60*60)
	now := time.Now().In(zone)
	dailyIndex := map[string]int{}
	for day := 13; day >= 0; day-- {
		date := now.AddDate(0, 0, -day).Format("2006-01-02")
		dailyIndex[date] = len(result.DailySolves)
		result.DailySolves = append(result.DailySolves, DailySolveAnalytics{Date: date})
	}
	for _, row := range rows {
		if _, current := studentIndex[row.StudentID]; !current {
			continue
		}
		stat := categoryStats[row.Category]
		if stat == nil {
			stat = &CategoryAnalytics{Category: row.Category}
			categoryStats[row.Category] = stat
		}
		stat.AttemptedCount++
		if row.Status != model.ProgressSolved || row.SolvedAt == nil {
			continue
		}
		stat.SolvedCount++
		if index, ok := studentIndex[row.StudentID]; ok {
			result.Students[index].CompletedChallenges = append(result.Students[index].CompletedChallenges,
				CompletedChallenge{Title: row.Title, Category: row.Category, SolvedAt: *row.SolvedAt, SubmissionCount: row.SubmissionCount})
		}
		if index, ok := dailyIndex[row.SolvedAt.In(zone).Format("2006-01-02")]; ok {
			result.DailySolves[index].SolvedCount++
		}
	}
	categoryNames := make([]string, 0, len(categoryStats))
	for name := range categoryStats {
		categoryNames = append(categoryNames, name)
	}
	sort.Strings(categoryNames)
	for _, name := range categoryNames {
		stat := categoryStats[name]
		if expected := categoryExpected[name]; expected > 0 {
			stat.CompletionRate = float64(stat.SolvedCount) / float64(expected)
		}
		result.Categories = append(result.Categories, *stat)
	}
	return result, nil
}

func (service *Service) AddExisting(ctx context.Context, actor model.User, classID, login string) error {
	login = strings.ToLower(strings.TrimSpace(login))
	if login == "" {
		return ErrInvalidInput
	}
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := writableAuthorizedClass(tx, actor, classID); err != nil {
			return err
		}
		var user model.User
		if err := tx.Where("username = ? OR email = ?", login, login).First(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if user.Role != model.RoleStudent || user.Disabled {
			return ErrInvalidInput
		}
		membership := model.ClassMembership{ClassID: classID, UserID: user.ID, Role: model.RoleStudent}
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&membership)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrConflict
		}
		return audit.Record(ctx, tx, &actor.ID, "class.member_add", "user", user.ID, "class_id="+classID)
	})
}

func (service *Service) RemoveMember(ctx context.Context, actor model.User, classID, userID string) error {
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := writableAuthorizedClass(tx, actor, classID); err != nil {
			return err
		}
		// Memberships are join records. Hard deletion allows a teacher to remove and
		// later re-add the same student; the audit log keeps the history we need.
		result := tx.Where("class_id = ? AND user_id = ?", classID, userID).Delete(&model.ClassMembership{})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return ErrNotFound
		}
		return audit.Record(ctx, tx, &actor.ID, "class.member_remove", "user", userID, "class_id="+classID)
	})
}

func authorizedClass(db *gorm.DB, actor model.User, classID string) (model.Class, error) {
	var class model.Class
	if err := db.Clauses(clause.Locking{Strength: "UPDATE"}).First(&class, "id = ?", classID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Class{}, ErrNotFound
		}
		return model.Class{}, err
	}
	if actor.Role != model.RoleTeacher || class.OwnerID != actor.ID {
		return model.Class{}, ErrForbidden
	}
	return class, nil
}

func writableAuthorizedClass(db *gorm.DB, actor model.User, classID string) (model.Class, error) {
	class, err := authorizedClass(db, actor, classID)
	if err != nil {
		return model.Class{}, err
	}
	if class.Archived {
		return model.Class{}, ErrArchived
	}
	return class, nil
}
