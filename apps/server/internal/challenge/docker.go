package challenge

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/arena"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/model"
)

// DockerChallengeInput is deliberately small. A teacher controls the image,
// port and teaching text; the server controls commands, resources, network
// policy, lifetime and the per-instance Flag injection.
type DockerChallengeInput struct {
	Title          string                   `json:"title"`
	Description    string                   `json:"description"`
	Category       string                   `json:"category"`
	Difficulty     string                   `json:"difficulty"`
	Image          string                   `json:"image"`
	Port           int                      `json:"port"`
	AllowedMethods []string                 `json:"allowedMethods"`
	TeachingGuide  DockerTeachingGuideInput `json:"teachingGuide"`
}

// DockerGuideStepInput keeps each teaching route actionable and verifiable.
// It is private teacher/AI context and is never returned to students.
type DockerGuideStepInput struct {
	Action   string `json:"action"`
	Evidence string `json:"evidence"`
}

// DockerTeachingGuideInput is the small review record attached to a custom
// image revision. The final solution is deliberately not a browser input:
// LURE_FLAG remains per-instance and the desktop assistant receives only the
// bounded roadmap.
type DockerTeachingGuideInput struct {
	Principles         string                 `json:"principles"`
	LearningObjectives string                 `json:"learningObjectives"`
	Environment        string                 `json:"environment"`
	KeyObservations    string                 `json:"keyObservations"`
	Steps              []DockerGuideStepInput `json:"steps"`
	CommonPitfalls     string                 `json:"commonPitfalls"`
	HintStrategy       string                 `json:"hintStrategy"`
}

type DockerTeachingGuideView struct {
	Principles         string                 `json:"principles"`
	LearningObjectives string                 `json:"learningObjectives"`
	Environment        string                 `json:"environment"`
	KeyObservations    string                 `json:"keyObservations"`
	Steps              []DockerGuideStepInput `json:"steps"`
	CommonPitfalls     string                 `json:"commonPitfalls"`
	HintStrategy       string                 `json:"hintStrategy"`
}

type DockerChallengeView struct {
	ID             string                  `json:"id"`
	RevisionID     string                  `json:"revisionId"`
	Title          string                  `json:"title"`
	Description    string                  `json:"description"`
	Category       string                  `json:"category"`
	Difficulty     string                  `json:"difficulty"`
	Image          string                  `json:"image"`
	Port           int                     `json:"port"`
	AllowedMethods []string                `json:"allowedMethods"`
	Version        int                     `json:"version"`
	Status         string                  `json:"status"`
	UpdatedAt      time.Time               `json:"updatedAt"`
	TestedAt       *time.Time              `json:"testedAt,omitempty"`
	Published      bool                    `json:"published"`
	TeachingGuide  DockerTeachingGuideView `json:"teachingGuide"`
}

var dockerImageNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]*$`)
var dockerDigestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

func normalizeDockerChallengeInput(input DockerChallengeInput) (DockerChallengeInput, string, error) {
	input.Title = strings.TrimSpace(input.Title)
	input.Description = strings.TrimSpace(input.Description)
	input.Category = strings.TrimSpace(input.Category)
	input.Difficulty = strings.ToLower(strings.TrimSpace(input.Difficulty))
	input.Image = strings.TrimSpace(input.Image)
	methods, ok := normalizeDockerProxyMethods(input.AllowedMethods)
	if !ok {
		return DockerChallengeInput{}, "", ErrInvalidInput
	}
	if input.Category == "" {
		input.Category = "自定义镜像"
	}
	if input.Difficulty == "" {
		input.Difficulty = deploymentplan.DifficultyEasy
	}
	if input.Title == "" || len([]rune(input.Title)) > 160 || input.Description == "" || len([]rune(input.Description)) > 20_000 || len([]rune(input.Category)) > 32 {
		return DockerChallengeInput{}, "", ErrInvalidInput
	}
	if input.Difficulty != deploymentplan.DifficultyEasy && input.Difficulty != deploymentplan.DifficultyMedium && input.Difficulty != deploymentplan.DifficultyHard {
		return DockerChallengeInput{}, "", ErrInvalidInput
	}
	if input.Port < 1 || input.Port > 65_535 {
		return DockerChallengeInput{}, "", ErrInvalidInput
	}
	image, digest, ok := splitAndValidateDockerImage(input.Image)
	if !ok {
		return DockerChallengeInput{}, "", ErrInvalidInput
	}
	guide, err := normalizeDockerTeachingGuide(input.TeachingGuide)
	if err != nil {
		return DockerChallengeInput{}, "", err
	}
	input.Image = image
	input.AllowedMethods = methods
	input.TeachingGuide = guide
	return input, digest, nil
}

// New custom-image questions are read-only until the author explicitly
// selects a state-changing method. GET and HEAD remain mandatory because the
// runtime needs a safe entry document. Existing rows are migrated with their
// legacy GET/HEAD/POST behavior so an upgrade cannot break published forms.
func normalizeDockerProxyMethods(raw []string) ([]string, bool) {
	if len(raw) == 0 {
		return []string{http.MethodGet, http.MethodHead}, true
	}
	seen := make(map[string]struct{}, len(raw))
	for _, value := range raw {
		method := strings.ToUpper(strings.TrimSpace(value))
		if !arena.IsSupportedProxyMethod(method) {
			return nil, false
		}
		seen[method] = struct{}{}
	}
	methods := make([]string, 0, len(seen))
	for _, method := range arena.SupportedProxyMethods {
		if _, exists := seen[method]; exists {
			methods = append(methods, method)
		}
	}
	if _, hasGet := seen[http.MethodGet]; !hasGet {
		return nil, false
	}
	if _, hasHead := seen[http.MethodHead]; !hasHead {
		return nil, false
	}
	return methods, true
}

func normalizeDockerTeachingGuide(input DockerTeachingGuideInput) (DockerTeachingGuideInput, error) {
	var ok bool
	if input.Principles, ok = normalizeDockerGuideText(input.Principles, 8, 600, false); !ok {
		return DockerTeachingGuideInput{}, ErrInvalidInput
	}
	if input.LearningObjectives, ok = normalizeDockerGuideText(input.LearningObjectives, 8, 600, false); !ok {
		return DockerTeachingGuideInput{}, ErrInvalidInput
	}
	if input.Environment, ok = normalizeDockerGuideText(input.Environment, 8, 1_000, false); !ok {
		return DockerTeachingGuideInput{}, ErrInvalidInput
	}
	if input.KeyObservations, ok = normalizeDockerGuideText(input.KeyObservations, 8, 1_000, false); !ok {
		return DockerTeachingGuideInput{}, ErrInvalidInput
	}
	if input.CommonPitfalls, ok = normalizeDockerGuideText(input.CommonPitfalls, 8, 1_000, false); !ok {
		return DockerTeachingGuideInput{}, ErrInvalidInput
	}
	if input.HintStrategy, ok = normalizeDockerGuideText(input.HintStrategy, 8, 600, false); !ok {
		return DockerTeachingGuideInput{}, ErrInvalidInput
	}
	if len(input.Steps) < 1 || len(input.Steps) > 3 {
		return DockerTeachingGuideInput{}, ErrInvalidInput
	}
	for index := range input.Steps {
		if input.Steps[index].Action, ok = normalizeDockerGuideText(input.Steps[index].Action, 8, 300, true); !ok {
			return DockerTeachingGuideInput{}, ErrInvalidInput
		}
		if input.Steps[index].Evidence, ok = normalizeDockerGuideText(input.Steps[index].Evidence, 6, 220, true); !ok {
			return DockerTeachingGuideInput{}, ErrInvalidInput
		}
	}
	return input, nil
}

func normalizeDockerGuideText(value string, minimum, maximum int, singleLine bool) (string, bool) {
	value = strings.TrimSpace(value)
	if singleLine {
		value = strings.Join(strings.Fields(value), " ")
	}
	if len([]rune(value)) < minimum || len([]rune(value)) > maximum || strings.ContainsRune(value, '\x00') || strings.Contains(strings.ToLower(value), "flag") {
		return "", false
	}
	return value, true
}

func dockerGuideSteps(input DockerTeachingGuideInput) string {
	parts := make([]string, 0, len(input.Steps))
	for index, step := range input.Steps {
		parts = append(parts, "步骤 "+strconv.Itoa(index+1)+"："+step.Action+"\n完成证据："+step.Evidence)
	}
	return strings.Join(parts, "\n\n")
}

func dockerTeachingGuideModel(revisionID string, input DockerTeachingGuideInput) model.ChallengeTeachingGuide {
	steps := dockerGuideSteps(input)
	return model.ChallengeTeachingGuide{
		RevisionID: revisionID, Principles: input.Principles, LearningObjectives: input.LearningObjectives,
		Environment: input.Environment, KeyObservations: input.KeyObservations,
		RecommendedSolution: steps, AlternativeSolutions: "在题面允许范围内，以等价的最小验证动作交叉确认。",
		CommonPitfalls: input.CommonPitfalls, HintStrategy: input.HintStrategy,
		GuidanceSteps: steps, ReferenceSolution: steps,
	}
}

func dockerTeachingGuideView(guide model.ChallengeTeachingGuide) DockerTeachingGuideView {
	steps := parseDockerGuideSteps(guide.GuidanceSteps)
	if steps == nil {
		steps = []DockerGuideStepInput{}
	}
	return DockerTeachingGuideView{
		Principles: guide.Principles, LearningObjectives: guide.LearningObjectives, Environment: guide.Environment,
		KeyObservations: guide.KeyObservations, Steps: steps,
		CommonPitfalls: guide.CommonPitfalls, HintStrategy: guide.HintStrategy,
	}
}

func parseDockerGuideSteps(value string) []DockerGuideStepInput {
	blocks := strings.Split(strings.TrimSpace(value), "\n\n")
	steps := make([]DockerGuideStepInput, 0, len(blocks))
	for _, block := range blocks {
		lines := strings.Split(block, "\n")
		if len(lines) != 2 {
			return nil
		}
		action := strings.TrimSpace(lines[0])
		if marker := strings.Index(action, "："); marker >= 0 {
			action = strings.TrimSpace(action[marker+len("："):])
		}
		evidence := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[1]), "完成证据："))
		if action == "" || evidence == "" {
			return nil
		}
		steps = append(steps, DockerGuideStepInput{Action: action, Evidence: evidence})
	}
	return steps
}

func splitAndValidateDockerImage(value string) (string, string, bool) {
	if value == "" || len(value) > 255 || strings.ContainsAny(value, " \t\r\n") || strings.Contains(value, "://") {
		return "", "", false
	}
	parts := strings.Split(value, "@")
	if len(parts) != 2 || !dockerImageNamePattern.MatchString(parts[0]) || !dockerDigestPattern.MatchString(strings.ToLower(parts[1])) {
		return "", "", false
	}
	return parts[0] + "@" + strings.ToLower(parts[1]), strings.ToLower(parts[1]), true
}

func (service *Service) CreateDocker(ctx context.Context, actor model.User, input DockerChallengeInput) (DockerChallengeView, error) {
	if actor.Role != model.RoleTeacher {
		return DockerChallengeView{}, ErrForbidden
	}
	input, digest, err := normalizeDockerChallengeInput(input)
	if err != nil {
		return DockerChallengeView{}, err
	}
	var view DockerChallengeView
	err = service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		challenge := model.Challenge{OwnerID: actor.ID, Visibility: model.ChallengeVisibilityPublic}
		if err := tx.Create(&challenge).Error; err != nil {
			return err
		}
		revision := model.ChallengeRevision{
			ChallengeID: challenge.ID, Version: 1, Title: input.Title, Description: input.Description,
			Category: input.Category, Type: model.ChallengeTypeDynamicContainer, Difficulty: input.Difficulty,
			Status: model.RevisionDraft, Image: input.Image, ImageDigest: digest, RuntimeTemplate: deploymentplan.RuntimeCustomImage,
			ProxyMethods: strings.Join(input.AllowedMethods, ","),
			ExposePort:   input.Port, CPUDeciCores: deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: input.Difficulty}).CPUDeciCores,
			MemoryMB:  deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: input.Difficulty}).MemoryMB,
			StorageMB: 256, NetworkMode: deploymentplan.AccessPrivate,
		}
		if err := tx.Create(&revision).Error; err != nil {
			return err
		}
		guide := dockerTeachingGuideModel(revision.ID, input.TeachingGuide)
		if err := tx.Create(&guide).Error; err != nil {
			return err
		}
		if err := tx.Model(&challenge).Update("current_revision_id", revision.ID).Error; err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, &actor.ID, "challenge.docker_create", "challenge_revision", revision.ID, "draft"); err != nil {
			return err
		}
		view = dockerChallengeView(challenge, revision, guide)
		return nil
	})
	return view, err
}

func (service *Service) ListDocker(ctx context.Context, actor model.User) ([]DockerChallengeView, error) {
	if actor.Role != model.RoleTeacher {
		return nil, ErrForbidden
	}
	var challenges []model.Challenge
	if err := service.db.WithContext(ctx).Where("owner_id = ? AND system_owned = ?", actor.ID, false).Order("updated_at DESC").Find(&challenges).Error; err != nil {
		return nil, err
	}
	items := make([]DockerChallengeView, 0, len(challenges))
	for _, item := range challenges {
		if item.CurrentRevisionID == nil {
			continue
		}
		var revision model.ChallengeRevision
		if err := service.db.WithContext(ctx).First(&revision, "id = ? AND type = ? AND runtime_template = ?", *item.CurrentRevisionID, model.ChallengeTypeDynamicContainer, deploymentplan.RuntimeCustomImage).Error; err != nil {
			continue
		}
		var guide model.ChallengeTeachingGuide
		if err := service.db.WithContext(ctx).First(&guide, "revision_id = ?", revision.ID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		items = append(items, dockerChallengeView(item, revision, guide))
	}
	return items, nil
}

// UpdateDocker lets a teacher correct a draft without changing the immutable
// revision once it has reached students. An active teacher test must be closed
// first so the tested container always matches the saved route map.
func (service *Service) UpdateDocker(ctx context.Context, actor model.User, challengeID string, input DockerChallengeInput) (DockerChallengeView, error) {
	if actor.Role != model.RoleTeacher {
		return DockerChallengeView{}, ErrForbidden
	}
	input, digest, err := normalizeDockerChallengeInput(input)
	if err != nil {
		return DockerChallengeView{}, err
	}
	var view DockerChallengeView
	err = service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		item, revision, err := dockerChallengeForOwner(tx, actor.ID, challengeID)
		if err != nil {
			return err
		}
		if revision.Status != model.RevisionDraft {
			return ErrConflict
		}
		var active int64
		if err := tx.Model(&model.ArenaInstance{}).Where("challenge_revision_id = ? AND status IN ?", revision.ID, []string{model.InstancePending, model.InstanceRunning, model.InstanceDeleting, model.InstanceCleanupFailed}).Count(&active).Error; err != nil {
			return err
		}
		if active > 0 {
			return ErrConflict
		}
		updates := map[string]any{
			"title": input.Title, "description": input.Description, "category": input.Category, "difficulty": input.Difficulty,
			"image": input.Image, "image_digest": digest, "expose_port": input.Port,
			"proxy_methods":  strings.Join(input.AllowedMethods, ","),
			"cpu_deci_cores": deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: input.Difficulty}).CPUDeciCores,
			"memory_mb":      deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: input.Difficulty}).MemoryMB,
			"tested_at":      nil,
		}
		if err := tx.Model(&revision).Updates(updates).Error; err != nil {
			return err
		}
		guide := dockerTeachingGuideModel(revision.ID, input.TeachingGuide)
		var existingGuide model.ChallengeTeachingGuide
		guideLookup := tx.First(&existingGuide, "revision_id = ?", revision.ID)
		if guideLookup.Error == nil {
			if err := tx.Model(&existingGuide).Updates(map[string]any{
				"principles": guide.Principles, "learning_objectives": guide.LearningObjectives,
				"environment": guide.Environment, "key_observations": guide.KeyObservations,
				"recommended_solution": guide.RecommendedSolution, "alternative_solutions": guide.AlternativeSolutions,
				"common_pitfalls": guide.CommonPitfalls, "hint_strategy": guide.HintStrategy,
				"guidance_steps": guide.GuidanceSteps, "reference_solution": guide.ReferenceSolution,
			}).Error; err != nil {
				return err
			}
		} else if errors.Is(guideLookup.Error, gorm.ErrRecordNotFound) {
			if err := tx.Create(&guide).Error; err != nil {
				return err
			}
		} else {
			return guideLookup.Error
		}
		if err := tx.First(&revision, "id = ?", revision.ID).Error; err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, &actor.ID, "challenge.docker_update", "challenge_revision", revision.ID, "draft"); err != nil {
			return err
		}
		view = dockerChallengeView(item, revision, guide)
		return nil
	})
	return view, err
}

func (service *Service) PublishDocker(ctx context.Context, actor model.User, challengeID string) (DockerChallengeView, error) {
	if actor.Role != model.RoleTeacher {
		return DockerChallengeView{}, ErrForbidden
	}
	var view DockerChallengeView
	err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var item model.Challenge
		if err := tx.First(&item, "id = ?", strings.TrimSpace(challengeID)).Error; err != nil {
			if err == gorm.ErrRecordNotFound {
				return ErrNotFound
			}
			return err
		}
		if item.SystemOwned || item.OwnerID != actor.ID {
			return ErrForbidden
		}
		if item.CurrentRevisionID == nil {
			return ErrNotFound
		}
		_, revision, err := dockerChallengeForOwner(tx, actor.ID, challengeID)
		if err != nil {
			return err
		}
		if revision.Status == model.RevisionPublished {
			var guide model.ChallengeTeachingGuide
			if err := tx.First(&guide, "revision_id = ?", revision.ID).Error; err != nil {
				return ErrInvalidInput
			}
			view = dockerChallengeView(item, revision, guide)
			return nil
		}
		if revision.Status != model.RevisionDraft {
			return ErrInvalidInput
		}
		var guide model.ChallengeTeachingGuide
		if err := tx.First(&guide, "revision_id = ?", revision.ID).Error; err != nil {
			return ErrInvalidInput
		}
		if _, err := normalizeDockerTeachingGuide(dockerTeachingGuideView(guide).input()); err != nil {
			return ErrInvalidInput
		}
		if revision.TestedAt == nil {
			return ErrTestRequired
		}
		if err := tx.Model(&revision).Update("status", model.RevisionPublished).Error; err != nil {
			return err
		}
		if err := audit.Record(ctx, tx, &actor.ID, "challenge.docker_publish", "challenge_revision", revision.ID, "published"); err != nil {
			return err
		}
		revision.Status = model.RevisionPublished
		view = dockerChallengeView(item, revision, guide)
		return nil
	})
	return view, err
}

func dockerChallengeForOwner(db *gorm.DB, ownerID, challengeID string) (model.Challenge, model.ChallengeRevision, error) {
	var item model.Challenge
	if err := db.First(&item, "id = ?", strings.TrimSpace(challengeID)).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Challenge{}, model.ChallengeRevision{}, ErrNotFound
		}
		return model.Challenge{}, model.ChallengeRevision{}, err
	}
	if item.SystemOwned || item.OwnerID != ownerID {
		return model.Challenge{}, model.ChallengeRevision{}, ErrForbidden
	}
	if item.CurrentRevisionID == nil {
		return model.Challenge{}, model.ChallengeRevision{}, ErrNotFound
	}
	var revision model.ChallengeRevision
	if err := db.First(&revision, "id = ? AND challenge_id = ?", *item.CurrentRevisionID, item.ID).Error; err != nil {
		return model.Challenge{}, model.ChallengeRevision{}, ErrNotFound
	}
	if revision.Type != model.ChallengeTypeDynamicContainer || revision.RuntimeTemplate != deploymentplan.RuntimeCustomImage || revision.Status == model.RevisionArchived {
		return model.Challenge{}, model.ChallengeRevision{}, ErrInvalidInput
	}
	return item, revision, nil
}

func (guide DockerTeachingGuideView) input() DockerTeachingGuideInput {
	return DockerTeachingGuideInput{
		Principles: guide.Principles, LearningObjectives: guide.LearningObjectives, Environment: guide.Environment,
		KeyObservations: guide.KeyObservations, Steps: guide.Steps, CommonPitfalls: guide.CommonPitfalls, HintStrategy: guide.HintStrategy,
	}
}

func dockerChallengeView(challenge model.Challenge, revision model.ChallengeRevision, guide model.ChallengeTeachingGuide) DockerChallengeView {
	return DockerChallengeView{ID: challenge.ID, RevisionID: revision.ID, Title: revision.Title, Description: revision.Description,
		Category: revision.Category, Difficulty: revision.Difficulty, Image: revision.Image, Port: revision.ExposePort,
		AllowedMethods: splitDockerProxyMethods(revision.ProxyMethods),
		Version:        revision.Version, Status: revision.Status, UpdatedAt: revision.UpdatedAt, TestedAt: revision.TestedAt, Published: revision.Status == model.RevisionPublished,
		TeachingGuide: dockerTeachingGuideView(guide)}
}

func splitDockerProxyMethods(value string) []string {
	methods, ok := normalizeDockerProxyMethods(strings.Split(value, ","))
	if ok {
		return methods
	}
	// A pre-migration empty field has the old all-three behavior until the
	// migration writes an explicit declaration.
	return []string{http.MethodGet, http.MethodHead, http.MethodPost}
}
