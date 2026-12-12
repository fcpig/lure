package database

import (
	"testing"

	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

func TestAdvancedCatalogMigrationPreservesExistingRevisions(t *testing.T) {
	store := NewTestStore(t)
	var existing []model.Challenge
	if err := store.ORM.Where("system_owned = ? AND code NOT IN ?", true, []string{"022", "023", "024"}).Find(&existing).Error; err != nil {
		t.Fatal(err)
	}
	if len(existing) != 14 {
		t.Fatalf("existing catalog count = %d, want 14", len(existing))
	}
	// A local edit on an existing draft must not be overwritten by this migration.
	if err := store.ORM.Model(&model.ChallengeRevision{}).Where("id = ?", *existing[0].CurrentRevisionID).Update("title", "保留现有题面").Error; err != nil {
		t.Fatal(err)
	}
	if err := installAdvancedContainerChallenges(store.ORM); err != nil {
		t.Fatal(err)
	}
	for _, before := range existing {
		var after model.Challenge
		if err := store.ORM.First(&after, "id = ?", before.ID).Error; err != nil || after.CurrentRevisionID == nil || *after.CurrentRevisionID != *before.CurrentRevisionID {
			t.Fatalf("existing challenge %s moved revisions: %v", before.Code, err)
		}
	}
	var preserved model.ChallengeRevision
	if err := store.ORM.First(&preserved, "id = ?", *existing[0].CurrentRevisionID).Error; err != nil || preserved.Title != "保留现有题面" {
		t.Fatalf("existing challenge content changed: %v", err)
	}
	for _, item := range containerCatalogV3() {
		if item.difficulty != "hard" {
			continue
		}
		var challenge model.Challenge
		if err := store.ORM.Where("system_owned = ? AND code = ?", true, item.code).First(&challenge).Error; err != nil || challenge.CurrentRevisionID == nil {
			t.Fatalf("missing new challenge %s: %v", item.code, err)
		}
		var revision model.ChallengeRevision
		if err := store.ORM.First(&revision, "id = ?", *challenge.CurrentRevisionID).Error; err != nil || revision.Difficulty != "hard" || revision.Status != model.RevisionPublished || revision.RuntimeTemplate != item.template {
			t.Fatalf("new challenge %s delivery mismatch: %v", item.code, err)
		}
		var answers []model.ChallengeFlag
		if err := store.ORM.Where("revision_id = ?", revision.ID).Find(&answers).Error; err != nil || len(answers) != 1 || !answers[0].Final || answers[0].AnswerHash != flags.Hash(item.attachment.flag) {
			t.Fatalf("new challenge %s must have one matching final answer: %v", item.code, err)
		}
		var attachment model.ChallengeAttachment
		if err := store.ORM.Where("revision_id = ?", revision.ID).First(&attachment).Error; err != nil || attachment.SHA256 != item.attachment.sha256 || attachment.StoragePath != item.attachment.storagePath || attachment.SizeBytes != item.attachment.sizeBytes {
			t.Fatalf("new challenge %s attachment mismatch: %v", item.code, err)
		}
	}
}
