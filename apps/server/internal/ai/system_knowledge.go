package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/model"
)

const (
	// knowledgeChunkSize and knowledgeChunkOverlap define the chunking used
	// for both vector rows and the keyword fallback.
	knowledgeChunkSize    = 900
	knowledgeChunkOverlap = 120
	// defaultKnowledgeSourceName is used when a snapshot file carries only a
	// 章节 header, which is the format of the frozen rag-prepared corpus.
	defaultKnowledgeSourceName = "平台知识库"
)

type ChatSource struct {
	Name    string `json:"name"`
	Chapter string `json:"chapter"`
	Locator string `json:"locator,omitempty"`
	Excerpt string `json:"excerpt,omitempty"`
}

type chatKnowledgeChunk struct {
	ChatSource
	SourceKey    string
	ChunkIndex   int
	SourceLength int
	Excerpt      string
	Score        float64
}

type keywordKnowledgeEntry struct {
	ChatSource
	SourceKey    string
	ChunkIndex   int
	SourceLength int
	Excerpt      string
	lower        string
}

const keywordKnowledgeCacheTTL = 10 * time.Minute

// ImportSystemKnowledge replaces the fixed, platform-owned system corpus
// atomically. It is intended for first-time provisioning or restoring the
// approved snapshot; the application does not regenerate textbook content at
// runtime. The embedding cache is cleared in the same transaction because it
// is derived data and will be rebuilt by the background warmup.
func ImportSystemKnowledge(ctx context.Context, db *gorm.DB, directory string) (int, error) {
	files, err := filepath.Glob(filepath.Join(directory, "*.txt"))
	if err != nil {
		return 0, err
	}
	sort.Strings(files)
	if len(files) == 0 {
		return 0, fmt.Errorf("no txt knowledge files in %s", directory)
	}
	items := make([]model.SystemKnowledgeSource, 0, len(files))
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			return 0, err
		}
		parts := strings.SplitN(string(raw), "\n\n", 2)
		if len(parts) != 2 {
			return 0, fmt.Errorf("invalid knowledge file %s", file)
		}
		// Snapshot files carry 来源 and 章节 header lines; only the chapter is
		// required, so restores of the frozen corpus (which omits 来源) still
		// succeed with the default source name.
		name, chapter := "", ""
		for _, line := range strings.Split(parts[0], "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "来源：") {
				name = strings.TrimSpace(strings.TrimPrefix(line, "来源："))
			}
			if strings.HasPrefix(line, "章节：") {
				chapter = strings.TrimSpace(strings.TrimPrefix(line, "章节："))
			}
		}
		content := strings.TrimSpace(parts[1])
		if name == "" {
			name = defaultKnowledgeSourceName
		}
		if chapter == "" || content == "" {
			return 0, fmt.Errorf("invalid knowledge content in %s", file)
		}
		items = append(items, model.SystemKnowledgeSource{Key: filepath.Base(file), Name: name, Chapter: chapter, Content: content})
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("1 = 1").Delete(&model.SystemKnowledgeSource{}).Error; err != nil {
			return err
		}
		if err := tx.Where("1 = 1").Delete(&model.SystemKnowledgeVector{}).Error; err != nil {
			return err
		}
		return tx.Create(&items).Error
	})
	return len(items), err
}

// knowledgeContentHash covers the source content and the chunking parameters,
// so a chunk-size change in code also invalidates the embedding cache.
func knowledgeContentHash(content string) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s|%d:%d", content, knowledgeChunkSize, knowledgeChunkOverlap)))
	return hex.EncodeToString(digest[:])
}

// retrieveChatKnowledge answers from embedded chunks when the vector index is
// ready, and otherwise from the keyword fallback. Both paths are capped at
// three chunks; the vector path additionally filters by similarity so an
// unrelated question injects no knowledge at all.
func (service *Service) retrieveChatKnowledge(ctx context.Context, query string) ([]chatKnowledgeChunk, error) {
	if chunks, ok := service.vectorRetrieveKnowledge(ctx, query); ok {
		return chunks, nil
	}
	return service.keywordRetrieveKnowledge(ctx, query)
}

// keywordRetrieveKnowledge is the dependency-free fallback used while the
// embedding cache is empty or the embeddings endpoint is unavailable.
func (service *Service) keywordRetrieveKnowledge(ctx context.Context, query string) ([]chatKnowledgeChunk, error) {
	entries, err := service.keywordKnowledgeSnapshot(ctx)
	if err != nil {
		return nil, err
	}
	terms := retrievalTerms(query)
	candidates := make([]chatKnowledgeChunk, 0, 3)
	for _, entry := range entries {
		score := 1.0
		for _, term := range terms {
			score += float64(strings.Count(entry.lower, term))
		}
		if len(candidates) == cap(candidates) && score <= candidates[len(candidates)-1].Score {
			continue
		}
		candidates = append(candidates, chatKnowledgeChunk{ChatSource: entry.ChatSource, SourceKey: entry.SourceKey, ChunkIndex: entry.ChunkIndex, SourceLength: entry.SourceLength, Excerpt: entry.Excerpt, Score: score})
		sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Score > candidates[j].Score })
		if len(candidates) > 3 {
			candidates = candidates[:3]
		}
	}
	return candidates, nil
}

func (service *Service) keywordKnowledgeSnapshot(ctx context.Context) ([]keywordKnowledgeEntry, error) {
	now := time.Now()
	service.keywordMu.RLock()
	if !service.keywordLoadedAt.IsZero() && now.Sub(service.keywordLoadedAt) < keywordKnowledgeCacheTTL {
		entries := service.keywordEntries
		service.keywordMu.RUnlock()
		return entries, nil
	}
	service.keywordMu.RUnlock()

	var sources []model.SystemKnowledgeSource
	if err := service.db.WithContext(ctx).Order("key ASC").Find(&sources).Error; err != nil {
		return nil, err
	}
	entries := make([]keywordKnowledgeEntry, 0, 64)
	for _, source := range sources {
		for chunkIndex, chunk := range splitKnowledgeChunks(source.Content, knowledgeChunkSize, knowledgeChunkOverlap, 0) {
			entries = append(entries, keywordKnowledgeEntry{
				ChatSource: ChatSource{Name: source.Name, Chapter: source.Chapter, Locator: knowledgeChunkLocator(source.Key, chunkIndex, len([]rune(source.Content)))},
				SourceKey:  source.Key, ChunkIndex: chunkIndex, SourceLength: len([]rune(source.Content)),
				Excerpt: chunk, lower: strings.ToLower(chunk),
			})
		}
	}
	service.keywordMu.Lock()
	service.keywordEntries = entries
	service.keywordLoadedAt = now
	service.keywordMu.Unlock()
	return entries, nil
}

// knowledgeChunkLocator gives the user a stable, human-readable pointer into
// the frozen source file. Rune offsets match the chunking logic and remain
// useful even when the source is not exposed as a clickable document.
func knowledgeChunkLocator(sourceKey string, chunkIndex, sourceLength int) string {
	step := knowledgeChunkSize - knowledgeChunkOverlap
	start := chunkIndex*step + 1
	end := start + knowledgeChunkSize - 1
	if end > sourceLength {
		end = sourceLength
	}
	return fmt.Sprintf("文件 %s · 原文第 %d–%d 字符 · 检索片段 %d", sourceKey, start, end, chunkIndex+1)
}
