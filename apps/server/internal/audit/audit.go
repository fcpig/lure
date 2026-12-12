package audit

import (
	"context"

	"gorm.io/gorm"
	"lure.local/server/internal/model"
)

func Record(ctx context.Context, db *gorm.DB, actorID *string, action, target, targetID, detail string) error {
	return db.WithContext(ctx).Create(&model.AuditLog{
		ActorID:  actorID,
		Action:   action,
		Target:   target,
		TargetID: targetID,
		Detail:   detail,
	}).Error
}
