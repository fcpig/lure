package instances

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"lure.local/server/internal/arena"
	"lure.local/server/internal/challengeasset"
	"lure.local/server/internal/challengeruntime"
	"lure.local/server/internal/config"
	"lure.local/server/internal/database"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

type stubAttachmentStore struct {
	contents []byte
	err      error
}

func (store stubAttachmentStore) Open(context.Context, string) (challengeasset.Object, error) {
	if store.err != nil {
		return challengeasset.Object{}, store.err
	}
	return challengeasset.Object{
		Body: io.NopCloser(bytes.NewReader(store.contents)), Size: int64(len(store.contents)), ContentType: "text/plain",
	}, nil
}

type stubProvider struct {
	createErr error
	onCreate  func(context.Context, arena.InstanceSpec) error
	deleteErr error
	created   []arena.InstanceSpec
	deleted   []string
	onDelete  func(ref string)
	inspect   func(ref string) (arena.InstanceHandle, error)
	proxyCall *arena.HTTPRequest
}

func (p *stubProvider) Name() string                                  { return "memory" }
func (p *stubProvider) ReferenceForInstance(instanceID string) string { return "ref-" + instanceID }
func (p *stubProvider) Create(ctx context.Context, spec arena.InstanceSpec) (arena.InstanceHandle, error) {
	if p.onCreate != nil {
		if err := p.onCreate(ctx, spec); err != nil {
			return arena.InstanceHandle{}, err
		}
	}
	if p.createErr != nil {
		return arena.InstanceHandle{}, p.createErr
	}
	p.created = append(p.created, spec)
	now := time.Now().UTC()
	return arena.InstanceHandle{
		ID: spec.ID, ProviderRef: "ref-" + spec.ID, Status: "running",
		EntryURL: "127.0.0.1:34000", StartedAt: now, ExpiresAt: now.Add(spec.Lifetime),
	}, nil
}
func (p *stubProvider) Inspect(_ context.Context, ref string) (arena.InstanceHandle, error) {
	if p.inspect != nil {
		return p.inspect(ref)
	}
	return arena.InstanceHandle{ID: ref, ProviderRef: ref, Status: "running"}, nil
}
func (p *stubProvider) Delete(_ context.Context, ref string) error {
	if p.onDelete != nil {
		p.onDelete(ref)
	}
	p.deleted = append(p.deleted, ref)
	return p.deleteErr
}
func (p *stubProvider) Health(context.Context) error { return nil }
func (p *stubProvider) ProxyHTTP(_ context.Context, _ string, request arena.HTTPRequest) (arena.HTTPResponse, error) {
	p.proxyCall = &request
	return arena.HTTPResponse{StatusCode: 200, ContentType: "text/html; charset=utf-8", Body: []byte("<p>dynamic page</p>")}, nil
}

type env struct {
	service  *Service
	provider *stubProvider
	store    *database.Store
	student  model.User
	other    model.User
	teacher  model.User
	tcID     string
	revision model.ChallengeRevision
}

func setup(t *testing.T, challengeType string) env {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared&_pragma=foreign_keys(1)", strings.ReplaceAll(t.Name(), "/", "_"))
	store, err := database.Open(config.DatabaseConfig{Driver: "sqlite", DSN: dsn})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	teacher := model.User{Username: "t", Email: "t@e.com", PasswordHash: "x", Role: model.RoleTeacher}
	student := model.User{Username: "s", Email: "s@e.com", PasswordHash: "x", Role: model.RoleStudent}
	other := model.User{Username: "o", Email: "o@e.com", PasswordHash: "x", Role: model.RoleStudent}
	for _, u := range []*model.User{&teacher, &student, &other} {
		if err := store.ORM.Create(u).Error; err != nil {
			t.Fatalf("user: %v", err)
		}
	}
	class := model.Class{Name: "c", OwnerID: teacher.ID}
	store.ORM.Create(&class)
	store.ORM.Create(&model.ClassMembership{ClassID: class.ID, UserID: student.ID, Role: model.RoleStudent})
	challengeItem := model.Challenge{OwnerID: teacher.ID}
	store.ORM.Create(&challengeItem)
	revision := model.ChallengeRevision{
		ChallengeID: challengeItem.ID, Version: 1, Title: "t", Description: "d", Category: "Web",
		Type: challengeType, Difficulty: "easy", Status: model.RevisionPublished,
		Image: "lure/demo:1.0", ExposePort: 80,
	}
	if challengeType == model.ChallengeTypeDynamicContainer {
		revision.RuntimeTemplate = deploymentplan.RuntimeStaticHTML
	}
	if challengeType == model.ChallengeTypeStaticContainer {
		revision.FlagHash = flags.Hash("flag{static}")
	}
	store.ORM.Create(&revision)
	if challengeType == model.ChallengeTypeDynamicContainer {
		store.ORM.Create(&model.ChallengeRuntimeAsset{RevisionID: revision.ID, FileName: "index.html", Content: "<!doctype html><p>practice</p>", AccessMode: "private"})
	}
	store.ORM.Model(&challengeItem).Update("current_revision_id", revision.ID)
	training := model.Training{ClassID: class.ID, Title: "tr", Status: model.TrainingPublished}
	store.ORM.Create(&training)
	tc := model.TrainingChallenge{TrainingID: training.ID, ChallengeRevisionID: revision.ID, Position: 1}
	store.ORM.Create(&tc)

	provider := &stubProvider{}
	service := NewService(store.ORM, provider)
	return env{service: service, provider: provider, store: store, student: student, other: other, teacher: teacher, tcID: tc.ID, revision: revision}
}

func setupRunningAttachment(t *testing.T, store challengeasset.Store) (env, model.ArenaInstance) {
	t.Helper()
	e := setup(t, model.ChallengeTypeDynamicContainer)
	if err := e.store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", e.revision.ID).Updates(map[string]any{
		"runtime_template": deploymentplan.RuntimeFileDownload,
		"image":            "python:3.13-slim",
		"expose_port":      8080,
	}).Error; err != nil {
		t.Fatalf("configure attachment revision: %v", err)
	}
	digest := sha256.Sum256([]byte("data"))
	attachment := model.ChallengeAttachment{
		RevisionID: e.revision.ID, FileName: "evidence.txt", ContentType: "text/plain",
		SizeBytes: 4, SHA256: hex.EncodeToString(digest[:]), VerificationHash: strings.Repeat("b", 64), StoragePath: "catalog/v1/test/evidence.txt",
	}
	if err := e.store.ORM.Create(&attachment).Error; err != nil {
		t.Fatalf("create attachment metadata: %v", err)
	}
	instance := model.ArenaInstance{
		OwnerID: e.student.ID, ChallengeRevisionID: e.revision.ID,
		Provider: "memory", Status: model.InstanceRunning,
	}
	if err := e.store.ORM.Create(&instance).Error; err != nil {
		t.Fatalf("create running attachment instance: %v", err)
	}
	e.service.SetAttachmentStore(store)
	return e, instance
}

func TestCreateFileDownloadInstanceWithoutVerificationStep(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	if err := e.store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", e.revision.ID).Updates(map[string]any{
		"runtime_template": deploymentplan.RuntimeFileDownload,
		"image":            "python:3.13-slim",
		"expose_port":      8080,
	}).Error; err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("data"))
	attachment := model.ChallengeAttachment{
		RevisionID: e.revision.ID, FileName: "evidence.txt", ContentType: "text/plain",
		SizeBytes: 4, SHA256: hex.EncodeToString(digest[:]), StoragePath: "catalog/v1/test/evidence.txt",
	}
	if err := e.store.ORM.Create(&attachment).Error; err != nil {
		t.Fatal(err)
	}

	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil || view.Status != model.InstanceRunning || len(e.provider.created) != 1 {
		t.Fatalf("create file download instance: view=%#v created=%d err=%v", view, len(e.provider.created), err)
	}
	spec := e.provider.created[0]
	if spec.RuntimeTemplate != deploymentplan.RuntimeFileDownload || spec.AssetFileName != "manifest.json" {
		t.Fatalf("unexpected file runtime spec: %#v", spec)
	}
	var manifest fileDownloadManifest
	if err := json.Unmarshal([]byte(spec.AssetContent), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.FileName != attachment.FileName || manifest.VerificationHash != "" || !strings.Contains(manifest.Task, "回到题目页提交") {
		t.Fatalf("unexpected direct-flag download manifest: %#v", manifest)
	}
}

func TestOpenAttachmentDoesNotCountFailedStorageRead(t *testing.T) {
	e, instance := setupRunningAttachment(t, stubAttachmentStore{err: errors.New("object storage timeout")})
	_, err := e.service.OpenAttachment(context.Background(), e.student, instance.ID)
	if !errors.Is(err, ErrAttachmentUnavailable) {
		t.Fatalf("OpenAttachment error = %v, want ErrAttachmentUnavailable", err)
	}
	if !strings.Contains(err.Error(), "object storage timeout") {
		t.Fatalf("OpenAttachment error lost storage cause: %v", err)
	}
	if err := e.store.ORM.First(&instance, "id = ?", instance.ID).Error; err != nil {
		t.Fatalf("reload instance: %v", err)
	}
	if instance.AttachmentDownloads != 0 || instance.LastAttachmentDownloadAt != nil {
		t.Fatalf("failed storage read consumed download quota: %#v", instance)
	}
}

func TestOpenAttachmentCountsSuccessfulOpen(t *testing.T) {
	e, instance := setupRunningAttachment(t, stubAttachmentStore{contents: []byte("data")})
	download, err := e.service.OpenAttachment(context.Background(), e.student, instance.ID)
	if err != nil {
		t.Fatalf("OpenAttachment: %v", err)
	}
	_ = download.Body.Close()
	if err := e.store.ORM.First(&instance, "id = ?", instance.ID).Error; err != nil {
		t.Fatalf("reload instance: %v", err)
	}
	if instance.AttachmentDownloads != 1 || instance.LastAttachmentDownloadAt == nil {
		t.Fatalf("successful open did not consume one download: %#v", instance)
	}
}

func TestOpenStaticAttachmentReturnsVerifiedPublicAttachment(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticAttachment)
	payload := []byte("final_flag=flag{static-attachment}")
	digest := sha256.Sum256(payload)
	if err := e.store.ORM.Model(&model.Challenge{}).Where("id = ?", e.revision.ChallengeID).Update("visibility", model.ChallengeVisibilityPublic).Error; err != nil {
		t.Fatal(err)
	}
	attachment := model.ChallengeAttachment{
		RevisionID: e.revision.ID, FileName: "clue.txt", ContentType: "text/plain", SizeBytes: int64(len(payload)),
		SHA256: hex.EncodeToString(digest[:]), StoragePath: "catalog/v1/test/clue.txt",
	}
	if err := e.store.ORM.Create(&attachment).Error; err != nil {
		t.Fatal(err)
	}
	e.service.SetAttachmentStore(stubAttachmentStore{contents: payload})
	download, err := e.service.OpenStaticAttachment(context.Background(), e.student, e.revision.ID, "")
	if err != nil {
		t.Fatalf("OpenStaticAttachment: %v", err)
	}
	defer download.Body.Close()
	body, err := io.ReadAll(download.Body)
	if err != nil || string(body) != string(payload) || download.FileName != attachment.FileName {
		t.Fatalf("download=%q file=%q err=%v", body, download.FileName, err)
	}
}

func TestOpenStaticAttachmentAllowsAccessibleTrainingSnapshot(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticAttachment)
	payload := []byte("final_flag=flag{training-snapshot}")
	digest := sha256.Sum256(payload)
	attachment := model.ChallengeAttachment{
		RevisionID: e.revision.ID, FileName: "snapshot.txt", ContentType: "text/plain", SizeBytes: int64(len(payload)),
		SHA256: hex.EncodeToString(digest[:]), StoragePath: "catalog/v1/test/snapshot.txt",
	}
	if err := e.store.ORM.Create(&attachment).Error; err != nil {
		t.Fatal(err)
	}
	current := model.ChallengeRevision{
		ChallengeID: e.revision.ChallengeID, Version: 2, Title: "current", Description: "current", Category: "web",
		Type: model.ChallengeTypeURL, Difficulty: "easy", Status: model.RevisionPublished, AccessURL: "https://example.test/challenge",
	}
	if err := e.store.ORM.Create(&current).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.store.ORM.Model(&model.Challenge{}).Where("id = ?", e.revision.ChallengeID).Update("current_revision_id", current.ID).Error; err != nil {
		t.Fatal(err)
	}
	e.service.SetAttachmentStore(stubAttachmentStore{contents: payload})
	if _, err := e.service.OpenStaticAttachment(context.Background(), e.student, e.revision.ID, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("snapshot download without training scope error = %v, want not found", err)
	}
	download, err := e.service.OpenStaticAttachment(context.Background(), e.student, e.revision.ID, e.tcID)
	if err != nil {
		t.Fatalf("OpenStaticAttachment training snapshot: %v", err)
	}
	_ = download.Body.Close()
}

func TestOpenAttachmentRejectsContentWithWrongSHA256(t *testing.T) {
	e, instance := setupRunningAttachment(t, stubAttachmentStore{contents: []byte("evil")})
	_, err := e.service.OpenAttachment(context.Background(), e.student, instance.ID)
	if !errors.Is(err, ErrAttachmentUnavailable) {
		t.Fatalf("OpenAttachment error = %v, want ErrAttachmentUnavailable", err)
	}
	if err := e.store.ORM.First(&instance, "id = ?", instance.ID).Error; err != nil {
		t.Fatalf("reload instance: %v", err)
	}
	if instance.AttachmentDownloads != 0 {
		t.Fatalf("integrity failure consumed download quota: %#v", instance)
	}
}

func TestCreateDynamicInstanceInjectsFlag(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if view.Status != model.InstanceRunning || view.EntryURL == "" {
		t.Fatalf("unexpected view: %#v", view)
	}
	if len(e.provider.created) != 1 {
		t.Fatalf("provider create calls = %d", len(e.provider.created))
	}
	flag := e.provider.created[0].Environment["LURE_FLAG"]
	if flag == "" {
		t.Fatal("dynamic flag not injected")
	}
	var progress model.StudentChallengeProgress
	if err := e.store.ORM.First(&progress, "student_id = ?", e.student.ID).Error; err != nil {
		t.Fatalf("progress: %v", err)
	}
	if progress.DynamicFlagHash != flags.Hash(flag) {
		t.Fatal("stored hash does not match injected flag")
	}
	if strings.Contains(progress.DynamicFlagHash, flag) || progress.DynamicFlagHash == flag {
		t.Fatal("plaintext flag must not equal stored hash")
	}
}

func TestCreateBasicWebInstanceKeepsFlagOutOfAIScenario(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	scenario := `{"schemaVersion":"1.0","template":"idor","title":"越权入门","background":"普通用户只应查看自己的资料。","task":"找到受保护的记录。","hint":"观察对象编号。","visibleLabel":"我的资料","hiddenLabel":"内部资料"}`
	if err := e.store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", e.revision.ID).Updates(map[string]any{
		"runtime_template": deploymentplan.RuntimeBasicWeb,
		"image":            "python:3.13-slim",
		"expose_port":      8080,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.store.ORM.Model(&model.ChallengeRuntimeAsset{}).Where("revision_id = ?", e.revision.ID).Updates(map[string]any{
		"file_name": challengeruntime.FileName,
		"content":   scenario,
	}).Error; err != nil {
		t.Fatal(err)
	}

	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create basic web instance: %v", err)
	}
	if len(e.provider.created) != 1 {
		t.Fatalf("provider create calls = %d", len(e.provider.created))
	}
	spec := e.provider.created[0]
	flag := spec.Environment["LURE_FLAG"]
	if spec.RuntimeTemplate != deploymentplan.RuntimeBasicWeb || spec.AssetFileName != challengeruntime.FileName || flag == "" {
		t.Fatalf("unexpected basic runtime spec: %#v", spec)
	}
	if strings.Contains(spec.AssetContent, flag) || strings.Contains(strings.ToLower(spec.AssetContent), "flag{") {
		t.Fatalf("AI scenario must not contain the per-student flag: %s", spec.AssetContent)
	}
	response, err := e.service.Proxy(context.Background(), e.student, view.ID, arena.HTTPRequest{Method: "GET", Path: "/profile", RawQuery: "id=1002"})
	if err != nil || !strings.Contains(string(response.Body), "dynamic page") || e.provider.proxyCall == nil || e.provider.proxyCall.Path != "/profile" {
		t.Fatalf("dynamic proxy was not wired through the authorized instance: response=%#v err=%v call=%#v", response, err, e.provider.proxyCall)
	}
	if _, err := e.service.Proxy(context.Background(), e.other, view.ID, arena.HTTPRequest{Method: "GET", Path: "/"}); err != ErrForbidden {
		t.Fatalf("other student proxy error = %v, want forbidden", err)
	}
}

func TestCreatePracticeInstanceStoresEphemeralFlagWithoutProgress(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	view, err := e.service.CreatePracticeInstance(context.Background(), e.student, e.revision.ChallengeID, e.revision.ID)
	if err != nil {
		t.Fatalf("create practice instance: %v", err)
	}
	if view.ProgressID != nil || view.Status != model.InstanceRunning {
		t.Fatalf("unexpected practice view: %#v", view)
	}
	if len(e.provider.created) != 1 || !strings.Contains(e.provider.created[0].StaticHTML, "Lure 完成码") {
		t.Fatalf("practice HTML did not receive the completion flag: %#v", e.provider.created)
	}
	flag := e.provider.created[0].Environment["LURE_FLAG"]
	var stored model.ArenaInstance
	if err := e.store.ORM.First(&stored, "id = ?", view.ID).Error; err != nil {
		t.Fatal(err)
	}
	if flag == "" || stored.DynamicFlagHash != flags.Hash(flag) || stored.DynamicFlagHash == flag {
		t.Fatalf("standalone flag was not stored safely: %#v", stored)
	}
	var progressCount int64
	if err := e.store.ORM.Model(&model.StudentChallengeProgress{}).Count(&progressCount).Error; err != nil || progressCount != 0 {
		t.Fatalf("standalone launch created progress: count=%d err=%v", progressCount, err)
	}
	reused, err := e.service.CreatePracticeInstance(context.Background(), e.student, e.revision.ChallengeID, e.revision.ID)
	if err != nil || reused.ID != view.ID || len(e.provider.created) != 1 {
		t.Fatalf("standalone launch was not safely reused: view=%#v err=%v creates=%d", reused, err, len(e.provider.created))
	}
}

func TestCreatePracticeInstanceRejectsNonPublicChallengeForUnrelatedStudent(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	if err := e.store.ORM.Model(&model.Challenge{}).
		Where("id = ?", e.revision.ChallengeID).
		Update("visibility", "private").Error; err != nil {
		t.Fatalf("make challenge private: %v", err)
	}

	if _, err := e.service.CreatePracticeInstance(context.Background(), e.student, e.revision.ChallengeID, e.revision.ID); err != ErrNotFound {
		t.Fatalf("private challenge error = %v, want ErrNotFound", err)
	}
	if len(e.provider.created) != 0 {
		t.Fatalf("private challenge launched %d provider instances", len(e.provider.created))
	}
}

func TestCreateTestInstanceStoresEphemeralFlagHash(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	view, err := e.service.CreateTestInstance(context.Background(), e.teacher, e.revision.ChallengeID, e.revision.ID)
	if err != nil {
		t.Fatalf("create teacher test instance: %v", err)
	}
	var stored model.ArenaInstance
	if err := e.store.ORM.First(&stored, "id = ?", view.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.DynamicFlagHash == "" {
		t.Fatal("teacher test instance did not retain a dynamic Flag hash")
	}
}

func TestCreateTestInstanceRunsCustomImageWithoutRuntimeAsset(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	if err := e.store.ORM.Where("revision_id = ?", e.revision.ID).Delete(&model.ChallengeRuntimeAsset{}).Error; err != nil {
		t.Fatalf("remove generated asset: %v", err)
	}
	if err := e.store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", e.revision.ID).Updates(map[string]any{
		"runtime_template": deploymentplan.RuntimeCustomImage,
		"image":            "registry.example.com/team/web@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"status":           model.RevisionDraft,
	}).Error; err != nil {
		t.Fatalf("configure custom image revision: %v", err)
	}
	view, err := e.service.CreateTestInstance(context.Background(), e.teacher, e.revision.ChallengeID, e.revision.ID)
	if err != nil {
		t.Fatalf("create custom image test instance: %v", err)
	}
	if view.EntryURL == "" {
		t.Fatalf("custom image test has no entry URL: %#v", view)
	}
	if len(e.provider.created) != 1 || e.provider.created[0].RuntimeTemplate != deploymentplan.RuntimeCustomImage {
		t.Fatalf("custom image spec = %#v", e.provider.created)
	}
	if flag := e.provider.created[0].Environment["LURE_FLAG"]; flag == "" || !flags.ValidFormat(flag) {
		t.Fatalf("custom image did not receive a per-instance LURE_FLAG: %#v", e.provider.created[0].Environment)
	}
}

func TestCreateTestInstanceAllowsAnyTeacherForSystemChallenge(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	otherTeacher := model.User{Username: "other-teacher", Email: "other-teacher@e.com", PasswordHash: "x", Role: model.RoleTeacher}
	if err := e.store.ORM.Create(&otherTeacher).Error; err != nil {
		t.Fatalf("create other teacher: %v", err)
	}
	if err := e.store.ORM.Model(&model.Challenge{}).
		Where("id = ?", e.revision.ChallengeID).
		Update("system_owned", true).Error; err != nil {
		t.Fatalf("mark system challenge: %v", err)
	}

	view, err := e.service.CreateTestInstance(context.Background(), otherTeacher, e.revision.ChallengeID, e.revision.ID)
	if err != nil {
		t.Fatalf("other teacher cannot test system challenge: %v", err)
	}
	if _, err := e.service.Get(context.Background(), otherTeacher, view.ID); err != nil {
		t.Fatalf("other teacher cannot inspect system challenge instance: %v", err)
	}
	if err := e.service.Destroy(context.Background(), otherTeacher, view.ID); err != nil {
		t.Fatalf("other teacher cannot close system challenge instance: %v", err)
	}
}

func TestCreateRejectsSecondActiveInstance(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	if _, err := e.service.Create(context.Background(), e.student, e.tcID); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if _, err := e.service.Create(context.Background(), e.student, e.tcID); err != ErrConflict {
		t.Fatalf("second create err = %v, want conflict", err)
	}
}

func TestCreateRejectsWhenGlobalCapacityReached(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	for index := 0; index < MaxActiveInstances; index++ {
		instance := model.ArenaInstance{
			OwnerID: e.student.ID, ChallengeRevisionID: e.revision.ID,
			Provider: "memory", Status: model.InstanceRunning,
		}
		if err := e.store.ORM.Create(&instance).Error; err != nil {
			t.Fatalf("create active instance %d: %v", index, err)
		}
	}
	if _, err := e.service.Create(context.Background(), e.student, e.tcID); !errors.Is(err, ErrCapacity) {
		t.Fatalf("create err = %v, want ErrCapacity", err)
	}
	if len(e.provider.created) != 0 {
		t.Fatalf("provider Create called despite capacity cap: %d", len(e.provider.created))
	}
}

func TestCreateFailureMarksInstanceFailed(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	e.provider.createErr = errors.New("image pull failed")
	if _, err := e.service.Create(context.Background(), e.student, e.tcID); err != ErrProvider {
		t.Fatalf("create err = %v, want provider", err)
	}
	var instance model.ArenaInstance
	if err := e.store.ORM.First(&instance, "owner_id = ?", e.student.ID).Error; err != nil {
		t.Fatalf("instance: %v", err)
	}
	if instance.Status != model.InstanceFailed {
		t.Fatalf("status = %s, want failed", instance.Status)
	}
	// A failed instance is not active, so a retry is allowed.
	e.provider.createErr = nil
	if _, err := e.service.Create(context.Background(), e.student, e.tcID); err != nil {
		t.Fatalf("retry after failure: %v", err)
	}
}

func TestTimedOutReservationCleansOnlyItsRecordedProviderRef(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	instance := model.ArenaInstance{
		OwnerID: e.student.ID, ChallengeRevisionID: e.revision.ID,
		Provider: "memory", Status: model.InstancePending,
	}
	if err := e.store.ORM.Create(&instance).Error; err != nil {
		t.Fatalf("create pending reservation: %v", err)
	}
	providerRef := e.provider.ReferenceForInstance(instance.ID)
	if err := e.store.ORM.Model(&instance).Updates(map[string]any{
		"provider_ref": providerRef,
		"created_at":   time.Now().UTC().Add(-3 * time.Minute),
	}).Error; err != nil {
		t.Fatalf("age pending reservation: %v", err)
	}

	if err := NewReconciler(e.service).Sweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(e.provider.deleted) != 1 || e.provider.deleted[0] != providerRef {
		t.Fatalf("cleanup targets = %v, want only %q", e.provider.deleted, providerRef)
	}
	if err := e.store.ORM.First(&instance, "id = ?", instance.ID).Error; err != nil {
		t.Fatalf("reload reservation: %v", err)
	}
	if instance.Status != model.InstanceFailed || instance.FailureCode != FailureReservationTimeout {
		t.Fatalf("timed-out reservation lost failure evidence: %#v", instance)
	}
}

func TestLaunchCompletesAfterRequestCancellation(t *testing.T) {
	tests := []struct {
		name   string
		launch func(env, context.Context) (View, error)
	}{
		{
			name: "training instance",
			launch: func(e env, ctx context.Context) (View, error) {
				return e.service.Create(ctx, e.student, e.tcID)
			},
		},
		{
			name: "standalone practice",
			launch: func(e env, ctx context.Context) (View, error) {
				return e.service.CreatePracticeInstance(ctx, e.student, e.revision.ChallengeID, e.revision.ID)
			},
		},
		{
			name: "teacher test",
			launch: func(e env, ctx context.Context) (View, error) {
				return e.service.CreateTestInstance(ctx, e.teacher, e.revision.ChallengeID, e.revision.ID)
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := setup(t, model.ChallengeTypeDynamicContainer)
			requestCtx, cancelRequest := context.WithCancel(context.Background())
			e.provider.onCreate = func(launchCtx context.Context, _ arena.InstanceSpec) error {
				cancelRequest()
				return launchCtx.Err()
			}

			view, err := test.launch(e, requestCtx)
			if err != nil {
				t.Fatalf("launch after request cancellation: %v", err)
			}
			if view.Status != model.InstanceRunning || len(e.provider.deleted) != 0 {
				t.Fatalf("launch was not finalized safely: view=%#v deleted=%v", view, e.provider.deleted)
			}
		})
	}
}

func TestCannotOperateOthersInstance(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := e.service.Get(context.Background(), e.other, view.ID); err != ErrForbidden {
		t.Fatalf("other get err = %v, want forbidden", err)
	}
	if err := e.service.Destroy(context.Background(), e.other, view.ID); err != ErrForbidden {
		t.Fatalf("other destroy err = %v, want forbidden", err)
	}
	// Owner destroys; provider ref is deleted.
	if err := e.service.Destroy(context.Background(), e.student, view.ID); err != nil {
		t.Fatalf("owner destroy: %v", err)
	}
	if len(e.provider.deleted) != 1 {
		t.Fatalf("provider delete calls = %d", len(e.provider.deleted))
	}
}

func TestTeacherCanListAndStopOwnChallengeInstances(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	items, err := e.service.TeacherRunningInstances(context.Background(), e.teacher)
	if err != nil {
		t.Fatalf("list running: %v", err)
	}
	if len(items) != 1 || items[0].ID != view.ID || items[0].StudentUsername != e.student.Username || items[0].ChallengeTitle != e.revision.Title || items[0].StartedAt == nil {
		t.Fatalf("unexpected running items: %#v", items)
	}
	if err := e.service.Destroy(context.Background(), e.teacher, view.ID); err != nil {
		t.Fatalf("teacher destroy: %v", err)
	}
	if len(e.provider.deleted) != 1 {
		t.Fatalf("provider delete calls = %d", len(e.provider.deleted))
	}
}

func TestReconcilerExpiresDatabaseOwnedInstance(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// Force the clock forward beyond the instance lifetime.
	future := time.Now().UTC().Add(3 * time.Hour)
	e.service.now = func() time.Time { return future }
	reconciler := NewReconciler(e.service)
	reconciler.service.now = func() time.Time { return future }
	if err := reconciler.Sweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	var instance model.ArenaInstance
	if err := e.store.ORM.First(&instance, "id = ?", view.ID).Error; err != nil {
		t.Fatalf("load: %v", err)
	}
	if instance.Status != model.InstanceExpired {
		t.Fatalf("status = %s, want expired", instance.Status)
	}
	if len(e.provider.deleted) != 1 || e.provider.deleted[0] != e.provider.ReferenceForInstance(view.ID) {
		t.Fatalf("unexpected cleanup targets: %v", e.provider.deleted)
	}
}

func TestReconcilerDoesNotDeleteExistingInstancesAtCapacity(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	for index := 0; index < MaxActiveInstances; index++ {
		ref := fmt.Sprintf("ref-capacity-%d", index)
		instance := model.ArenaInstance{
			OwnerID: e.student.ID, ChallengeRevisionID: e.revision.ID,
			Provider: "memory", ProviderRef: &ref, Status: model.InstanceRunning,
		}
		if err := e.store.ORM.Create(&instance).Error; err != nil {
			t.Fatalf("create active instance %d: %v", index, err)
		}
	}
	if err := NewReconciler(e.service).Sweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if len(e.provider.deleted) != 0 {
		t.Fatalf("capacity guard deleted existing containers: %v", e.provider.deleted)
	}
	var active int64
	if err := e.store.ORM.Model(&model.ArenaInstance{}).
		Where("status IN ?", []string{model.InstancePending, model.InstanceRunning, model.InstanceDeleting, model.InstanceCleanupFailed}).
		Count(&active).Error; err != nil {
		t.Fatalf("count active instances: %v", err)
	}
	if active != MaxActiveInstances {
		t.Fatalf("active instances after sweep = %d, want %d", active, MaxActiveInstances)
	}
}

// TestSweepClosesRunningInstanceWhoseContainerDied covers the liveness
// reconciliation: a running instance whose container exited or was removed
// outside Lure is closed on the next sweep instead of surviving until expiry.
func TestSweepClosesRunningInstanceWhoseContainerDied(t *testing.T) {
	for name, result := range map[string]func(string) (arena.InstanceHandle, error){
		"exited": func(string) (arena.InstanceHandle, error) {
			return arena.InstanceHandle{Status: "failed"}, nil
		},
		"removed": func(string) (arena.InstanceHandle, error) {
			return arena.InstanceHandle{}, arena.ErrNotFound
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, model.ChallengeTypeStaticContainer)
			view, err := e.service.Create(context.Background(), e.student, e.tcID)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			e.provider.inspect = result

			if err := NewReconciler(e.service).Sweep(context.Background()); err != nil {
				t.Fatalf("sweep: %v", err)
			}
			var instance model.ArenaInstance
			if err := e.store.ORM.First(&instance, "id = ?", view.ID).Error; err != nil {
				t.Fatalf("load: %v", err)
			}
			if instance.Status != model.InstanceFailed {
				t.Fatalf("status = %s, want failed", instance.Status)
			}
			if instance.CleanupReason != "runtime_lost" || instance.FailureCode != FailureRuntimeLost {
				t.Fatalf("runtime loss evidence not preserved: %#v", instance)
			}
			var deletedContainer bool
			if instance.ProviderRef != nil {
				for _, ref := range e.provider.deleted {
					if ref == *instance.ProviderRef {
						deletedContainer = true
					}
				}
			}
			if !deletedContainer {
				t.Fatalf("container of lost instance was not deleted: %v", e.provider.deleted)
			}
		})
	}
}

// TestSweepKeepsRunningInstanceWithHealthyContainer guards the opposite side:
// a live container or a transient provider error must not close the instance.
func TestSweepKeepsRunningInstanceWithHealthyContainer(t *testing.T) {
	for name, result := range map[string]func(string) (arena.InstanceHandle, error){
		"running": func(string) (arena.InstanceHandle, error) {
			return arena.InstanceHandle{Status: "running"}, nil
		},
		"transient": func(string) (arena.InstanceHandle, error) {
			return arena.InstanceHandle{}, errors.New("kubernetes api unavailable")
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t, model.ChallengeTypeStaticContainer)
			view, err := e.service.Create(context.Background(), e.student, e.tcID)
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			e.provider.inspect = result

			if err := NewReconciler(e.service).Sweep(context.Background()); err != nil {
				t.Fatalf("sweep: %v", err)
			}
			var instance model.ArenaInstance
			if err := e.store.ORM.First(&instance, "id = ?", view.ID).Error; err != nil {
				t.Fatalf("load: %v", err)
			}
			if instance.Status != model.InstanceRunning {
				t.Fatalf("status = %s, want running", instance.Status)
			}
		})
	}
}

// TestSweepClaimsRowBeforeDeletingContainer pins the ordering that makes the
// expiry sweep safe against a concurrent renew: the row must already be
// claimed when the container is torn down. If the container went first, a
// renew landing in between would report success and then lose its container.
func TestSweepClaimsRowBeforeDeletingContainer(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	statusAtDelete := ""
	e.provider.onDelete = func(string) {
		var instance model.ArenaInstance
		if err := e.store.ORM.First(&instance, "id = ?", view.ID).Error; err == nil {
			statusAtDelete = instance.Status
		}
	}

	future := time.Now().UTC().Add(3 * time.Hour)
	e.service.now = func() time.Time { return future }
	reconciler := NewReconciler(e.service)
	if err := reconciler.Sweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if statusAtDelete != model.InstanceDeleting {
		t.Fatalf("row was %q when its container was deleted, want deleting", statusAtDelete)
	}
}

// TestSweepSkipsInstanceRenewedMidSweep covers the other side of that race.
// A sweep works from a snapshot, so an instance can be renewed after it was
// selected but before it is processed. Here that renew is driven from the
// teardown of the first instance in the same pass, and the renewed one must
// keep both its running status and its container.
func TestSweepSkipsInstanceRenewedMidSweep(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	studentView, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create student instance: %v", err)
	}
	teacherView, err := e.service.CreateTestInstance(context.Background(), e.teacher, e.revision.ChallengeID, e.revision.ID)
	if err != nil {
		t.Fatalf("create test instance: %v", err)
	}
	// Both instances are now overdue and will land in the same snapshot.
	past := time.Now().UTC().Add(-time.Minute)
	if err := e.store.ORM.Model(&model.ArenaInstance{}).
		Where("status = ?", model.InstanceRunning).Update("expires_at", past).Error; err != nil {
		t.Fatalf("age instances: %v", err)
	}

	candidates := []struct {
		id    string
		owner model.User
	}{{studentView.ID, e.student}, {teacherView.ID, e.teacher}}
	renewedID := ""
	// Renew whichever instance the sweep has not reached yet, at the moment
	// the first one's container is torn down.
	e.provider.onDelete = func(string) {
		if renewedID != "" {
			return
		}
		for _, candidate := range candidates {
			var instance model.ArenaInstance
			if err := e.store.ORM.First(&instance, "id = ?", candidate.id).Error; err != nil {
				continue
			}
			if instance.Status != model.InstanceRunning {
				continue
			}
			if _, err := e.service.Renew(context.Background(), candidate.owner, candidate.id); err != nil {
				t.Errorf("renew during sweep: %v", err)
				return
			}
			renewedID = candidate.id
			return
		}
	}

	if err := NewReconciler(e.service).Sweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if renewedID == "" {
		t.Fatal("no instance was renewed mid-sweep; the race was not exercised")
	}

	var renewed model.ArenaInstance
	if err := e.store.ORM.First(&renewed, "id = ?", renewedID).Error; err != nil {
		t.Fatalf("load renewed: %v", err)
	}
	if renewed.Status != model.InstanceRunning {
		t.Fatalf("status = %s, want running: the sweep clobbered a successful renew", renewed.Status)
	}
	for _, ref := range e.provider.deleted {
		if renewed.ProviderRef != nil && ref == *renewed.ProviderRef {
			t.Fatal("renewed instance had its container deleted")
		}
	}
}

// TestSpecFallsBackToSafeResourceLimits guards against handing Kubernetes a
// zero CPU or memory limit, which it reads as "unlimited".
func TestSpecFallsBackToSafeResourceLimits(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	if e.revision.CPUDeciCores != 0 || e.revision.MemoryMB != 0 {
		t.Fatalf("fixture should leave limits unset, got cpu=%d memory=%d", e.revision.CPUDeciCores, e.revision.MemoryMB)
	}
	if _, err := e.service.Create(context.Background(), e.student, e.tcID); err != nil {
		t.Fatalf("create: %v", err)
	}
	spec := e.provider.created[0]
	if spec.CPUDeciCores != 1 {
		t.Errorf("cpu = %d, want safe fallback tier 1", spec.CPUDeciCores)
	}
	if spec.MemoryMB != 128 {
		t.Errorf("memory = %d, want safe fallback 128", spec.MemoryMB)
	}
}

// TestSpecPrefersRevisionResourceLimits keeps the documented precedence: a
// challenge version's own limits win over the system defaults.
func TestSpecPrefersRevisionResourceLimits(t *testing.T) {
	e := setup(t, model.ChallengeTypeDynamicContainer)
	if err := e.store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", e.revision.ID).
		Updates(map[string]any{"cpu_deci_cores": 20, "memory_mb": 1024}).Error; err != nil {
		t.Fatalf("set revision limits: %v", err)
	}
	if _, err := e.service.Create(context.Background(), e.student, e.tcID); err != nil {
		t.Fatalf("create: %v", err)
	}
	spec := e.provider.created[0]
	if spec.CPUDeciCores != 5 || spec.MemoryMB != 512 {
		t.Fatalf("spec cpu=%d memory=%d, want supported maximum 5/512", spec.CPUDeciCores, spec.MemoryMB)
	}
}

// TestRenewImmediatelyExtendsFromCurrentExpiry pins renewal semantics on
// coarse clocks where creation and renewal may observe the same timestamp.
func TestRenewImmediatelyExtendsFromCurrentExpiry(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if view.StartedAt == nil || view.ExpiresAt == nil {
		t.Fatalf("created instance missing timestamps: %#v", view)
	}

	e.service.now = func() time.Time { return *view.StartedAt }
	renewed, err := e.service.Renew(context.Background(), e.student, view.ID)
	if err != nil {
		t.Fatalf("immediate renew: %v", err)
	}
	want := view.StartedAt.Add(78 * time.Minute)
	if renewed.ExpiresAt == nil || !renewed.ExpiresAt.Equal(want) {
		t.Fatalf("renewed expiry = %v, want %v", renewed.ExpiresAt, want)
	}
}

func TestDifficultySelectsBoundedLifetime(t *testing.T) {
	t.Run("easy", func(t *testing.T) {
		e := setup(t, model.ChallengeTypeStaticContainer)
		if _, err := e.service.Create(context.Background(), e.student, e.tcID); err != nil {
			t.Fatalf("create easy: %v", err)
		}
		if got := e.provider.created[0].Lifetime; got != 39*time.Minute {
			t.Fatalf("easy lifetime = %v, want 39m", got)
		}
	})
	t.Run("hard", func(t *testing.T) {
		e := setup(t, model.ChallengeTypeStaticContainer)
		if err := e.store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", e.revision.ID).Update("difficulty", "hard").Error; err != nil {
			t.Fatalf("set hard difficulty: %v", err)
		}
		if _, err := e.service.Create(context.Background(), e.student, e.tcID); err != nil {
			t.Fatalf("create hard: %v", err)
		}
		if got := e.provider.created[0].Lifetime; got != 89*time.Minute {
			t.Fatalf("hard lifetime = %v, want 89m", got)
		}
	})
}

func TestCleanupFailureStaysRetryable(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	e.provider.deleteErr = errors.New("temporary Kubernetes outage")
	if err := e.service.Destroy(context.Background(), e.student, view.ID); err != ErrProvider {
		t.Fatalf("destroy error = %v, want provider failure", err)
	}
	var instance model.ArenaInstance
	if err := e.store.ORM.First(&instance, "id = ?", view.ID).Error; err != nil {
		t.Fatalf("load failed cleanup: %v", err)
	}
	if instance.Status != model.InstanceCleanupFailed || instance.FailureCode != FailureCleanupProvider {
		t.Fatalf("failed cleanup is not retryable/visible: %#v", instance)
	}
	e.provider.deleteErr = nil
	if err := NewReconciler(e.service).Sweep(context.Background()); err != nil {
		t.Fatalf("retry sweep: %v", err)
	}
	if err := e.store.ORM.First(&instance, "id = ?", view.ID).Error; err != nil {
		t.Fatalf("reload cleaned instance: %v", err)
	}
	if instance.Status != model.InstanceDestroyed || instance.FailureCode != "" {
		t.Fatalf("cleanup retry did not finish: %#v", instance)
	}
}

func TestDestroyIsIdempotentWhenPagehideRacesWithManualClose(t *testing.T) {
	e := setup(t, model.ChallengeTypeStaticContainer)
	view, err := e.service.Create(context.Background(), e.student, e.tcID)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := e.service.Destroy(context.Background(), e.student, view.ID); err != nil {
		t.Fatalf("first destroy: %v", err)
	}
	if err := e.service.Destroy(context.Background(), e.student, view.ID); err != nil {
		t.Fatalf("second destroy: %v", err)
	}
	if len(e.provider.deleted) != 1 {
		t.Fatalf("provider delete calls = %d, want 1", len(e.provider.deleted))
	}
	var instance model.ArenaInstance
	if err := e.store.ORM.First(&instance, "id = ?", view.ID).Error; err != nil {
		t.Fatalf("reload instance: %v", err)
	}
	if instance.Status != model.InstanceDestroyed {
		t.Fatalf("status = %q, want destroyed", instance.Status)
	}
}
