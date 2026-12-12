package challenge_test

import (
	"context"
	"testing"

	"lure.local/server/internal/challenge"
	"lure.local/server/internal/database"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/model"
)

func createGeneratedChallenge(t *testing.T, store *database.Store, owner model.User, title string) model.Challenge {
	t.Helper()
	item := model.Challenge{OwnerID: owner.ID, SystemOwned: false}
	if err := store.ORM.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	revision := model.ChallengeRevision{
		ChallengeID: item.ID, Version: 1, Title: title, Description: "AI 生成练习", Category: "AI 生成",
		Type: model.ChallengeTypeDynamicContainer, Difficulty: "easy", Status: model.RevisionPublished,
		Image: "nginxinc/nginx-unprivileged:stable-alpine", ExposePort: 8080, RuntimeTemplate: deploymentplan.RuntimeStaticHTML,
	}
	if err := store.ORM.Create(&revision).Error; err != nil {
		t.Fatal(err)
	}
	asset := model.ChallengeRuntimeAsset{RevisionID: revision.ID, FileName: "index.html", Content: "<!doctype html><p>demo</p>", AccessMode: "private"}
	if err := store.ORM.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	if err := store.ORM.Model(&item).Update("current_revision_id", revision.ID).Error; err != nil {
		t.Fatal(err)
	}
	item.CurrentRevisionID = &revision.ID
	return item
}

func TestCatalogShowsGeneratedQuestionsToStudentsAndProtectsOwnership(t *testing.T) {
	store := database.NewTestStore(t)
	owner := database.MustCreateUser(t, store.ORM, "catalog_owner", model.RoleTeacher)
	other := database.MustCreateUser(t, store.ORM, "catalog_other", model.RoleTeacher)
	student := database.MustCreateUser(t, store.ORM, "catalog_student", model.RoleStudent)
	service := challenge.NewService(store.ORM)
	generated := createGeneratedChallenge(t, store, owner, "学生可见 AI 题")
	builtIn := model.Challenge{OwnerID: owner.ID, SystemOwned: true, Code: "protected-test"}
	if err := store.ORM.Create(&builtIn).Error; err != nil {
		t.Fatal(err)
	}
	if err := service.Delete(context.Background(), owner, builtIn.ID); err != challenge.ErrForbidden {
		t.Fatalf("built-in delete error = %v, want forbidden", err)
	}

	studentItems, err := service.List(context.Background(), student)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range studentItems {
		if item.ID == generated.ID {
			found = item.Visibility == "public" && !item.Owned
		}
	}
	if !found {
		t.Fatalf("student catalog did not include generated challenge: %#v", studentItems)
	}
	if _, err := service.Get(context.Background(), student, generated.ID); err != nil {
		t.Fatalf("student get generated challenge: %v", err)
	}
	if _, err := service.Get(context.Background(), other, generated.ID); err != challenge.ErrNotFound {
		t.Fatalf("other teacher get error = %v, want not found", err)
	}
	if err := service.Delete(context.Background(), other, generated.ID); err != challenge.ErrForbidden {
		t.Fatalf("other teacher delete error = %v, want forbidden", err)
	}
	if err := service.Delete(context.Background(), owner, generated.ID); err != nil {
		t.Fatalf("owner delete: %v", err)
	}
	if _, err := service.Get(context.Background(), student, generated.ID); err != challenge.ErrNotFound {
		t.Fatalf("deleted challenge get error = %v, want not found", err)
	}
}

func TestStudentPersonalQuestionIsVisibleOnlyToItsOwner(t *testing.T) {
	store := database.NewTestStore(t)
	owner := database.MustCreateUser(t, store.ORM, "personal_owner", model.RoleStudent)
	other := database.MustCreateUser(t, store.ORM, "personal_other", model.RoleStudent)
	service := challenge.NewService(store.ORM)
	personal := createGeneratedChallenge(t, store, owner, "我的 SQL 注入补强题")
	if err := store.ORM.Model(&personal).Update("visibility", model.ChallengeVisibilityPersonal).Error; err != nil {
		t.Fatal(err)
	}
	personal.Visibility = model.ChallengeVisibilityPersonal

	ownerItems, err := service.List(context.Background(), owner)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range ownerItems {
		if item.ID == personal.ID {
			found = item.Visibility == model.ChallengeVisibilityPersonal && item.Owned
		}
	}
	if !found {
		t.Fatalf("owner catalog did not include personal question: %#v", ownerItems)
	}
	if _, err := service.Get(context.Background(), owner, personal.ID); err != nil {
		t.Fatalf("owner get personal question: %v", err)
	}
	if _, err := service.Get(context.Background(), other, personal.ID); err != challenge.ErrNotFound {
		t.Fatalf("other student get error = %v, want not found", err)
	}
}

func TestDeleteGeneratedQuestionBlocksTrainingReference(t *testing.T) {
	store := database.NewTestStore(t)
	owner := database.MustCreateUser(t, store.ORM, "delete_owner", model.RoleTeacher)
	service := challenge.NewService(store.ORM)
	generated := createGeneratedChallenge(t, store, owner, "题单引用题")
	class := database.MustCreateClass(t, store.ORM, owner.ID, "测试班", "")
	training := database.MustCreateTraining(t, store.ORM, owner.ID, class.ID, "题单", nil, nil, model.TrainingDraft)
	database.MustAddTrainingChallenge(t, store.ORM, training.ID, *generated.CurrentRevisionID, 100, 1)
	if err := service.Delete(context.Background(), owner, generated.ID); err != challenge.ErrConflict {
		t.Fatalf("delete referenced challenge error = %v, want conflict", err)
	}
}
