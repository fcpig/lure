package httpapi

import (
	"net/http"
	"path/filepath"
	"time"

	"gorm.io/gorm"
	"lure.local/server/internal/ai"
	"lure.local/server/internal/audit"
	"lure.local/server/internal/auth"
	"lure.local/server/internal/database"
	"lure.local/server/internal/model"
)

type adminHandler struct {
	db            *gorm.DB
	backup        *database.BackupService
	backupDir     string
	ai            *ai.Service
	configuration *ai.Configuration
}

// Solves count one student/revision pair even when the same exercise appears
// in several trainings or has also been completed as standalone practice.
const schoolSolves = `SELECT p.student_id, tc.challenge_revision_id AS revision_id, p.solved_at
 FROM student_challenge_progresses p
 JOIN training_challenges tc ON tc.id = p.training_challenge_id
 JOIN users u ON u.id = p.student_id AND u.role = 'student'
 WHERE p.status = 'solved' AND p.solved_at IS NOT NULL
 UNION ALL SELECT e.student_id, e.challenge_revision_id AS revision_id, e.solved_at
 FROM student_practice_evidences e JOIN users u ON u.id = e.student_id AND u.role = 'student'`
const uniqueSchoolSolves = `SELECT student_id, revision_id, MIN(solved_at) AS solved_at FROM (` + schoolSolves + `) GROUP BY student_id, revision_id`

func (handler adminHandler) overview(w http.ResponseWriter, r *http.Request) {
	var result struct {
		Today        string `json:"today"`
		Students     int64  `json:"students"`
		Teachers     int64  `json:"teachers"`
		Classes      int64  `json:"classes"`
		Solved       int64  `json:"solved"`
		Participants int64  `json:"participants"`
		Submissions  int64  `json:"submissions"`
		Correct      int64  `json:"correct"`
		Trend        []struct {
			Date   string `json:"date"`
			Solved int64  `json:"solved"`
		} `json:"trend"`
		Categories []struct {
			Category string `json:"category"`
			Solved   int64  `json:"solved"`
		} `json:"categories"`
	}
	result.Today = time.Now().In(time.FixedZone("CST", 8*3600)).Format("2006-01-02")
	err := handler.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		for _, count := range []struct {
			query  *gorm.DB
			target *int64
		}{
			{tx.Model(&model.User{}).Where("role = ? AND disabled = ?", model.RoleStudent, false), &result.Students},
			{tx.Model(&model.User{}).Where("role = ? AND disabled = ?", model.RoleTeacher, false), &result.Teachers},
			{tx.Model(&model.Class{}).Where("archived = ?", false), &result.Classes},
			{tx.Table("(" + uniqueSchoolSolves + ") AS solved"), &result.Solved},
			{tx.Table("(" + uniqueSchoolSolves + ") AS solved").Distinct("student_id"), &result.Participants},
			{tx.Model(&model.Submission{}), &result.Submissions},
			{tx.Model(&model.Submission{}).Where("result = ?", model.SubmissionCorrect), &result.Correct},
		} {
			if err := count.query.Count(count.target).Error; err != nil {
				return err
			}
		}
		if err := tx.Raw(`SELECT date(solved_at, '+8 hours') AS date, COUNT(*) AS solved FROM (`+uniqueSchoolSolves+`) WHERE date(solved_at, '+8 hours') >= ? GROUP BY date ORDER BY date`, time.Now().In(time.FixedZone("CST", 8*3600)).AddDate(0, 0, -13).Format("2006-01-02")).Scan(&result.Trend).Error; err != nil {
			return err
		}
		return tx.Raw(`SELECT cr.category, COUNT(*) AS solved FROM (` + uniqueSchoolSolves + `) s JOIN challenge_revisions cr ON cr.id = s.revision_id GROUP BY cr.category ORDER BY solved DESC`).Scan(&result.Categories).Error
	})
	if err != nil {
		writeInternalError(w, r)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (handler adminHandler) downloadBackup(w http.ResponseWriter, r *http.Request) {
	if handler.backup == nil {
		writeError(w, r, 503, "backup_unavailable", "尚未配置数据库备份目录")
		return
	}
	record, err := handler.backup.Create(r.Context())
	if err != nil {
		writeInternalError(w, r)
		return
	}
	user, _ := auth.UserFromContext(r.Context())
	if err := audit.Record(r.Context(), handler.db, &user.ID, "admin.backup", "backup", record.ID, "download"); err != nil {
		writeInternalError(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="`+record.FileName+`"`)
	http.ServeFile(w, r, filepath.Join(handler.backupDir, record.FileName))
}

func (handler adminHandler) contact(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"contact": "请联系平台管理员"})
}
