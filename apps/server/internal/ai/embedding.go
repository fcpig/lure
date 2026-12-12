package ai

// Vector retrieval for the system RAG corpus. The embeddings endpoint is
// derived from the configured chat completion URL, so any OpenAI-compatible
// provider (Zhipu, vLLM, OpenAI) works without extra wiring. Stored vectors
// are normalized at write time, which turns cosine similarity into a plain
// dot product at query time. When embeddings are unavailable the caller falls
// back to the keyword retrieval in system_knowledge.go, so a missing or
// broken embeddings endpoint can never take chat down with it.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/model"
)

const (
	// embeddingBatchSize keeps one embeddings request comfortably below the
	// provider payload limits and response size cap.
	embeddingBatchSize = 16
	// embeddingRequestTimeout bounds a single embeddings call.
	embeddingRequestTimeout = 30 * time.Second
	// minKnowledgeSimilarity filters out marginally related chunks so an
	// unrelated question simply gets no knowledge instead of noise.
	minKnowledgeSimilarity = 0.30
	// vectorWarmupInterval re-checks the corpus after import or a temporary
	// provider outage without any manual restart.
	vectorWarmupInterval = 10 * time.Minute
	chatCompletionsPath  = "/chat/completions"
	embeddingsPath       = "/embeddings"
)

type knowledgeVectorEntry struct {
	sourceKey    string
	name         string
	chapter      string
	chunkIndex   int
	sourceLength int
	excerpt      string
	vector       []float32 // unit length
}

// embeddingEndpoint derives the OpenAI-compatible embeddings URL from the
// configured chat completion URL (…/v1/chat/completions → …/v1/embeddings).
// A base URL without the chat suffix keeps its shape and gains /embeddings.
func embeddingEndpoint(chatURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(chatURL), "/")
	if trimmed == "" {
		return ""
	}
	if index := strings.LastIndex(strings.ToLower(trimmed), chatCompletionsPath); index >= 0 {
		return trimmed[:index] + embeddingsPath
	}
	return trimmed + embeddingsPath
}

type embeddingClient struct {
	endpoint string
	apiKey   string
	model    string
	client   *http.Client
}

func newEmbeddingClient(settings Settings) *embeddingClient {
	endpoint := embeddingEndpoint(settings.APIBaseURL)
	if endpoint == "" || strings.TrimSpace(settings.EmbeddingModel) == "" {
		return nil
	}
	return &embeddingClient{endpoint: endpoint, apiKey: strings.TrimSpace(settings.APIKey), model: strings.TrimSpace(settings.EmbeddingModel), client: http.DefaultClient}
}

type openAIEmbeddingRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type openAIEmbeddingResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// embed returns one unit-length vector per input text, in input order.
func (client *embeddingClient) embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	vectors := make([][]float32, len(texts))
	for start := 0; start < len(texts); start += embeddingBatchSize {
		end := start + embeddingBatchSize
		if end > len(texts) {
			end = len(texts)
		}
		batch, err := client.embedBatch(ctx, texts[start:end])
		if err != nil {
			return nil, err
		}
		copy(vectors[start:end], batch)
	}
	return vectors, nil
}

func (client *embeddingClient) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	callCtx, cancel := context.WithTimeout(ctx, embeddingRequestTimeout)
	defer cancel()
	payload, err := json.Marshal(openAIEmbeddingRequest{Model: client.model, Input: texts})
	if err != nil {
		return nil, fmt.Errorf("encode embedding request: %w", err)
	}
	request, err := http.NewRequestWithContext(callCtx, http.MethodPost, client.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create embedding request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	if client.apiKey != "" {
		request.Header.Set("Authorization", "Bearer "+client.apiKey)
	}
	response, err := client.client.Do(request)
	if err != nil {
		return nil, &ProviderError{Kind: ProviderFailureNetwork, Err: fmt.Errorf("call embedding api: %w", err)}
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 512))
		cause := fmt.Errorf("embedding api returned status %d", response.StatusCode)
		if readErr == nil && len(strings.TrimSpace(string(body))) > 0 {
			cause = fmt.Errorf("embedding api returned status %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
		}
		return nil, providerStatusError(response.StatusCode, cause)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxAPIResponseBytes+1))
	if err != nil {
		return nil, &ProviderError{Kind: ProviderFailureProtocol, Err: fmt.Errorf("read embedding response: %w", err)}
	}
	if len(body) > maxAPIResponseBytes {
		return nil, &ProviderError{Kind: ProviderFailureProtocol, Err: errors.New("embedding api response is too large")}
	}
	var result openAIEmbeddingResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, &ProviderError{Kind: ProviderFailureProtocol, Err: fmt.Errorf("decode embedding response: %w", err)}
	}
	if result.Error != nil && result.Error.Message != "" {
		return nil, &ProviderError{Kind: ProviderFailureRejected, Err: fmt.Errorf("embedding api error: %s", result.Error.Message)}
	}
	if len(result.Data) != len(texts) {
		return nil, &ProviderError{Kind: ProviderFailureProtocol, Err: fmt.Errorf("embedding api returned %d vectors for %d inputs", len(result.Data), len(texts))}
	}
	vectors := make([][]float32, len(texts))
	for _, item := range result.Data {
		if item.Index < 0 || item.Index >= len(texts) || len(item.Embedding) == 0 {
			return nil, &ProviderError{Kind: ProviderFailureProtocol, Err: errors.New("embedding api returned an invalid vector index")}
		}
		vectors[item.Index] = normalizeVector(item.Embedding)
	}
	for index, vector := range vectors {
		if vector == nil {
			return nil, &ProviderError{Kind: ProviderFailureProtocol, Err: fmt.Errorf("embedding api missed vector %d", index)}
		}
	}
	return vectors, nil
}

func normalizeVector(vector []float32) []float32 {
	var norm float64
	for _, value := range vector {
		norm += float64(value) * float64(value)
	}
	norm = math.Sqrt(norm)
	if norm == 0 {
		return vector
	}
	unit := make([]float32, len(vector))
	for index, value := range vector {
		unit[index] = float32(float64(value) / norm)
	}
	return unit
}

func encodeVector(vector []float32) []byte {
	data := make([]byte, len(vector)*4)
	for index, value := range vector {
		binary.LittleEndian.PutUint32(data[index*4:], math.Float32bits(value))
	}
	return data
}

func decodeVector(data []byte) ([]float32, error) {
	if len(data)%4 != 0 {
		return nil, errors.New("embedding blob has invalid length")
	}
	vector := make([]float32, len(data)/4)
	for index := range vector {
		vector[index] = math.Float32frombits(binary.LittleEndian.Uint32(data[index*4:]))
	}
	return vector, nil
}

// vectorRetrieveKnowledge answers from the in-memory vector index when it is
// populated and the query can be embedded. The boolean reports whether the
// vector path produced the answer; false means the caller must fall back.
func (service *Service) vectorRetrieveKnowledge(ctx context.Context, query string) ([]chatKnowledgeChunk, bool) {
	settings, err := service.settings(ctx)
	if err != nil || !settings.Enabled {
		return nil, false
	}
	client := newEmbeddingClient(settings)
	if client == nil {
		return nil, false
	}
	service.knowledgeMu.RLock()
	entries, indexModel, dims := service.knowledgeEntries, service.knowledgeModel, service.knowledgeDims
	service.knowledgeMu.RUnlock()
	if len(entries) == 0 || indexModel != client.model {
		return nil, false
	}
	vectors, err := client.embed(ctx, []string{query})
	if err != nil {
		slog.Warn("system knowledge query embedding failed, falling back to keyword retrieval", "model", client.model, "failureKind", ProviderFailureKindOf(err), "error", err)
		return nil, false
	}
	if len(vectors) != 1 || len(vectors[0]) != dims {
		return nil, false
	}
	queryVector := vectors[0]
	matches := make([]chatKnowledgeChunk, 0, 4)
	for _, entry := range entries {
		score := dotProduct(queryVector, entry.vector)
		if score < minKnowledgeSimilarity {
			continue
		}
		matches = append(matches, chatKnowledgeChunk{ChatSource: ChatSource{Name: entry.name, Chapter: entry.chapter, Locator: knowledgeChunkLocator(entry.sourceKey, entry.chunkIndex, entry.sourceLength)}, SourceKey: entry.sourceKey, ChunkIndex: entry.chunkIndex, SourceLength: entry.sourceLength, Excerpt: entry.excerpt, Score: score})
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].Score > matches[j].Score })
	if len(matches) > 3 {
		matches = matches[:3]
	}
	return matches, true
}

func dotProduct(left, right []float32) float64 {
	if len(left) != len(right) {
		return 0
	}
	var sum float64
	for index := range left {
		sum += float64(left[index]) * float64(right[index])
	}
	return sum
}

// EnsureKnowledgeVectors rebuilds embedding rows whose source content,
// chunking, or embedding model changed and then refreshes the in-memory
// index. It is safe to run repeatedly and skips work when the cache is valid.
func (service *Service) EnsureKnowledgeVectors(ctx context.Context) error {
	settings, err := service.settings(ctx)
	if err != nil {
		return err
	}
	if !settings.Enabled {
		return nil
	}
	client := newEmbeddingClient(settings)
	if client == nil {
		return nil
	}
	var sources []model.SystemKnowledgeSource
	if err := service.db.WithContext(ctx).Order("key ASC").Find(&sources).Error; err != nil {
		return err
	}
	var stored []model.SystemKnowledgeVector
	if err := service.db.WithContext(ctx).Order("source_key ASC, chunk_index ASC").Find(&stored).Error; err != nil {
		return err
	}
	storedBySource := make(map[string][]model.SystemKnowledgeVector, len(sources))
	for _, row := range stored {
		storedBySource[row.SourceKey] = append(storedBySource[row.SourceKey], row)
	}
	type rebuild struct {
		source model.SystemKnowledgeSource
		chunks []string
		hash   string
	}
	pending := make([]rebuild, 0, len(sources))
	knownKeys := make(map[string]struct{}, len(sources))
	for _, source := range sources {
		knownKeys[source.Key] = struct{}{}
		chunks := splitKnowledgeChunks(source.Content, knowledgeChunkSize, knowledgeChunkOverlap, 0)
		hash := knowledgeContentHash(source.Content)
		rows := storedBySource[source.Key]
		valid := len(rows) == len(chunks)
		for _, row := range rows {
			if row.ContentHash != hash || row.Model != client.model {
				valid = false
				break
			}
		}
		if !valid {
			pending = append(pending, rebuild{source: source, chunks: chunks, hash: hash})
		}
	}
	var orphanKeys []string
	for key := range storedBySource {
		if _, ok := knownKeys[key]; !ok {
			orphanKeys = append(orphanKeys, key)
		}
	}
	if len(pending) == 0 && len(orphanKeys) == 0 {
		service.knowledgeMu.RLock()
		loaded := service.knowledgeLoaded
		service.knowledgeMu.RUnlock()
		if loaded {
			return nil
		}
		return service.reloadKnowledgeIndex(ctx)
	}
	for _, item := range pending {
		rows, err := service.buildVectorRows(ctx, client, item.source.Key, item.chunks, item.hash)
		if err != nil {
			return err
		}
		if err := service.replaceVectorRows(ctx, item.source.Key, rows); err != nil {
			return err
		}
		slog.Info("system knowledge vectors rebuilt", "source", item.source.Key, "chunks", len(rows))
	}
	if len(orphanKeys) > 0 {
		if err := service.db.WithContext(ctx).Where("source_key IN ?", orphanKeys).Delete(&model.SystemKnowledgeVector{}).Error; err != nil {
			return err
		}
	}
	return service.reloadKnowledgeIndex(ctx)
}

func (service *Service) buildVectorRows(ctx context.Context, client *embeddingClient, sourceKey string, chunks []string, hash string) ([]model.SystemKnowledgeVector, error) {
	if len(chunks) == 0 {
		return nil, nil
	}
	vectors, err := client.embed(ctx, chunks)
	if err != nil {
		return nil, err
	}
	if len(vectors) != len(chunks) {
		return nil, fmt.Errorf("embedding count mismatch for source %s", sourceKey)
	}
	rows := make([]model.SystemKnowledgeVector, len(chunks))
	for index, chunk := range chunks {
		rows[index] = model.SystemKnowledgeVector{
			SourceKey: sourceKey, ChunkIndex: index, ChunkText: chunk,
			ContentHash: hash, Model: client.model, Embedding: encodeVector(vectors[index]),
		}
	}
	return rows, nil
}

func (service *Service) replaceVectorRows(ctx context.Context, sourceKey string, rows []model.SystemKnowledgeVector) error {
	return service.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("source_key = ?", sourceKey).Delete(&model.SystemKnowledgeVector{}).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Create(&rows).Error
	})
}

// reloadKnowledgeIndex snapshots the stored vectors into memory for retrieval.
// Rows whose model or dimensionality disagree with the first entry are
// skipped; they are transient leftovers until the next rebuild.
func (service *Service) reloadKnowledgeIndex(ctx context.Context) error {
	var sources []model.SystemKnowledgeSource
	if err := service.db.WithContext(ctx).Order("key ASC").Find(&sources).Error; err != nil {
		return err
	}
	sourceByKey := make(map[string]model.SystemKnowledgeSource, len(sources))
	for _, source := range sources {
		sourceByKey[source.Key] = source
	}
	var stored []model.SystemKnowledgeVector
	if err := service.db.WithContext(ctx).Order("source_key ASC, chunk_index ASC").Find(&stored).Error; err != nil {
		return err
	}
	entries := make([]knowledgeVectorEntry, 0, len(stored))
	indexModel, dims := "", 0
	for _, row := range stored {
		source, ok := sourceByKey[row.SourceKey]
		if !ok {
			continue
		}
		if indexModel == "" {
			indexModel = row.Model
		}
		if row.Model != indexModel {
			continue
		}
		vector, err := decodeVector(row.Embedding)
		if err != nil || len(vector) == 0 {
			continue
		}
		if dims == 0 {
			dims = len(vector)
		}
		if len(vector) != dims {
			continue
		}
		entries = append(entries, knowledgeVectorEntry{sourceKey: row.SourceKey, name: source.Name, chapter: source.Chapter, chunkIndex: row.ChunkIndex, sourceLength: len([]rune(source.Content)), excerpt: row.ChunkText, vector: vector})
	}
	if indexModel == "" {
		indexModel = service.knowledgeModel
	}
	service.knowledgeMu.Lock()
	service.knowledgeEntries, service.knowledgeModel, service.knowledgeDims = entries, indexModel, dims
	service.knowledgeLoaded = true
	service.knowledgeMu.Unlock()
	return nil
}

// WarmKnowledgeVectors keeps the vector cache fresh: it runs once at startup
// and then re-checks periodically, picking up imports and recovering from
// temporary provider outages without a restart.
func (service *Service) WarmKnowledgeVectors(ctx context.Context) {
	if err := service.EnsureKnowledgeVectors(ctx); err != nil {
		slog.Warn("system knowledge vector warmup failed", "failureKind", ProviderFailureKindOf(err), "error", err)
	}
	ticker := time.NewTicker(vectorWarmupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := service.EnsureKnowledgeVectors(ctx); err != nil {
				slog.Warn("system knowledge vector refresh failed", "failureKind", ProviderFailureKindOf(err), "error", err)
			}
		}
	}
}
