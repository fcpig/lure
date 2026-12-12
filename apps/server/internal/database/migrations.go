package database

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/challengeruntime"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

type migration struct {
	version int
	name    string
	apply   func(*gorm.DB) error
}

var migrations = []migration{
	{version: 1, name: "phase one schema", apply: migratePhaseOneSchema},
	{version: 2, name: "remove legacy soft-deleted rows", apply: removeLegacySoftDeletedRows},
	{version: 3, name: "add learning evidence stream", apply: addLearningEvidenceStream},
	{version: 4, name: "replace learning events with revision guides and private challenge conversations", apply: addChallengeTeaching},
	{version: 5, name: "migrate legacy demo identities", apply: installFixedTestIdentities},
	{version: 6, name: "enforce relational integrity with sqlite foreign keys", apply: addForeignKeyConstraints},
	{version: 7, name: "replace legacy challenge catalog with sealos multi-flag schema", apply: installSealosChallengeSchema},
	{version: 8, name: "add user ability profile and general chat conversations", apply: addUserAbilityProfileAndChatConversations},
	{version: 9, name: "add system notifications", apply: addSystemNotifications},
	{version: 10, name: "add chat message image attachments", apply: addChatMessageImages},
	{version: 11, name: "simplify challenges to external links and move ai settings to env", apply: simplifyExternalChallenges},
	{version: 12, name: "replace teacher-authored challenge states with built-in catalog", apply: installBuiltInCatalog},
	{version: 13, name: "preserve historical learning data and identify the built-in catalog", apply: installBuiltInCatalog},
	{version: 14, name: "limit each student to one class", apply: addSingleClassStudentConstraint},
	{version: 15, name: "unify web and desktop ai conversation records", apply: unifyAIConversationRecords},
	{version: 16, name: "normalize built-in challenges to one final flag", apply: normalizeBuiltInChallengesToSingleFlag},
	{version: 17, name: "restore database-backed global ai configuration", apply: restoreDatabaseAIConfiguration},
	{version: 18, name: "enforce one final flag per challenge revision", apply: enforceSingleFlagPerRevision},
	{version: 19, name: "add and synchronize six beginner challenge deliveries", apply: addBeginnerChallengeDeliveries},
	{version: 20, name: "publish uploaded beginner challenge links", apply: publishUploadedBeginnerChallenges},
	{version: 21, name: "normalize ai request timeout to eighty seconds", apply: normalizeAIRequestTimeout},
	{version: 22, name: "add teacher rag knowledge sources and generated question drafts", apply: addTeacherAIQuestionAuthoring},
	{version: 23, name: "add bounded deployment plans to generated question drafts", apply: addQuestionDraftDeploymentPlans},
	{version: 24, name: "publish generated html as fixed-image arena challenges", apply: addGeneratedQuestionRuntimeAssets},
	{version: 25, name: "support standalone dynamic challenge attempts", apply: addStandaloneDynamicChallengeAttempts},
	{version: 26, name: "remove retired access-log receipt challenge", apply: removeAccessLogReceiptChallenge},
	{version: 27, name: "add audited runtime templates for dynamic challenges", apply: addAuditedChallengeRuntimeTemplates},
	{version: 28, name: "preserve existing custom image challenge runtimes", apply: preserveCustomImageChallengeRuntimes},
	{version: 29, name: "publish built-in idor with the audited basic web runtime", apply: publishBuiltInBasicIDORChallenge},
	{version: 30, name: "remove database-backed AI configuration", apply: removeDatabaseAIConfiguration},
	{version: 31, name: "replace concept judgment exercise with beginner python challenge", apply: replaceConceptJudgementWithPythonChallenge},
	{version: 32, name: "clarify beginner python challenge entry point", apply: publishBuiltInPythonChallenge},
	{version: 33, name: "add system chat knowledge sources and citations", apply: addSystemChatKnowledge},
	{version: 34, name: "link desktop guides to public challenge revisions", apply: addDesktopGuideChallengeRevisions},
	{version: 35, name: "add private student-generated practice questions", apply: addPersonalStudentQuestions},
	{version: 36, name: "retire legacy catalog without deleting learning history", apply: removeAllChallengesExceptPythonProfile},
	{version: 37, name: "simplify python profile learner copy", apply: refreshPythonProfileLearnerCopy},
	{version: 38, name: "install container catalog version three", apply: installContainerCatalogV3},
	{version: 39, name: "retire replaced request method and python profile challenges", apply: removeRetiredMethodAndPythonChallenges},
	{version: 40, name: "install replacement folded telegram and configuration challenges", apply: installContainerCatalogV3},
	{version: 41, name: "add maintained student learning profiles", apply: addMaintainedStudentProfiles},
	{version: 42, name: "add file challenge download and daily arena limits", apply: addFileChallengeLimits},
	{version: 43, name: "migrate catalog attachments to fixed download runtime", apply: migrateCatalogAttachmentsToFixedRuntime},
	{version: 44, name: "refresh maintained container catalog", apply: installContainerCatalogV3},
	{version: 45, name: "retire duplicate container catalog challenges", apply: retireDuplicateContainerChallenges},
	{version: 46, name: "add beginner image steganography challenge", apply: installContainerCatalogV3},
	{version: 47, name: "restore attachment challenges to fixed download containers", apply: restoreAttachmentChallengeRuntimes},
	{version: 48, name: "retire unsolvable image steganography challenge", apply: retireUnsolvableImageSteganographyChallenge},
	{version: 49, name: "declare allowed proxy methods for container challenges", apply: addChallengeProxyMethodDeclarations},
	{version: 49, name: "add guided solution steps to maintained catalog", apply: addGuidedSolutionSteps},
	{version: 50, name: "retire broken download center challenge", apply: retireBrokenDownloadCenterChallenge},
	{version: 51, name: "physically remove unused download center challenge", apply: physicallyRemoveUnusedDownloadCenterChallenge},
	{version: 52, name: "retire page clue challenge", apply: retirePageClueChallenge},
	{version: 53, name: "refine sql injection challenge guidance", apply: installContainerCatalogV3},
	{version: 54, name: "publish overlay bypass challenge", apply: installContainerCatalogV3},
	{version: 55, name: "link training knowledge points and standalone learning evidence", apply: addTrainingKnowledgeAndPracticeEvidence},
	{version: 56, name: "refine catalog hints and staged guidance", apply: installContainerCatalogV3},
	{version: 57, name: "increase overlay bypass challenge difficulty", apply: installContainerCatalogV3},
	{version: 58, name: "restore overlay bypass challenge to easy difficulty", apply: installContainerCatalogV3},
	{version: 59, name: "retire administrator login challenge", apply: retireAdministratorLoginChallenge},
	{version: 60, name: "remove challenge scoring", apply: removeChallengeScoring},
	{version: 61, name: "require successful custom image verification before publication", apply: addCustomImageVerification},
	{version: 62, name: "add three advanced offline catalog challenges", apply: installAdvancedContainerChallenges},
	{version: 63, name: "add singleton administrator and ai preset selection", apply: installAdminSchema},
}

// removeChallengeScoring permanently removes the obsolete per-question and
// per-progress score columns. Completion is now represented solely by status.
func removeChallengeScoring(db *gorm.DB) error {
	for _, target := range []struct {
		model  any
		column string
	}{
		{&model.TrainingChallenge{}, "score"},
		{&model.StudentChallengeProgress{}, "score"},
	} {
		if db.Migrator().HasColumn(target.model, target.column) {
			if err := db.Migrator().DropColumn(target.model, target.column); err != nil {
				return err
			}
		}
	}
	return nil
}

func addCustomImageVerification(db *gorm.DB) error {
	return db.AutoMigrate(&model.ChallengeRevision{})
}

func addTrainingKnowledgeAndPracticeEvidence(db *gorm.DB) error {
	return db.AutoMigrate(&model.Training{}, &model.TrainingChallenge{}, &model.StudentPracticeEvidence{})
}

// retirePageClueChallenge removes 001 from the active catalog while preserving
// revisions and learner records that may reference it.
func retirePageClueChallenge(db *gorm.DB) error {
	return db.Model(&model.Challenge{}).
		Where("code = ? AND system_owned = ?", "001", true).
		Update("current_revision_id", nil).Error
}

// retireAdministratorLoginChallenge removes 004 from the active catalog while
// preserving revisions and learner records that may reference it.
func retireAdministratorLoginChallenge(db *gorm.DB) error {
	return db.Model(&model.Challenge{}).
		Where("code = ? AND system_owned = ?", "004", true).
		Update("current_revision_id", nil).Error
}

// retireBrokenDownloadCenterChallenge removes 003 from the active catalog while
// preserving revisions and learner records that may reference it.
func retireBrokenDownloadCenterChallenge(db *gorm.DB) error {
	return db.Model(&model.Challenge{}).
		Where("code = ? AND system_owned = ?", "003", true).
		Update("current_revision_id", nil).Error
}

// physicallyRemoveUnusedDownloadCenterChallenge removes the retired challenge
// and its cascaded revision data when nothing in the learning history refers
// to it. If it has historical references, keep the previous safe retirement
// behavior so startup never breaks existing training data.
func physicallyRemoveUnusedDownloadCenterChallenge(db *gorm.DB) error {
	var challenge model.Challenge
	if err := db.Where("code = ? AND system_owned = ?", "003", true).First(&challenge).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}

	var revisionIDs []string
	if err := db.Model(&model.ChallengeRevision{}).
		Where("challenge_id = ?", challenge.ID).
		Pluck("id", &revisionIDs).Error; err != nil {
		return err
	}
	if len(revisionIDs) == 0 {
		return db.Delete(&challenge).Error
	}

	for _, query := range []struct {
		model any
		field string
	}{
		{model: &model.TrainingChallenge{}, field: "challenge_revision_id"},
		{model: &model.ArenaInstance{}, field: "challenge_revision_id"},
		{model: &model.ChallengeConversation{}, field: "revision_id"},
	} {
		var references int64
		if err := db.Model(query.model).Where(query.field+" IN ?", revisionIDs).Count(&references).Error; err != nil {
			return err
		}
		if references > 0 {
			return nil
		}
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&challenge).Update("current_revision_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(&challenge).Error
	})
}

func addGuidedSolutionSteps(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.ChallengeTeachingGuide{}); err != nil {
		return err
	}
	return installContainerCatalogV3(db)
}

// retireUnsolvableImageSteganographyChallenge removes 021 from the active
// catalog while retaining historical revisions and learner records.
func retireUnsolvableImageSteganographyChallenge(db *gorm.DB) error {
	return db.Model(&model.Challenge{}).
		Where("system_owned = ? AND code = ?", true, "021").
		Update("current_revision_id", nil).Error
}

// restoreAttachmentChallengeRuntimes repairs deployments that briefly exposed
// catalog files as direct downloads. Attachment questions still use the fixed,
// audited download container; only the file bytes are fetched from private OSS.
func restoreAttachmentChallengeRuntimes(db *gorm.DB) error {
	var revisions []model.ChallengeRevision
	if err := db.Where("type = ? AND EXISTS (SELECT 1 FROM challenge_attachments WHERE challenge_attachments.revision_id = challenge_revisions.id)", model.ChallengeTypeStaticAttachment).
		Find(&revisions).Error; err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		for _, revision := range revisions {
			plan := deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: revision.Difficulty})
			if err := tx.Model(&revision).Updates(map[string]any{
				"type":             model.ChallengeTypeDynamicContainer,
				"image":            "python:3.13-slim",
				"image_digest":     "",
				"runtime_template": deploymentplan.RuntimeFileDownload,
				"expose_port":      8080,
				"cpu_deci_cores":   plan.CPUDeciCores,
				"memory_mb":        plan.MemoryMB,
				"storage_mb":       32,
				"network_mode":     deploymentplan.AccessPrivate,
				"access_url":       "",
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// retireDuplicateContainerChallenges removes redundant entries from the
// active catalog without deleting revisions referenced by historical training.
func retireDuplicateContainerChallenges(db *gorm.DB) error {
	return db.Model(&model.Challenge{}).
		Where("system_owned = ? AND code IN ?", true, []string{"010", "013", "015", "018"}).
		Update("current_revision_id", nil).Error
}

func addFileChallengeLimits(db *gorm.DB) error {
	return db.AutoMigrate(&model.ArenaInstance{}, &model.StudentDailyArenaUsage{})
}

func migrateCatalogAttachmentsToFixedRuntime(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.ChallengeAttachment{}); err != nil {
		return err
	}
	return installContainerCatalogV3(db)
}

func addMaintainedStudentProfiles(db *gorm.DB) error {
	return db.AutoMigrate(&model.StudentLearningProfile{}, &model.AIReport{})
}

// refreshPythonProfileLearnerCopy applies the simplified student-facing text
// to existing databases as well as fresh installations.
func refreshPythonProfileLearnerCopy(db *gorm.DB) error {
	// Version 38 immediately installs the replacement catalog. Rewriting the
	// old current revision here would also rewrite training history bound to it.
	return nil
}

// removeAllChallengesExceptPythonProfile retires old system catalog entries by
// detaching their public current revision. Historical revisions and all rows
// bound to them remain valid learning records.
func removeAllChallengesExceptPythonProfile(db *gorm.DB) error {
	// Ensure a partially configured installation always retains the requested
	// built-in challenge before selecting the deletion boundary.
	if err := installBuiltInCatalog(db); err != nil {
		return err
	}
	return db.Model(&model.Challenge{}).
		Where("system_owned = ? AND code <> ?", true, "017").
		Update("current_revision_id", nil).Error
}

// removeRetiredMethodAndPythonChallenges temporarily retires the two entries
// that version 40 replaces. It never deletes their historical revisions.
func removeRetiredMethodAndPythonChallenges(db *gorm.DB) error {
	return db.Model(&model.Challenge{}).
		Where("system_owned = ? AND code IN ?", true, []string{"002", "017"}).
		Update("current_revision_id", nil).Error
}

func addPersonalStudentQuestions(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.Challenge{}); err != nil {
		return err
	}
	return db.Model(&model.Challenge{}).
		Where("visibility = '' OR visibility IS NULL").
		Update("visibility", model.ChallengeVisibilityPublic).Error
}

func addSystemChatKnowledge(db *gorm.DB) error {
	return db.AutoMigrate(&model.SystemKnowledgeSource{}, &model.ChatConversationMessage{})
}

func removeDatabaseAIConfiguration(db *gorm.DB) error {
	return db.Where("key IN ?", []string{"ai.enabled", "ai.api_base_url", "ai.api_key", "ai.model", "ai.timeout_seconds"}).Delete(&model.SystemSetting{}).Error
}

func replaceConceptJudgementWithPythonChallenge(db *gorm.DB) error {
	if err := deleteChallengeByTitle(db, "网络安全基础概念判断练习"); err != nil {
		return err
	}
	if err := installBuiltInCatalog(db); err != nil {
		return err
	}
	return publishBuiltInPythonChallenge(db)
}

func deleteChallengeByTitle(db *gorm.DB, title string) error {
	return db.Model(&model.Challenge{}).
		Where("system_owned = ? AND id IN (?)", true,
			db.Model(&model.ChallengeRevision{}).Select("challenge_id").Where("title = ?", title)).
		Update("current_revision_id", nil).Error
}

func publishBuiltInPythonChallenge(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var challenge model.Challenge
		if err := tx.Where("code = ? AND system_owned = ?", "017", true).First(&challenge).Error; err != nil {
			return err
		}
		if challenge.CurrentRevisionID == nil {
			return errors.New("built-in challenge 017 has no current revision")
		}
		var revision model.ChallengeRevision
		if err := tx.First(&revision, "id = ?", *challenge.CurrentRevisionID).Error; err != nil {
			return err
		}
		rawScenario := `{"schemaVersion":"1.0","template":"idor","title":"Python 入门：资料编号判断","background":"这是一个模拟资料页面，用于练习观察页面信息。","task":"请在页面中找到目标资料，并获取完成码。","hint":"先查看页面提供的内容和入口。","visibleLabel":"我的资料","hiddenLabel":"目标资料"}`
		scenario, _, err := challengeruntime.Normalize(rawScenario)
		if err != nil {
			return err
		}
		if err := tx.Model(&revision).Updates(map[string]any{
			"type": model.ChallengeTypeDynamicContainer, "status": model.RevisionPublished,
			"description": "在模拟资料页面中查找目标信息，找到完成码后提交。",
			"image":       "python:3.13-slim", "image_digest": "", "runtime_template": deploymentplan.RuntimeBasicWeb,
			"expose_port": 8080, "cpu_deci_cores": 1, "memory_mb": 128, "storage_mb": 32,
			"network_mode": deploymentplan.AccessPrivate, "access_url": "", "flag_hash": "",
		}).Error; err != nil {
			return err
		}
		if err := tx.Where("revision_id = ?", revision.ID).Delete(&model.ChallengeFlag{}).Error; err != nil {
			return err
		}
		var asset model.ChallengeRuntimeAsset
		err = tx.Where("revision_id = ?", revision.ID).First(&asset).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			asset = model.ChallengeRuntimeAsset{RevisionID: revision.ID}
			if err := tx.Create(&asset).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := tx.Model(&asset).Updates(map[string]any{"file_name": challengeruntime.FileName, "content": scenario, "access_mode": deploymentplan.AccessPrivate}).Error; err != nil {
			return err
		}
		return tx.Model(&model.ChallengeTeachingGuide{}).Where("revision_id = ?", revision.ID).Updates(map[string]any{
			"environment":         "学生启动后由平台创建隔离的短时 Python 动态环境，每次启动使用独立 Flag。",
			"learning_objectives": "理解 Python 接口返回数据与服务端资源归属校验的关系。",
			"reference_solution":  "先打开“查看我的资料”，记录地址中的资料编号；只将编号改为题面提示范围内的另一编号并重新访问；如果返回了不属于当前账号的资料，读取其中的完成码并提交最终 Flag。",
		}).Error
	})
}

func publishBuiltInBasicIDORChallenge(db *gorm.DB) error {
	// Historical migration 29 used to publish retired catalog entry 018. It
	// remains a no-op so fresh installations can replay the migration ledger.
	return nil
}

func addAuditedChallengeRuntimeTemplates(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.ChallengeRevision{}); err != nil {
		return err
	}
	return nil
}

func addChallengeProxyMethodDeclarations(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.ChallengeRevision{}); err != nil {
		return err
	}
	// Preserve the behavior of already reviewed running applications. New
	// custom images start read-only and must opt in to POST/REST methods.
	return db.Model(&model.ChallengeRevision{}).
		Where("type = ? AND runtime_template = ? AND (proxy_methods = '' OR proxy_methods IS NULL)", model.ChallengeTypeDynamicContainer, deploymentplan.RuntimeCustomImage).
		Update("proxy_methods", "GET,HEAD,POST").Error
}

func preserveCustomImageChallengeRuntimes(db *gorm.DB) error {
	return nil
}

func addStandaloneDynamicChallengeAttempts(db *gorm.DB) error {
	return db.AutoMigrate(&model.ArenaInstance{})
}

// removeAccessLogReceiptChallenge hides the retired built-in delivery while
// preserving revisions, training bindings, progress and submissions.
func removeAccessLogReceiptChallenge(db *gorm.DB) error {
	return db.Model(&model.Challenge{}).
		Where("code = ? AND system_owned = ? AND id IN (?)", "017", true,
			db.Model(&model.ChallengeRevision{}).Select("challenge_id").Where("title = ?", "访问日志里的回执")).
		Update("current_revision_id", nil).Error
}

func addGeneratedQuestionRuntimeAssets(db *gorm.DB) error {
	return db.AutoMigrate(&model.ChallengeRuntimeAsset{}, &model.AIQuestionDraft{})
}

func addQuestionDraftDeploymentPlans(db *gorm.DB) error {
	return db.AutoMigrate(&model.AIQuestionDraft{}, &model.ArenaInstance{})
}

func addTeacherAIQuestionAuthoring(db *gorm.DB) error {
	return db.AutoMigrate(&model.AIKnowledgeSource{}, &model.AIQuestionDraft{})
}

func normalizeAIRequestTimeout(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.User{}); err != nil {
		return err
	}
	return db.Model(&model.SystemSetting{}).Where("key = ?", "ai.timeout_seconds").Update("value", "80").Error
}

func publishUploadedBeginnerChallenges(db *gorm.DB) error {
	// Historical migration 20 used to publish retired external-link exercises.
	// It is intentionally a no-op for a container-only catalog.
	return nil
}

func enforceSingleFlagPerRevision(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var allFlags []model.ChallengeFlag
		if err := tx.Order("revision_id ASC, position DESC, created_at ASC").Find(&allFlags).Error; err != nil {
			return err
		}
		byRevision := make(map[string][]model.ChallengeFlag)
		for _, flag := range allFlags {
			byRevision[flag.RevisionID] = append(byRevision[flag.RevisionID], flag)
		}
		for revisionID, configured := range byRevision {
			keep := configured[0]
			for _, candidate := range configured {
				if candidate.Final && !keep.Final {
					keep = candidate
				}
			}
			if err := tx.Where("revision_id = ? AND id <> ?", revisionID, keep.ID).Delete(&model.ChallengeFlag{}).Error; err != nil {
				return err
			}
			if err := tx.Model(&keep).Updates(map[string]any{
				"code": "flag", "name": "最终 Flag", "description": "完成题目后提交的唯一 Flag。",
				"position": 1, "final": true,
			}).Error; err != nil {
				return err
			}
		}
		return tx.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_revision_single_flag ON challenge_flags(revision_id)").Error
	})
}

// addBeginnerChallengeDeliveries installs missing catalog rows and then
// normalizes every built-in snapshot. Existing deployments therefore receive
// the same metadata and private solution text as a fresh database.
func addBeginnerChallengeDeliveries(db *gorm.DB) error {
	if err := installBuiltInCatalog(db); err != nil {
		return err
	}
	return normalizeBuiltInChallengesToSingleFlag(db)
}

// restoreDatabaseAIConfiguration intentionally makes no data changes. Version
// 11 removed the legacy AI rows; fresh and upgraded databases already have
// system_settings, while AutoMigrate widens its value column for model URLs.
func restoreDatabaseAIConfiguration(db *gorm.DB) error {
	return db.AutoMigrate(&model.SystemSetting{})
}

func unifyAIConversationRecords(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.ChatConversation{}); err != nil {
		return err
	}
	return db.Model(&model.ChatConversation{}).Where("channel = '' OR channel IS NULL").Update("channel", model.ChatChannelWeb).Error
}

func addDesktopGuideChallengeRevisions(db *gorm.DB) error {
	return db.AutoMigrate(&model.ChatConversation{})
}

// addSingleClassStudentConstraint keeps the earliest membership if legacy data
// placed a student in multiple classes, then makes the rule durable at the
// database layer as well as in service logic.
func addSingleClassStudentConstraint(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`DELETE FROM class_memberships
			WHERE rowid NOT IN (SELECT MIN(rowid) FROM class_memberships GROUP BY user_id)`).Error; err != nil {
			return err
		}
		return tx.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_student_single_class ON class_memberships(user_id)").Error
	})
}

// installBuiltInCatalog adds the immutable system catalog without deleting
// historical questions, bindings, submissions or scores. Older versions of
// this migration reset the entire challenge domain, which made an application
// upgrade destroy learning history and break score/profile consistency.
func installBuiltInCatalog(db *gorm.DB) error {
	// SQLite rebuilds tables during AutoMigrate; run it before opening the data
	// transaction or the migrator's schema cursor can deadlock that transaction.
	if err := db.AutoMigrate(&model.Challenge{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var owner model.User
		if err := tx.Where("role = ? AND disabled = ?", model.RoleTeacher, false).Order("created_at ASC").First(&owner).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if err := tx.Where("username = ?", "system_catalog").First(&owner).Error; err != nil {
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				owner = model.User{Username: "system_catalog", Email: "system_catalog@lure.local", PasswordHash: "system-owned", Role: model.RoleTeacher, Disabled: true}
				if err := tx.Create(&owner).Error; err != nil {
					return err
				}
			}
		}
		for _, item := range builtInChallenges() {
			var challenge model.Challenge
			err := tx.Where("code = ? AND system_owned = ?", item.code, true).First(&challenge).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				// Version 12 in a short-lived development build created these same
				// three rows before the ownership marker existed. Adopt only an exact
				// title/code match; unrelated historical rows remain untouched.
				err = tx.Table("challenges").
					Select("challenges.*").
					Joins("JOIN challenge_revisions ON challenge_revisions.id = challenges.current_revision_id").
					Where("challenges.code = ? AND challenge_revisions.title = ?", item.code, item.title).
					First(&challenge).Error
				if err == nil {
					if err := tx.Model(&challenge).Updates(map[string]any{"system_owned": true, "owner_id": owner.ID}).Error; err != nil {
						return err
					}
					continue
				}
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				challenge = model.Challenge{Code: item.code, OwnerID: owner.ID, SystemOwned: true}
			} else if err != nil {
				return err
			} else {
				continue
			}
			if err := tx.Create(&challenge).Error; err != nil {
				return err
			}
			revision := model.ChallengeRevision{ChallengeID: challenge.ID, Version: 1, Title: item.title,
				Description: item.description, Category: item.category, Type: model.ChallengeTypeURL,
				Difficulty: item.difficulty, Status: challengeStatus(item), AccessURL: item.accessURL}
			if err := tx.Create(&revision).Error; err != nil {
				return err
			}
			entry := model.ChallengeFlag{RevisionID: revision.ID, Code: "flag", Name: "最终 Flag",
				Description: "完成题目后提交的唯一 Flag。", AnswerHash: flags.Hash(item.flag), Position: 1, Final: true}
			if err := tx.Create(&entry).Error; err != nil {
				return err
			}
			guide := model.ChallengeTeachingGuide{RevisionID: revision.ID, Principles: "通过可验证的安全现象建立分析结论。",
				LearningObjectives: "完成题目并理解对应的安全基础知识。", Environment: challengeEnvironment(item),
				KeyObservations: "先记录正常行为，再根据差异提出假设。", RecommendedSolution: item.solution,
				AlternativeSolutions: "可使用浏览器开发者工具或命令行工具交叉验证。", CommonPitfalls: "不要把猜测当作证据。",
				HintStrategy: "从当前观察出发给出下一项可验证动作。", ReferenceSolution: item.solution + "\n最终 Flag：" + item.flag}
			if err := tx.Create(&guide).Error; err != nil {
				return err
			}
			if err := tx.Model(&challenge).Update("current_revision_id", revision.ID).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

type builtInChallenge struct {
	code, title, description, category, difficulty, accessURL, flag, solution, runtimeTemplate string
}

func builtInChallenges() []builtInChallenge {
	return []builtInChallenge{
		{code: "017", title: "Python 入门：资料编号判断", category: "web", difficulty: "easy", flag: "flag{lure017_Py3N7xQ2}",
			description:     "在模拟资料页面中查找目标信息，找到完成码后提交。",
			solution:        "先打开“查看我的资料”，记录地址中的资料编号；只将编号改为题面提示范围内的另一编号并重新访问；如果返回了不属于当前账号的资料，读取其中的完成码并提交最终 Flag。",
			runtimeTemplate: deploymentplan.RuntimeBasicWeb},
	}
}

func challengeStatus(item builtInChallenge) string {
	if item.accessURL == "" && item.runtimeTemplate == "" {
		return model.RevisionDraft
	}
	return model.RevisionPublished
}

func challengeEnvironment(item builtInChallenge) string {
	if item.runtimeTemplate != "" {
		return "学生启动后由平台创建隔离的短时动态环境。"
	}
	if item.accessURL == "" {
		return "题目尚未部署；配置公网 HTTPS 地址后才能发布。"
	}
	return "题目入口：" + item.accessURL
}

// normalizeBuiltInChallengesToSingleFlag is deliberately a data migration,
// not just a new seed. Existing installations may contain the old checkpoint
// flags and generic teaching guides; they must converge on the same snapshot
// as a fresh database without discarding progress, scores or submissions.
func normalizeBuiltInChallengesToSingleFlag(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, item := range builtInChallenges() {
			var challenge model.Challenge
			if err := tx.Where("code = ? AND system_owned = ?", item.code, true).First(&challenge).Error; err != nil {
				return fmt.Errorf("load built-in challenge %s: %w", item.code, err)
			}
			if challenge.CurrentRevisionID == nil {
				return fmt.Errorf("built-in challenge %s has no current revision", item.code)
			}
			var revision model.ChallengeRevision
			if err := tx.First(&revision, "id = ?", *challenge.CurrentRevisionID).Error; err != nil {
				return fmt.Errorf("load built-in revision %s: %w", item.code, err)
			}
			if err := tx.Model(&revision).Updates(map[string]any{
				"title": item.title, "description": item.description, "category": item.category,
				"difficulty": item.difficulty, "type": model.ChallengeTypeURL, "status": challengeStatus(item),
				"access_url": item.accessURL, "flag_hash": "",
			}).Error; err != nil {
				return err
			}

			var existing []model.ChallengeFlag
			if err := tx.Where("revision_id = ?", revision.ID).Order("position ASC, created_at ASC").Find(&existing).Error; err != nil {
				return err
			}
			wantedHash := flags.Hash(item.flag)
			var keep *model.ChallengeFlag
			for index := range existing {
				if existing[index].AnswerHash == wantedHash {
					keep = &existing[index]
					break
				}
			}
			if keep == nil {
				if err := tx.Where("revision_id = ?", revision.ID).Delete(&model.ChallengeFlag{}).Error; err != nil {
					return err
				}
				created := model.ChallengeFlag{RevisionID: revision.ID, Code: "flag", Name: "最终 Flag",
					Description: "完成题目后提交的唯一 Flag。", AnswerHash: wantedHash, Position: 1, Final: true}
				if err := tx.Create(&created).Error; err != nil {
					return err
				}
			} else {
				if err := tx.Where("revision_id = ? AND id <> ?", revision.ID, keep.ID).Delete(&model.ChallengeFlag{}).Error; err != nil {
					return err
				}
				if err := tx.Model(keep).Updates(map[string]any{"code": "flag", "name": "最终 Flag",
					"description": "完成题目后提交的唯一 Flag。", "position": 1, "final": true}).Error; err != nil {
					return err
				}
			}

			guideValues := map[string]any{
				"principles":            "仅在题目指定的教学环境和已知路径内做最小化验证。",
				"learning_objectives":   "完成题目并理解对应的安全基础知识。",
				"environment":           challengeEnvironment(item),
				"key_observations":      "先记录正常行为，再根据差异提出并验证假设。",
				"recommended_solution":  item.solution,
				"alternative_solutions": "可使用浏览器开发者工具或 curl 交叉验证相同证据。",
				"common_pitfalls":       "不要把猜测当作证据，也不要对题目范围外的路径进行扫描。",
				"hint_strategy":         "每次只提示下一项可验证动作，不直接给出路径、请求值或 Flag。",
				"reference_solution":    item.solution + "\n最终 Flag：" + item.flag,
			}
			var guide model.ChallengeTeachingGuide
			err := tx.Where("revision_id = ?", revision.ID).First(&guide).Error
			switch {
			case errors.Is(err, gorm.ErrRecordNotFound):
				guide = model.ChallengeTeachingGuide{RevisionID: revision.ID}
				if err := tx.Create(&guide).Error; err != nil {
					return err
				}
				if err := tx.Model(&guide).Updates(guideValues).Error; err != nil {
					return err
				}
			case err != nil:
				return err
			default:
				if err := tx.Model(&guide).Updates(guideValues).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func simplifyExternalChallenges(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("DELETE FROM arena_instances").Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM challenge_attachments").Error; err != nil {
			return err
		}
		var legacyStatic []model.ChallengeRevision
		if err := tx.Where("flag_hash <> ''").Find(&legacyStatic).Error; err != nil {
			return err
		}
		for _, revision := range legacyStatic {
			var count int64
			if err := tx.Model(&model.ChallengeFlag{}).Where("revision_id = ?", revision.ID).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				flag := model.ChallengeFlag{
					RevisionID: revision.ID, Code: "flag1", Name: "最终 Flag",
					Description: "完成题目", AnswerHash: revision.FlagHash, Position: 1, Final: true,
				}
				if err := tx.Create(&flag).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Exec(`UPDATE challenge_revisions
			SET type = 'url', image = '', image_digest = '', expose_port = 0,
				cpu_deci_cores = 0, memory_mb = 0, storage_mb = 0, flag_hash = ''`).Error; err != nil {
			return err
		}
		if err := tx.Exec(`UPDATE challenge_revisions
			SET status = 'archived' WHERE access_url = '' AND status = 'published'`).Error; err != nil {
			return err
		}
		return tx.Where("key IN ?", []string{"ai_enabled", "ai_api_base_url", "ai_api_key", "ai_model", "ai_timeout_seconds"}).
			Delete(&model.SystemSetting{}).Error
	})
}

// addChatMessageImages is retained only to migrate historic deployments. New
// AI conversations reject attachments and never read this legacy column.
func addChatMessageImages(db *gorm.DB) error {
	return db.AutoMigrate(&model.ChallengeConversationMessage{}, &model.ChatConversationMessage{})
}

func addSystemNotifications(db *gorm.DB) error {
	return db.AutoMigrate(&model.SystemNotification{}, &model.SystemNotificationRecipient{})
}

// addUserAbilityProfileAndChatConversations is the historical migration name
// retained for deployed databases. New installations create only the general
// chat conversation tables; the former ability-profile feature is removed.
func addUserAbilityProfileAndChatConversations(db *gorm.DB) error {
	return db.AutoMigrate(&model.User{}, &model.ChatConversation{}, &model.ChatConversationMessage{})
}

// installSealosChallengeSchema adds the runtime schema without treating an
// application upgrade as permission to erase teaching history.
func installSealosChallengeSchema(db *gorm.DB) error {
	return db.AutoMigrate(model.Schema()...)
}

func migratePhaseOneSchema(db *gorm.DB) error {
	return db.AutoMigrate(model.Schema()...)
}

// removeLegacySoftDeletedRows makes an existing V2 database safe for the
// simpler hard-delete model. Fresh databases do not contain deleted_at and
// therefore skip every table below.
func removeLegacySoftDeletedRows(db *gorm.DB) error {
	tables := []string{
		"sessions", "class_memberships", "challenge_attachments", "training_challenges",
		"submissions", "arena_instances", "student_challenge_progresses", "challenge_revisions",
		"challenges", "trainings", "classes", "users", "audit_logs", "ai_reports", "backup_records",
	}
	for _, table := range tables {
		if !db.Migrator().HasColumn(table, "deleted_at") {
			continue
		}
		if err := db.Exec("DELETE FROM " + table + " WHERE deleted_at IS NOT NULL").Error; err != nil {
			return fmt.Errorf("purge legacy rows from %s: %w", table, err)
		}
	}
	return nil
}

func addLearningEvidenceStream(db *gorm.DB) error {
	return db.AutoMigrate(&legacyLearningEvent{})
}

// legacyLearningEvent keeps migration 3 reproducible without keeping the
// removed learning-event domain model in the application schema.
type legacyLearningEvent struct {
	model.Base
	StudentID  string `gorm:"type:char(36);index;not null"`
	ProgressID string `gorm:"type:char(36);index;not null"`
	Type       string `gorm:"size:32;index;not null"`
	Stage      string `gorm:"size:24;index"`
	Source     string `gorm:"size:24;not null"`
}

func (legacyLearningEvent) TableName() string { return "learning_events" }

func addChallengeTeaching(db *gorm.DB) error {
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.AutoMigrate(
			&model.ChallengeTeachingGuide{},
			&model.ChallengeConversation{},
			&model.ChallengeConversationMessage{},
		); err != nil {
			return err
		}
		// Every historical revision receives its own row. Empty fields are
		// intentional: migration cannot safely invent a private reference
		// solution. Such historical revisions remain usable for Flag judging,
		// while AI guidance requires a new, fully documented revision.
		if err := tx.Exec(`INSERT INTO challenge_teaching_guides
			(id, created_at, updated_at, revision_id, principles, learning_objectives, environment,
			 key_observations, recommended_solution, alternative_solutions, common_pitfalls,
			 hint_strategy, reference_solution)
			SELECT lower(hex(randomblob(4))) || '-' || lower(hex(randomblob(2))) || '-4' ||
			       substr(lower(hex(randomblob(2))),2) || '-' ||
			       substr('89ab',abs(random()) % 4 + 1,1) || substr(lower(hex(randomblob(2))),2) || '-' ||
			       lower(hex(randomblob(6))), CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, revisions.id,
			       '', '', '', '', '', '', '', '', ''
			FROM challenge_revisions AS revisions
			WHERE NOT EXISTS (
				SELECT 1 FROM challenge_teaching_guides AS guides WHERE guides.revision_id = revisions.id
			)`).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	// Drop only after the schema/data transaction commits. Doing this through
	// tx.Migrator above waits on SQLite's own active schema statement and ends
	// in SQLITE_BUSY on fresh test databases.
	if db.Migrator().HasTable("learning_events") {
		return db.Migrator().DropTable("learning_events")
	}
	return nil
}

func installFixedTestIdentities(db *gorm.DB) error {
	if err := db.Transaction(func(tx *gorm.DB) error {
		// Preserve existing demo-owned teaching data by renaming the two useful
		// identities before the fixed-account upsert runs.
		for _, rename := range []struct{ oldName, newName, email string }{
			{oldName: "teacher_demo", newName: "teacher01", email: "teacher01@lure.local"},
			{oldName: "student_demo", newName: "student01", email: "student01@lure.local"},
		} {
			var existing int64
			if err := tx.Model(&model.User{}).Where("username = ?", rename.newName).Count(&existing).Error; err != nil {
				return err
			}
			if existing == 0 {
				if err := tx.Model(&model.User{}).Where("username = ?", rename.oldName).
					Updates(map[string]any{"username": rename.newName, "email": rename.email}).Error; err != nil {
					return err
				}
			}
		}
		if err := tx.Exec("DELETE FROM sessions WHERE user_id IN (SELECT id FROM users WHERE role = ?)", "admin").Error; err != nil {
			return err
		}
		if err := tx.Where("role = ?", "admin").Delete(&model.User{}).Error; err != nil {
			return err
		}
		return nil
	}); err != nil {
		return err
	}
	return nil
}

// addForeignKeyConstraints upgrades databases created before relations were
// declared on the GORM models. SQLite's migrator rebuilds only the affected
// tables; foreign-key checking makes the migration fail instead of silently
// preserving orphaned rows.
func addForeignKeyConstraints(db *gorm.DB) error {
	return db.AutoMigrate(model.Schema()...)
}

// Migrate applies each numbered migration once. The first migration keeps
// GORM's schema generation for the existing project, but it now runs only via
// an explicit command instead of silently changing the schema on every start.
func (store *Store) Migrate() error {
	if _, err := store.SQL.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		applied_at DATETIME NOT NULL
	)`); err != nil {
		return fmt.Errorf("create schema migrations table: %w", err)
	}

	for _, item := range migrations {
		var count int64
		if err := store.ORM.Table("schema_migrations").Where("version = ?", item.version).Count(&count).Error; err != nil {
			return fmt.Errorf("check migration %d: %w", item.version, err)
		}
		if count > 0 {
			continue
		}
		if err := item.apply(store.ORM); err != nil {
			return fmt.Errorf("apply migration %d (%s): %w", item.version, item.name, err)
		}
		if err := store.ORM.Exec(
			"INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)",
			item.version, item.name, time.Now().UTC(),
		).Error; err != nil {
			return fmt.Errorf("record migration %d: %w", item.version, err)
		}
	}
	return nil
}

func (store *Store) SchemaVersion() (int, error) {
	var version int
	if err := store.SQL.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}

func (store *Store) RequireCurrentSchema() error {
	version, err := store.SchemaVersion()
	if err != nil {
		return fmt.Errorf("database is not initialized; run `lure-server migrate`: %w", err)
	}
	want := migrations[len(migrations)-1].version
	if version != want {
		return fmt.Errorf("database schema is version %d, want %d; run `lure-server migrate`", version, want)
	}
	return nil
}
