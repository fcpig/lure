package ai

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/model"
)

const (
	maxKnowledgeSourceRunes = 180_000
	maxQuestionRunes        = 600_000
)

type KnowledgeSourceView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
}

type QuestionDeploymentInput struct {
	DeploymentID string
	Title        string
	FileName     string
	Language     string
	Summary      string
	Requirement  string
	Content      string
	Sources      []QuestionSource
	Deployment   *deploymentplan.Plan
}

type QuestionDeploymentView struct {
	ID          string              `json:"id"`
	ChallengeID string              `json:"challengeId"`
	RevisionID  string              `json:"revisionId"`
	DeployedAt  string              `json:"deployedAt"`
	Deployment  deploymentplan.Plan `json:"deployment"`
}

const generatedHTMLRuntimeImage = "nginxinc/nginx-unprivileged:stable-alpine"
const generatedBasicWebRuntimeImage = "python:3.13-slim"

// DeployQuestion atomically publishes a teacher artifact to the catalog.
// DeploymentID is supplied by the browser once per
// generated result, making retries safe after timeouts or double clicks.
// AIQuestionDraft remains an internal deployment receipt for compatibility
// with existing databases; there is no draft product flow or draft API.
func (service *Service) DeployQuestion(ctx context.Context, actor model.User, input QuestionDeploymentInput) (QuestionDeploymentView, error) {
	if actor.Role != model.RoleTeacher {
		return QuestionDeploymentView{}, ErrForbidden
	}
	deploymentID := strings.TrimSpace(input.DeploymentID)
	if _, err := uuid.Parse(deploymentID); err != nil {
		return QuestionDeploymentView{}, ErrInvalidInput
	}
	artifact := QuestionArtifact{
		Status: "generated", Title: input.Title, FileName: input.FileName, Language: input.Language,
		Summary: input.Summary, Content: input.Content, Deployment: input.Deployment,
	}
	normalized, ok := normalizeQuestionDeploymentInput(input.Requirement, artifact)
	if !ok {
		return QuestionDeploymentView{}, ErrInvalidInput
	}
	if existing, found, err := service.deploymentReceipt(ctx, actor.ID, deploymentID); err != nil {
		return QuestionDeploymentView{}, err
	} else if found {
		return existing, nil
	}

	sourcesJSON, err := json.Marshal(cleanQuestionSources(input.Sources))
	if err != nil {
		return QuestionDeploymentView{}, err
	}
	plan := deploymentplan.Ready(deploymentplan.Suggestion{
		Difficulty: normalized.Deployment.Difficulty, AccessMode: deploymentplan.AccessPrivate,
		RuntimeTemplate: normalized.Deployment.RuntimeTemplate,
	})
	planJSON, err := json.Marshal(plan)
	if err != nil {
		return QuestionDeploymentView{}, err
	}
	var receipt model.AIQuestionDraft
	runtimeImage := generatedHTMLRuntimeImage
	if plan.RuntimeTemplate == deploymentplan.RuntimeBasicWeb {
		runtimeImage = generatedBasicWebRuntimeImage
	}
	visibility := model.ChallengeVisibilityPublic
	err = service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		challenge := model.Challenge{OwnerID: actor.ID, SystemOwned: false, Visibility: visibility}
		if err := tx.Create(&challenge).Error; err != nil {
			return err
		}
		revision := model.ChallengeRevision{
			ChallengeID: challenge.ID, Version: 1, Title: normalized.Title, Description: normalized.Summary,
			Category: "AI 生成", Type: model.ChallengeTypeDynamicContainer, Difficulty: plan.Difficulty,
			Status: model.RevisionPublished, Image: runtimeImage, RuntimeTemplate: plan.RuntimeTemplate, ExposePort: 8080,
			CPUDeciCores: plan.CPUDeciCores, MemoryMB: plan.MemoryMB, StorageMB: 32, NetworkMode: deploymentplan.AccessPrivate,
		}
		if err := tx.Create(&revision).Error; err != nil {
			return err
		}
		asset := model.ChallengeRuntimeAsset{RevisionID: revision.ID, FileName: normalized.FileName, Content: normalized.Content, AccessMode: deploymentplan.AccessPrivate}
		if err := tx.Create(&asset).Error; err != nil {
			return err
		}
		if err := tx.Model(&challenge).Update("current_revision_id", revision.ID).Error; err != nil {
			return err
		}
		now := service.now().UTC()
		receipt = model.AIQuestionDraft{
			Base: model.Base{ID: deploymentID}, OwnerID: actor.ID, Status: model.AIQuestionDraftPublished,
			Title: normalized.Title, FileName: normalized.FileName, Language: normalized.Language,
			Summary: normalized.Summary, Requirement: strings.TrimSpace(input.Requirement), Content: normalized.Content,
			SourcesJSON: string(sourcesJSON), ReviewJSON: "{}", DeploymentJSON: string(planJSON),
			PublishedChallengeID: &challenge.ID, PublishedRevisionID: &revision.ID, PublishedAt: &now,
		}
		if err := tx.Create(&receipt).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "ai.question_deploy", "challenge_revision", revision.ID, plan.RuntimeTemplate)
	})
	if err != nil {
		// A concurrent retry can win the receipt insert. Reloading converts that
		// race into the same successful idempotent response.
		if existing, found, loadErr := service.deploymentReceipt(ctx, actor.ID, deploymentID); loadErr == nil && found {
			return existing, nil
		}
		return QuestionDeploymentView{}, err
	}
	return questionDeploymentView(receipt), nil
}

func (service *Service) deploymentReceipt(ctx context.Context, ownerID, deploymentID string) (QuestionDeploymentView, bool, error) {
	var receipt model.AIQuestionDraft
	err := service.db.WithContext(ctx).First(&receipt, "id = ? AND owner_id = ? AND status = ?", deploymentID, ownerID, model.AIQuestionDraftPublished).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return QuestionDeploymentView{}, false, nil
	}
	if err != nil {
		return QuestionDeploymentView{}, false, err
	}
	if receipt.PublishedChallengeID == nil || receipt.PublishedRevisionID == nil || receipt.PublishedAt == nil {
		return QuestionDeploymentView{}, false, ErrInvalidInput
	}
	return questionDeploymentView(receipt), true, nil
}

func normalizeQuestionDeploymentInput(requirement string, artifact QuestionArtifact) (QuestionArtifact, bool) {
	if strings.TrimSpace(requirement) == "" || len([]rune(strings.TrimSpace(requirement))) > chatMaxMessageRunes {
		return QuestionArtifact{}, false
	}
	if len([]rune(artifact.Content)) == 0 || len([]rune(artifact.Content)) > maxQuestionRunes {
		return QuestionArtifact{}, false
	}
	// Reuse the model-output validator so a browser client cannot persist an
	// arbitrary path, unsupported language, or remote HTML resource.
	encoded, err := json.Marshal(artifact)
	if err != nil {
		return QuestionArtifact{}, false
	}
	normalized, ok := parseQuestionArtifact(string(encoded))
	return normalized, ok
}

func questionDeploymentView(receipt model.AIQuestionDraft) QuestionDeploymentView {
	var plan deploymentplan.Plan
	_ = json.Unmarshal([]byte(receipt.DeploymentJSON), &plan)
	deployedAt := receipt.UpdatedAt.UTC()
	if receipt.PublishedAt != nil {
		deployedAt = receipt.PublishedAt.UTC()
	}
	return QuestionDeploymentView{
		ID: receipt.ID, ChallengeID: *receipt.PublishedChallengeID, RevisionID: *receipt.PublishedRevisionID,
		DeployedAt: deployedAt.Format("2006-01-02T15:04:05Z"), Deployment: deploymentplan.Restore(plan),
	}
}

func (service *Service) CreateKnowledgeSource(ctx context.Context, actor model.User, name, content string) (KnowledgeSourceView, error) {
	if actor.Role != model.RoleTeacher {
		return KnowledgeSourceView{}, ErrForbidden
	}
	name, content = strings.TrimSpace(name), strings.TrimSpace(content)
	if name == "" || len([]rune(name)) > 255 || content == "" || len([]rune(content)) > maxKnowledgeSourceRunes {
		return KnowledgeSourceView{}, ErrInvalidInput
	}
	source := model.AIKnowledgeSource{OwnerID: actor.ID, Name: name, Content: content}
	if err := service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&source).Error; err != nil {
			return err
		}
		return audit.Record(ctx, tx, &actor.ID, "ai.knowledge_source_create", "ai_knowledge_source", source.ID, source.Name)
	}); err != nil {
		return KnowledgeSourceView{}, err
	}
	return knowledgeSourceView(source), nil
}

func knowledgeSourceView(source model.AIKnowledgeSource) KnowledgeSourceView {
	return KnowledgeSourceView{ID: source.ID, Name: source.Name, CreatedAt: source.CreatedAt.UTC().Format("2006-01-02T15:04:05Z")}
}

func cleanQuestionSources(sources []QuestionSource) []QuestionSource {
	items := make([]QuestionSource, 0, len(sources))
	seen := make(map[string]struct{})
	for _, source := range sources {
		name := strings.TrimSpace(source.Name)
		origin := strings.TrimSpace(source.Origin)
		if name == "" || (origin != "attachment" && origin != "knowledge_base") {
			continue
		}
		key := origin + "\x00" + name
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		items = append(items, QuestionSource{Name: truncateRunes(name, 255), Origin: origin})
	}
	return items
}

type questionSourceCandidate struct {
	QuestionSource
	excerpt string
	score   int
}

func (service *Service) retrieveQuestionSources(ctx context.Context, actorID, requirement, fileName, fileText string) ([]questionGenerationPromptSource, []QuestionSource, error) {
	candidates := make([]questionSourceCandidate, 0, 16)
	if strings.TrimSpace(fileText) != "" {
		candidates = append(candidates, sourceCandidates("本轮资料："+strings.TrimSpace(fileName), "attachment", fileText, requirement)...)
	}
	var sources []model.AIKnowledgeSource
	if err := service.db.WithContext(ctx).Where("owner_id = ?", actorID).Order("updated_at DESC").Limit(100).Find(&sources).Error; err != nil {
		return nil, nil, err
	}
	for _, source := range sources {
		candidates = append(candidates, sourceCandidates(source.Name, "knowledge_base", source.Content, requirement)...)
	}
	sort.SliceStable(candidates, func(left, right int) bool {
		if candidates[left].score == candidates[right].score {
			return candidates[left].Name < candidates[right].Name
		}
		return candidates[left].score > candidates[right].score
	})
	if len(candidates) > 4 {
		candidates = candidates[:4]
	}
	promptSources := make([]questionGenerationPromptSource, 0, len(candidates))
	publicSources := make([]QuestionSource, 0, len(candidates))
	for _, candidate := range candidates {
		promptSources = append(promptSources, questionGenerationPromptSource{Name: candidate.Name, Origin: candidate.Origin, Excerpt: candidate.excerpt})
		publicSources = append(publicSources, candidate.QuestionSource)
	}
	return promptSources, cleanQuestionSources(publicSources), nil
}

func sourceCandidates(name, origin, content, requirement string) []questionSourceCandidate {
	chunks := splitKnowledgeChunks(strings.TrimSpace(content), 1200, 180, 12)
	terms := retrievalTerms(requirement)
	items := make([]questionSourceCandidate, 0, len(chunks))
	for _, chunk := range chunks {
		score := 1
		lower := strings.ToLower(chunk)
		for _, term := range terms {
			score += strings.Count(lower, term)
		}
		items = append(items, questionSourceCandidate{QuestionSource: QuestionSource{Name: truncateRunes(strings.TrimSpace(name), 255), Origin: origin}, excerpt: chunk, score: score})
	}
	sort.SliceStable(items, func(left, right int) bool { return items[left].score > items[right].score })
	if len(items) > 2 {
		items = items[:2]
	}
	return items
}

// splitKnowledgeChunks slices content into overlapping chunks. maxChunks > 0
// caps the number of chunks (question authoring keeps its historic cap);
// maxChunks 0 returns every chunk, which the system corpus relies on so late
// chapters are never silently dropped from retrieval.
func splitKnowledgeChunks(content string, size, overlap, maxChunks int) []string {
	runes := []rune(content)
	if len(runes) == 0 {
		return nil
	}
	if len(runes) <= size {
		return []string{string(runes)}
	}
	items := make([]string, 0, (len(runes)/size)+1)
	step := size - overlap
	for start := 0; start < len(runes) && (maxChunks <= 0 || len(items) < maxChunks); start += step {
		end := start + size
		if end > len(runes) {
			end = len(runes)
		}
		items = append(items, string(runes[start:end]))
		if end == len(runes) {
			break
		}
	}
	return items
}

func retrievalTerms(text string) []string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	terms, seen := make([]string, 0, 30), make(map[string]struct{})
	for _, word := range words {
		runes := []rune(word)
		if len(runes) < 2 {
			continue
		}
		if len(runes) > 18 {
			runes = runes[:18]
		}
		for _, term := range append([]string{string(runes)}, chineseBigrams(runes)...) {
			if _, exists := seen[term]; exists || len(terms) >= 30 {
				continue
			}
			seen[term] = struct{}{}
			terms = append(terms, term)
		}
	}
	return terms
}

func chineseBigrams(runes []rune) []string {
	items := make([]string, 0, len(runes)-1)
	for index := 0; index+1 < len(runes); index++ {
		if unicode.Is(unicode.Han, runes[index]) && unicode.Is(unicode.Han, runes[index+1]) {
			items = append(items, string(runes[index:index+2]))
		}
	}
	return items
}

func truncateRunes(value string, maximum int) string {
	runes := []rune(value)
	if len(runes) <= maximum {
		return value
	}
	return string(runes[:maximum])
}
