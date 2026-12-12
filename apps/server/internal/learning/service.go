package learning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/model"
)

var ErrForbidden = errors.New("learning overview forbidden")
var ErrInvalidGoal = errors.New("learning goal is invalid")

type Service struct {
	db  *gorm.DB
	now func() time.Time
}

func NewService(db *gorm.DB) *Service { return &Service{db: db, now: time.Now} }

type CategoryView struct {
	Category         string  `json:"category"`
	AttemptedCount   int     `json:"attemptedCount"`
	SolvedCount      int     `json:"solvedCount"`
	ClassAverageRate float64 `json:"classAverageRate"`
}

type RecentSolve struct {
	ProgressID string    `json:"progressId"`
	Title      string    `json:"title"`
	Category   string    `json:"category"`
	Difficulty string    `json:"difficulty"`
	SolvedAt   time.Time `json:"solvedAt"`
}

type ChallengeSuggestion struct {
	TrainingChallengeID string `json:"trainingChallengeId"`
	TrainingID          string `json:"trainingId"`
	Title               string `json:"title"`
	Category            string `json:"category"`
	Difficulty          string `json:"difficulty"`
}

// ProfileView contains only the compact conclusions used to explain a
// recommendation. Raw chat messages and submitted Flags never leave storage.
type ProfileView struct {
	Summary     string     `json:"summary"`
	FocusAreas  []string   `json:"focusAreas"`
	Goals       []string   `json:"goals"`
	Preferences []string   `json:"preferences"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
}

// KnowledgePointChallenge is a student-visible class task associated by the
// teacher with one leaf in the knowledge map.
type KnowledgePointChallenge struct {
	TrainingID          string `json:"trainingId"`
	TrainingChallengeID string `json:"trainingChallengeId"`
	Title               string `json:"title"`
	Difficulty          string `json:"difficulty"`
	Status              string `json:"status"`
}

type Overview struct {
	SolvedCount            int                   `json:"solvedCount"`
	AttemptedCount         int                   `json:"attemptedCount"`
	IndependentSolvedCount int                   `json:"independentSolvedCount"`
	Categories             []CategoryView        `json:"categories"`
	RecentSolves           []RecentSolve         `json:"recentSolves"`
	NextChallenges         []ChallengeSuggestion `json:"nextChallenges"`
	RecommendedChallenge   *ChallengeSuggestion  `json:"recommendedChallenge,omitempty"`
	RecommendationReason   string                `json:"recommendationReason,omitempty"`
	Profile                *ProfileView          `json:"profile,omitempty"`
	TodayPlan              *model.AIReport       `json:"todayPlan,omitempty"`
	CanGeneratePlan        bool                  `json:"canGeneratePlan"`
}

func profileView(profile model.StudentLearningProfile) ProfileView {
	view := ProfileView{Summary: profile.Summary, FocusAreas: []string{}, Goals: []string{}, Preferences: []string{}, UpdatedAt: profile.SourceUpdatedAt}
	_ = json.Unmarshal([]byte(profile.FocusAreasJSON), &view.FocusAreas)
	_ = json.Unmarshal([]byte(profile.GoalsJSON), &view.Goals)
	_ = json.Unmarshal([]byte(profile.PreferencesJSON), &view.Preferences)
	return view
}

// UpdateGoal records a student-controlled learning target. The maintained AI
// summary is refreshed asynchronously after this write; the target itself is
// returned immediately and can already influence deterministic recommendations.
func (service *Service) UpdateGoal(ctx context.Context, actor model.User, goal string) (ProfileView, error) {
	if actor.Role != model.RoleStudent {
		return ProfileView{}, ErrForbidden
	}
	goal = strings.TrimSpace(goal)
	if goal == "" || len([]rune(goal)) > 60 {
		return ProfileView{}, ErrInvalidGoal
	}
	goals, err := json.Marshal([]string{goal})
	if err != nil {
		return ProfileView{}, err
	}
	var profile model.StudentLearningProfile
	err = service.db.WithContext(ctx).First(&profile, "student_id = ?", actor.ID).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		profile = model.StudentLearningProfile{StudentID: actor.ID, GoalsJSON: string(goals), Version: 1}
		if err := service.db.WithContext(ctx).Create(&profile).Error; err != nil {
			return ProfileView{}, err
		}
	case err == nil:
		if err := service.db.WithContext(ctx).Model(&profile).Updates(map[string]any{
			"goals_json":        string(goals),
			"summary":           "",
			"focus_areas_json":  "[]",
			"preferences_json":  "[]",
			"version":           gorm.Expr("version + ?", 1),
			"last_attempted_at": nil,
		}).Error; err != nil {
			return ProfileView{}, err
		}
		if err := service.db.WithContext(ctx).First(&profile, "id = ?", profile.ID).Error; err != nil {
			return ProfileView{}, err
		}
	default:
		return ProfileView{}, err
	}
	return profileView(profile), nil
}

func (service *Service) KnowledgePointChallenges(ctx context.Context, actor model.User, knowledgePointID string) ([]KnowledgePointChallenge, error) {
	if actor.Role != model.RoleStudent {
		return nil, ErrForbidden
	}
	// IDs are whitelisted by the training service when they are stored. The
	// bound parameter keeps this lookup safe even for an unknown URL segment.
	needle := fmt.Sprintf("\"%s\"", knowledgePointID)
	items := []KnowledgePointChallenge{}
	now := service.now()
	err := service.db.WithContext(ctx).Table("training_challenges AS links").
		Select(`links.training_id, links.id AS training_challenge_id, revisions.title, revisions.difficulty,
			CASE WHEN progress.status = ? THEN ? ELSE ? END AS status`, model.ProgressSolved, model.ProgressSolved, model.ProgressPending).
		Joins("JOIN trainings ON trainings.id = links.training_id").
		Joins("JOIN classes ON classes.id = trainings.class_id AND classes.archived = ?", false).
		Joins("JOIN class_memberships AS memberships ON memberships.class_id = trainings.class_id AND memberships.user_id = ?", actor.ID).
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Joins("LEFT JOIN student_challenge_progresses AS progress ON progress.training_challenge_id = links.id AND progress.student_id = ?", actor.ID).
		Where("instr(links.knowledge_point_ids_json, ?) > 0", needle).
		Where("trainings.status = ? AND (trainings.open_at IS NULL OR trainings.open_at <= ?) AND (trainings.deadline IS NULL OR trainings.deadline > ?)", model.TrainingPublished, now, now).
		Order("trainings.created_at DESC, links.position ASC").Limit(30).Scan(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (service *Service) Overview(ctx context.Context, actor model.User) (Overview, error) {
	if actor.Role != model.RoleStudent {
		return Overview{}, ErrForbidden
	}
	result := Overview{
		Categories: []CategoryView{}, RecentSolves: []RecentSolve{}, NextChallenges: []ChallengeSuggestion{},
		CanGeneratePlan: false,
	}
	now := service.now()

	type categoryRow struct {
		Category  string
		Attempted int
		Solved    int
	}
	var categories []categoryRow
	err := service.db.WithContext(ctx).Table("student_challenge_progresses AS progress").
		Select(`revisions.category, COUNT(*) AS attempted,
			SUM(CASE WHEN progress.status = ? THEN 1 ELSE 0 END) AS solved`, model.ProgressSolved).
		Joins("JOIN training_challenges AS links ON links.id = progress.training_challenge_id").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Where("progress.student_id = ?", actor.ID).Group("revisions.category").Order("revisions.category").Scan(&categories).Error
	if err != nil {
		return Overview{}, err
	}

	type peerRow struct {
		Category string
		Solved   int
		Total    int
	}
	var peers []peerRow
	err = service.db.WithContext(ctx).Table("training_challenges AS links").
		Select(`revisions.category,
			COUNT(DISTINCT CASE WHEN progress.status = ? THEN progress.id END) AS solved,
			COUNT(DISTINCT links.id || ':' || memberships.user_id) AS total`, model.ProgressSolved).
		Joins("JOIN trainings ON trainings.id = links.training_id").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Joins("JOIN class_memberships AS memberships ON memberships.class_id = trainings.class_id").
		Joins("LEFT JOIN student_challenge_progresses AS progress ON progress.training_challenge_id = links.id AND progress.student_id = memberships.user_id").
		Where("trainings.class_id IN (?)", service.db.Model(&model.ClassMembership{}).Select("class_id").Where("user_id = ?", actor.ID)).
		Where("trainings.status = ?", model.TrainingPublished).
		Where("trainings.open_at IS NULL OR trainings.open_at <= ?", now).
		Where("trainings.deadline IS NULL OR trainings.deadline > ?", now).
		Group("revisions.category").Scan(&peers).Error
	if err != nil {
		return Overview{}, err
	}
	peerRates := map[string]float64{}
	for _, peer := range peers {
		if peer.Total > 0 {
			peerRates[peer.Category] = float64(peer.Solved) / float64(peer.Total)
		}
	}
	for _, category := range categories {
		result.AttemptedCount += category.Attempted
		result.SolvedCount += category.Solved
		result.Categories = append(result.Categories, CategoryView{
			Category: category.Category, AttemptedCount: category.Attempted,
			SolvedCount: category.Solved, ClassAverageRate: peerRates[category.Category],
		})
	}

	if err := service.db.WithContext(ctx).Table("student_challenge_progresses AS progress").
		Select("progress.id AS progress_id, revisions.title, revisions.category, revisions.difficulty, progress.solved_at").
		Joins("JOIN training_challenges AS links ON links.id = progress.training_challenge_id").
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Where("progress.student_id = ? AND progress.status = ?", actor.ID, model.ProgressSolved).
		Order("progress.solved_at DESC").Limit(6).Scan(&result.RecentSolves).Error; err != nil {
		return Overview{}, err
	}
	var independentSolvedCount int64
	if err := service.db.WithContext(ctx).Model(&model.StudentPracticeEvidence{}).
		Where("student_id = ?", actor.ID).Count(&independentSolvedCount).Error; err != nil {
		return Overview{}, err
	}
	result.IndependentSolvedCount = int(independentSolvedCount)
	// Standalone practice is not associated with a class, but a
	// successful practice still counts toward the student's total completed
	// questions. Keep the separate field so the UI can show the breakdown.
	result.SolvedCount += result.IndependentSolvedCount

	if err := service.db.WithContext(ctx).Table("training_challenges AS links").
		Select("links.id AS training_challenge_id, links.training_id, revisions.title, revisions.category, revisions.difficulty").
		Joins("JOIN trainings ON trainings.id = links.training_id").
		Joins("JOIN class_memberships AS memberships ON memberships.class_id = trainings.class_id AND memberships.user_id = ?", actor.ID).
		Joins("JOIN challenge_revisions AS revisions ON revisions.id = links.challenge_revision_id").
		Joins("LEFT JOIN student_challenge_progresses AS progress ON progress.training_challenge_id = links.id AND progress.student_id = ?", actor.ID).
		Joins("JOIN classes ON classes.id = trainings.class_id AND classes.archived = ?", false).
		Where("trainings.status = ? AND (progress.id IS NULL OR progress.status <> ?)", model.TrainingPublished, model.ProgressSolved).
		Where("trainings.open_at IS NULL OR trainings.open_at <= ?", now).
		Where("trainings.deadline IS NULL OR trainings.deadline > ?", now).
		Order("trainings.deadline IS NULL, trainings.deadline, links.position, links.id").Limit(6).Scan(&result.NextChallenges).Error; err != nil {
		return Overview{}, err
	}
	result.RecommendedChallenge, result.RecommendationReason = recommendChallenge(result.NextChallenges, nil)

	var profile model.StudentLearningProfile
	err = service.db.WithContext(ctx).First(&profile, "student_id = ?", actor.ID).Error
	switch {
	case err == nil:
		view := profileView(profile)
		result.Profile = &view
		result.CanGeneratePlan = profile.Summary != ""
		result.RecommendedChallenge, result.RecommendationReason = recommendChallenge(result.NextChallenges, view.Goals)
		if profile.Summary == "" {
			return result, nil
		}
		var plan model.AIReport
		err = service.db.WithContext(ctx).Where("kind = ? AND subject_id = ? AND profile_version = ?",
			model.AIReportKindLearningPlan, actor.ID, profile.Version).Order("created_at DESC").First(&plan).Error
		switch {
		case err == nil:
			result.TodayPlan = &plan
			result.CanGeneratePlan = false
		case errors.Is(err, gorm.ErrRecordNotFound):
		default:
			return Overview{}, err
		}
	case errors.Is(err, gorm.ErrRecordNotFound):
	default:
		return Overview{}, err
	}
	return result, nil
}

func recommendChallenge(items []ChallengeSuggestion, goals []string) (*ChallengeSuggestion, string) {
	if len(items) == 0 {
		return nil, ""
	}
	for _, goal := range goals {
		if category := categoryForGoal(goal); category != "" {
			for index := range items {
				if strings.EqualFold(items[index].Category, category) {
					return &items[index], fmt.Sprintf("结合你当前的学习目标“%s”，优先安排这道当前开放的%s练习。", goal, categoryLabel(category))
				}
			}
		}
	}
	return &items[0], "这道练习当前开放且尚未完成，建议从这里继续建立学习证据。"
}

func categoryForGoal(goal string) string {
	goal = strings.ToLower(goal)
	switch {
	case strings.Contains(goal, "取证"), strings.Contains(goal, "日志"), strings.Contains(goal, "forensics"):
		return "forensics"
	case strings.Contains(goal, "配置审计"), strings.Contains(goal, "configuration"):
		return "configuration"
	case strings.Contains(goal, "web"), strings.Contains(goal, "http"), strings.Contains(goal, "sql"), strings.Contains(goal, "xss"), strings.Contains(goal, "上传"), strings.Contains(goal, "认证"), strings.Contains(goal, "授权"), strings.Contains(goal, "会话"):
		return "web"
	case strings.Contains(goal, "pwn"), strings.Contains(goal, "二进制"), strings.Contains(goal, "溢出"), strings.Contains(goal, "内存"):
		return "pwn"
	case strings.Contains(goal, "reverse"), strings.Contains(goal, "逆向"):
		return "reverse"
	case strings.Contains(goal, "crypto"), strings.Contains(goal, "密码"):
		return "crypto"
	case strings.Contains(goal, "misc"), strings.Contains(goal, "综合"):
		return "misc"
	default:
		return ""
	}
}

func categoryLabel(category string) string {
	if category == "forensics" {
		return "取证分析"
	}
	if category == "configuration" {
		return "配置审计"
	}
	if category == "web" {
		return "Web 安全"
	}
	if category == "pwn" {
		return "二进制"
	}
	if category == "reverse" {
		return "逆向"
	}
	if category == "crypto" {
		return "密码学"
	}
	if category == "misc" {
		return "综合"
	}
	return category
}
