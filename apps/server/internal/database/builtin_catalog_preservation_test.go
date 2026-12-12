package database

import (
	"testing"
	"time"

	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

func TestInstallBuiltInCatalogPreservesHistoricalProgress(t *testing.T) {
	store := NewTestStore(t)
	teacher := MustCreateUser(t, store.ORM, "history_teacher", model.RoleTeacher)
	student := MustCreateUser(t, store.ORM, "history_student", model.RoleStudent)
	class := MustCreateClass(t, store.ORM, teacher.ID, "历史班级", "")
	MustAddClassMember(t, store.ORM, class.ID, student.ID)
	legacy := MustCreateChallenge(t, store.ORM, teacher.ID, "历史题目", "web")
	if err := store.ORM.Model(&legacy).Update("system_owned", false).Error; err != nil {
		t.Fatal(err)
	}
	revision := MustCreateRevision(t, store.ORM, legacy.ID, teacher.ID, "flag{old}", model.ChallengeTypeURL)
	training := MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "历史题单", nil, nil, model.TrainingPublished)
	link := MustAddTrainingChallenge(t, store.ORM, training.ID, revision.ID, 120, 1)
	solvedAt := time.Now().UTC()
	progress := model.StudentChallengeProgress{StudentID: student.ID, TrainingChallengeID: link.ID, Status: model.ProgressSolved, SolvedAt: &solvedAt}
	if err := store.ORM.Create(&progress).Error; err != nil {
		t.Fatal(err)
	}

	if err := installBuiltInCatalog(store.ORM); err != nil {
		t.Fatal(err)
	}
	var preserved model.StudentChallengeProgress
	if err := store.ORM.First(&preserved, "id = ?", progress.ID).Error; err != nil || preserved.Status != model.ProgressSolved || preserved.SolvedAt == nil || !preserved.SolvedAt.Equal(solvedAt) {
		t.Fatalf("historical progress was not preserved: %#v, err=%v", preserved, err)
	}
	var builtIns int64
	if err := store.ORM.Model(&model.Challenge{}).Where("system_owned = ?", true).Count(&builtIns).Error; err != nil || builtIns != int64(len(containerCatalogV3())) {
		t.Fatalf("built-in count=%d, err=%v", builtIns, err)
	}
}

func TestContainerCatalogUpgradeCreatesNewRevisionForBoundSnapshot(t *testing.T) {
	store := NewTestStore(t)
	teacher := MustCreateUser(t, store.ORM, "catalog_snapshot_teacher", model.RoleTeacher)
	class := MustCreateClass(t, store.ORM, teacher.ID, "题库快照班级", "")
	training := MustCreateTraining(t, store.ORM, teacher.ID, class.ID, "题库快照题单", nil, nil, model.TrainingPublished)

	var challenge model.Challenge
	if err := store.ORM.Where("code = ? AND system_owned = ?", "002", true).First(&challenge).Error; err != nil || challenge.CurrentRevisionID == nil {
		t.Fatalf("load catalog challenge: %#v err=%v", challenge, err)
	}
	oldRevisionID := *challenge.CurrentRevisionID
	if err := store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", oldRevisionID).Update("title", "历史题面快照").Error; err != nil {
		t.Fatal(err)
	}
	link := MustAddTrainingChallenge(t, store.ORM, training.ID, oldRevisionID, 100, 1)

	if err := installContainerCatalogV3(store.ORM); err != nil {
		t.Fatal(err)
	}
	if err := store.ORM.First(&challenge, "id = ?", challenge.ID).Error; err != nil || challenge.CurrentRevisionID == nil || *challenge.CurrentRevisionID == oldRevisionID {
		t.Fatalf("catalog did not publish a new current revision: %#v err=%v", challenge, err)
	}
	var oldRevision, currentRevision model.ChallengeRevision
	if err := store.ORM.First(&oldRevision, "id = ?", oldRevisionID).Error; err != nil || oldRevision.Title != "历史题面快照" {
		t.Fatalf("bound revision was rewritten: %#v err=%v", oldRevision, err)
	}
	expectedCurrentTitle := ""
	for _, item := range containerCatalogV3() {
		if item.code == "002" {
			expectedCurrentTitle = item.title
			break
		}
	}
	if err := store.ORM.First(&currentRevision, "id = ?", *challenge.CurrentRevisionID).Error; err != nil || currentRevision.Title != expectedCurrentTitle || currentRevision.Version <= oldRevision.Version {
		t.Fatalf("unexpected replacement revision: %#v err=%v", currentRevision, err)
	}
	var preserved model.TrainingChallenge
	if err := store.ORM.First(&preserved, "id = ?", link.ID).Error; err != nil || preserved.ChallengeRevisionID != oldRevisionID {
		t.Fatalf("training snapshot moved during catalog upgrade: %#v err=%v", preserved, err)
	}
}

func TestBuiltInCatalogUsesOneFinalFlagAndMatchesDeliveryData(t *testing.T) {
	store := NewTestStore(t)
	for _, expected := range containerCatalogV3() {
		var challenge model.Challenge
		if err := store.ORM.Where("code = ? AND system_owned = ?", expected.code, true).First(&challenge).Error; err != nil {
			t.Fatalf("challenge %s: %v", expected.code, err)
		}
		if challenge.CurrentRevisionID == nil {
			t.Fatalf("challenge %s has no current revision", expected.code)
		}
		var revision model.ChallengeRevision
		if err := store.ORM.First(&revision, "id = ?", *challenge.CurrentRevisionID).Error; err != nil {
			t.Fatalf("revision %s: %v", expected.code, err)
		}
		if revision.Title != expected.title || revision.Description != expected.description || revision.AccessURL != "" || revision.Status != expected.status {
			t.Fatalf("revision %s does not match delivery data: %#v", expected.code, revision)
		}
		var challengeFlags []model.ChallengeFlag
		if err := store.ORM.Where("revision_id = ?", revision.ID).Find(&challengeFlags).Error; err != nil {
			t.Fatal(err)
		}
		if expected.template == deploymentplan.RuntimeBasicWeb {
			if revision.Type != model.ChallengeTypeDynamicContainer || revision.RuntimeTemplate != deploymentplan.RuntimeBasicWeb || revision.Image != "python:3.13-slim" || revision.ExposePort != 8080 || len(challengeFlags) != 0 {
				t.Fatalf("challenge %s dynamic runtime mismatch: revision=%#v flags=%#v", expected.code, revision, challengeFlags)
			}
			var asset model.ChallengeRuntimeAsset
			if err := store.ORM.First(&asset, "revision_id = ?", revision.ID).Error; err != nil || asset.Content == "" || asset.FileName != "scenario.json" {
				t.Fatalf("challenge %s runtime asset=%#v err=%v", expected.code, asset, err)
			}
		} else if revision.Type != model.ChallengeTypeDynamicContainer || revision.RuntimeTemplate != deploymentplan.RuntimeFileDownload || revision.Image != "python:3.13-slim" || revision.ExposePort != 8080 || revision.Status != model.RevisionPublished || len(challengeFlags) != 1 || challengeFlags[0].AnswerHash != flags.Hash(expected.attachment.flag) {
			t.Fatalf("challenge %s attachment runtime mismatch: revision=%#v flags=%#v", expected.code, revision, challengeFlags)
		} else {
			var attachment model.ChallengeAttachment
			if err := store.ORM.First(&attachment, "revision_id = ?", revision.ID).Error; err != nil || attachment.FileName != expected.attachment.fileName || attachment.StoragePath != expected.attachment.storagePath || attachment.VerificationHash != "" {
				t.Fatalf("challenge %s attachment=%#v err=%v", expected.code, attachment, err)
			}
		}
		var guide model.ChallengeTeachingGuide
		if err := store.ORM.First(&guide, "revision_id = ?", revision.ID).Error; err != nil || guide.RecommendedSolution != expected.solution || guide.GuidanceSteps != expected.solution {
			t.Fatalf("challenge %s guide mismatch: %#v err=%v", expected.code, guide, err)
		}
	}
}

func TestRestoreAttachmentChallengeRuntimesUpgradesExistingRevisionInPlace(t *testing.T) {
	store := NewTestStore(t)
	teacher := MustCreateUser(t, store.ORM, "attachment_migration_teacher", model.RoleTeacher)
	challenge := MustCreateChallenge(t, store.ORM, teacher.ID, "待修复附件题", "forensics")
	revision := model.ChallengeRevision{
		ChallengeID: challenge.ID, Version: 1, Title: "待修复附件题", Description: "下载附件", Category: "forensics",
		Type: model.ChallengeTypeStaticAttachment, Difficulty: deploymentplan.DifficultyMedium, Status: model.RevisionPublished,
	}
	if err := store.ORM.Create(&revision).Error; err != nil {
		t.Fatal(err)
	}
	attachment := model.ChallengeAttachment{
		RevisionID: revision.ID, FileName: "evidence.txt", ContentType: "text/plain", SizeBytes: 4,
		SHA256: "3a6eb0790f39ac87c94f3856b2dd2c5d110e6811602261a9a923d3bb23adc8b7", StoragePath: "catalog/v1/test/evidence.txt",
	}
	if err := store.ORM.Create(&attachment).Error; err != nil {
		t.Fatal(err)
	}

	if err := restoreAttachmentChallengeRuntimes(store.ORM); err != nil {
		t.Fatal(err)
	}
	if err := store.ORM.First(&revision, "id = ?", revision.ID).Error; err != nil {
		t.Fatal(err)
	}
	if revision.Type != model.ChallengeTypeDynamicContainer || revision.RuntimeTemplate != deploymentplan.RuntimeFileDownload || revision.Image != "python:3.13-slim" || revision.ExposePort != 8080 || revision.CPUDeciCores != 2 || revision.MemoryMB != 256 || revision.StorageMB != 32 || revision.NetworkMode != deploymentplan.AccessPrivate {
		t.Fatalf("attachment revision was not restored to the fixed runtime: %#v", revision)
	}
}
