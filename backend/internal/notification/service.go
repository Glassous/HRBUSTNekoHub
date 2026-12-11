package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"hrbust-nekohub/internal/model"
	"log/slog"
	"strings"
	"time"

	"gorm.io/gorm"
)

// Service delivers one-way site notifications (inbox messages) to users.
// All delivery methods are best-effort and never fail the primary business action.
type Service struct {
	db     *gorm.DB
	logger *slog.Logger
}

func NewService(db *gorm.DB, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{db: db, logger: logger}
}

type DeliverInput struct {
	RecipientID      uint
	ActorID          *uint
	ActorName        string
	Type             string
	Category         string
	Title            string
	Content          string
	TargetType       string
	TargetID         uint
	Extra            map[string]any
	CreatedByAdminID *uint
	DedupeWindow     time.Duration
}

// Deliver inserts a notification record, applying self-suppression and optional deduplication.
func (s *Service) Deliver(ctx context.Context, in DeliverInput) {
	if s == nil || s.db == nil || in.RecipientID == 0 {
		return
	}
	if in.ActorID != nil && *in.ActorID == in.RecipientID {
		return
	}

	db := s.db.WithContext(ctx)
	if in.DedupeWindow > 0 && in.ActorID != nil {
		cutoff := time.Now().Add(-in.DedupeWindow)
		var count int64
		if err := db.Model(&model.Notification{}).
			Where("recipient_id = ? AND type = ? AND actor_id = ? AND target_type = ? AND target_id = ? AND created_at >= ?",
				in.RecipientID, in.Type, *in.ActorID, in.TargetType, in.TargetID, cutoff).
			Count(&count).Error; err == nil && count > 0 {
			return
		}
	}

	var extraJSON string
	if len(in.Extra) > 0 {
		if raw, err := json.Marshal(in.Extra); err == nil {
			extraJSON = string(raw)
		}
	}

	rec := model.Notification{
		RecipientID:      in.RecipientID,
		ActorID:          in.ActorID,
		ActorName:        truncateRunes(strings.TrimSpace(in.ActorName), 64),
		Type:             in.Type,
		Category:         in.Category,
		Title:            truncateRunes(strings.TrimSpace(in.Title), 160),
		Content:          strings.TrimSpace(in.Content),
		TargetType:       in.TargetType,
		TargetID:         in.TargetID,
		ExtraJSON:        extraJSON,
		CreatedByAdminID: in.CreatedByAdminID,
	}
	if err := db.Create(&rec).Error; err != nil {
		s.logger.Warn("failed to deliver notification",
			"recipient_id", in.RecipientID,
			"type", in.Type,
			"error", err)
	}
}

func (s *Service) NotifyMaterialFavorited(ctx context.Context, actor model.User, mat model.Material) {
	if mat.UploaderID == 0 || actor.ID == mat.UploaderID {
		return
	}
	actorID := actor.ID
	s.Deliver(ctx, DeliverInput{
		RecipientID:  mat.UploaderID,
		ActorID:      &actorID,
		ActorName:    actor.Nickname,
		Type:         model.NotificationTypeMaterialFavorited,
		Category:     model.NotificationCategoryFeatured,
		Title:        fmt.Sprintf("%s 收藏了你的资料", actor.Nickname),
		Content:      fmt.Sprintf("资料《%s》被加入收藏。", truncateRunes(mat.Title, 80)),
		TargetType:   "material",
		TargetID:     mat.ID,
		Extra:        map[string]any{"material_id": mat.ID},
		DedupeWindow: 24 * time.Hour,
	})
}

func (s *Service) NotifyCommentFavorited(ctx context.Context, actor model.User, comment model.Comment, materialTitle string) {
	if comment.UserID == 0 || actor.ID == comment.UserID {
		return
	}
	actorID := actor.ID
	snippet := truncateRunes(comment.Content, 60)
	content := fmt.Sprintf("你在《%s》下的评论被收藏：%s", truncateRunes(materialTitle, 50), snippet)
	if materialTitle == "" {
		content = fmt.Sprintf("你的评论被收藏：%s", snippet)
	}
	s.Deliver(ctx, DeliverInput{
		RecipientID:  comment.UserID,
		ActorID:      &actorID,
		ActorName:    actor.Nickname,
		Type:         model.NotificationTypeCommentFavorited,
		Category:     model.NotificationCategoryFeatured,
		Title:        fmt.Sprintf("%s 收藏了你的评论", actor.Nickname),
		Content:      content,
		TargetType:   "comment",
		TargetID:     comment.ID,
		Extra:        map[string]any{"material_id": comment.MaterialID, "comment_id": comment.ID},
		DedupeWindow: 24 * time.Hour,
	})
}

func (s *Service) NotifyMaterialFeatured(ctx context.Context, adminID uint, mat model.Material) {
	if mat.UploaderID == 0 {
		return
	}
	var adminPtr *uint
	if adminID != 0 {
		adminPtr = &adminID
	}
	s.Deliver(ctx, DeliverInput{
		RecipientID:      mat.UploaderID,
		ActorName:        "系统",
		Type:             model.NotificationTypeMaterialFeatured,
		Category:         model.NotificationCategoryFeatured,
		Title:            "你的资料被设为精选",
		Content:          fmt.Sprintf("恭喜！你上传的资料《%s》已被管理员设为精选资料。", truncateRunes(mat.Title, 80)),
		TargetType:       "material",
		TargetID:         mat.ID,
		Extra:            map[string]any{"material_id": mat.ID},
		CreatedByAdminID: adminPtr,
	})
}

func (s *Service) NotifyUserFeaturedAuthor(ctx context.Context, adminID uint, targetUser model.User) {
	if targetUser.ID == 0 {
		return
	}
	var adminPtr *uint
	if adminID != 0 {
		adminPtr = &adminID
	}
	s.Deliver(ctx, DeliverInput{
		RecipientID:      targetUser.ID,
		ActorName:        "系统",
		Type:             model.NotificationTypeUserFeaturedAuthor,
		Category:         model.NotificationCategoryFeatured,
		Title:            "你已被评为精选作者",
		Content:          "感谢你的优质分享！管理员已将你的账号设为「精选作者」，个人主页与资料卡片将展示专属标识。",
		TargetType:       "user",
		TargetID:         targetUser.ID,
		Extra:            map[string]any{"user_id": targetUser.ID},
		CreatedByAdminID: adminPtr,
	})
}

func (s *Service) NotifyUserContributor(ctx context.Context, adminID uint, targetUser model.User) {
	if targetUser.ID == 0 {
		return
	}
	var adminPtr *uint
	if adminID != 0 {
		adminPtr = &adminID
	}
	s.Deliver(ctx, DeliverInput{
		RecipientID:      targetUser.ID,
		ActorName:        "系统",
		Type:             model.NotificationTypeUserContributor,
		Category:         model.NotificationCategoryFeatured,
		Title:            "你已被授予贡献者标签",
		Content:          "感谢你对平台的贡献！管理员已将你的账号设为「贡献者」，个人主页与资料卡片将展示专属标识。",
		TargetType:       "user",
		TargetID:         targetUser.ID,
		Extra:            map[string]any{"user_id": targetUser.ID},
		CreatedByAdminID: adminPtr,
	})
}

func (s *Service) NotifyMaterialCommented(ctx context.Context, actor model.User, mat model.Material, comment model.Comment, replyToUserID *uint) {
	actorID := actor.ID
	snippet := truncateRunes(comment.Content, 80)

	// Notify material uploader if someone else commented
	if mat.UploaderID != 0 && mat.UploaderID != actor.ID {
		s.Deliver(ctx, DeliverInput{
			RecipientID: mat.UploaderID,
			ActorID:     &actorID,
			ActorName:   actor.Nickname,
			Type:        model.NotificationTypeMaterialCommented,
			Category:    model.NotificationCategoryInteraction,
			Title:       fmt.Sprintf("%s 评论了你的资料《%s》", actor.Nickname, truncateRunes(mat.Title, 40)),
			Content:     snippet,
			TargetType:  "material",
			TargetID:    mat.ID,
			Extra:       map[string]any{"material_id": mat.ID, "comment_id": comment.ID},
		})
	}

	// Notify replied user if distinct from actor and uploader
	if replyToUserID != nil && *replyToUserID != 0 && *replyToUserID != actor.ID && *replyToUserID != mat.UploaderID {
		s.Deliver(ctx, DeliverInput{
			RecipientID: *replyToUserID,
			ActorID:     &actorID,
			ActorName:   actor.Nickname,
			Type:        model.NotificationTypeCommentReplied,
			Category:    model.NotificationCategoryInteraction,
			Title:       fmt.Sprintf("%s 回复了你的评论", actor.Nickname),
			Content:     snippet,
			TargetType:  "comment",
			TargetID:    comment.ID,
			Extra:       map[string]any{"material_id": mat.ID, "comment_id": comment.ID},
		})
	}
}

func (s *Service) NotifyDynamicCommented(ctx context.Context, actor model.User, dyn model.DynamicPost, comment model.DynamicComment, replyToUserID *uint) {
	actorID := actor.ID
	snippet := truncateRunes(comment.Content, 80)

	if dyn.UserID != 0 && dyn.UserID != actor.ID {
		s.Deliver(ctx, DeliverInput{
			RecipientID: dyn.UserID,
			ActorID:     &actorID,
			ActorName:   actor.Nickname,
			Type:        model.NotificationTypeDynamicCommented,
			Category:    model.NotificationCategoryInteraction,
			Title:       fmt.Sprintf("%s 评论了你的校园动态", actor.Nickname),
			Content:     snippet,
			TargetType:  "dynamic",
			TargetID:    dyn.ID,
			Extra:       map[string]any{"dynamic_id": dyn.ID, "dynamic_comment_id": comment.ID},
		})
	}

	if replyToUserID != nil && *replyToUserID != 0 && *replyToUserID != actor.ID && *replyToUserID != dyn.UserID {
		s.Deliver(ctx, DeliverInput{
			RecipientID: *replyToUserID,
			ActorID:     &actorID,
			ActorName:   actor.Nickname,
			Type:        model.NotificationTypeDynamicCommented,
			Category:    model.NotificationCategoryInteraction,
			Title:       fmt.Sprintf("%s 回复了你的动态评论", actor.Nickname),
			Content:     snippet,
			TargetType:  "dynamic_comment",
			TargetID:    comment.ID,
			Extra:       map[string]any{"dynamic_id": dyn.ID, "dynamic_comment_id": comment.ID},
		})
	}
}

func (s *Service) NotifyUserFollowed(ctx context.Context, actor model.User, targetUserID uint) {
	if targetUserID == 0 || actor.ID == targetUserID {
		return
	}
	actorID := actor.ID
	s.Deliver(ctx, DeliverInput{
		RecipientID:  targetUserID,
		ActorID:      &actorID,
		ActorName:    actor.Nickname,
		Type:         model.NotificationTypeUserFollowed,
		Category:     model.NotificationCategoryInteraction,
		Title:        fmt.Sprintf("%s 关注了你", actor.Nickname),
		Content:      "对方已成为你的关注者，可在个人空间查看关注动态。",
		TargetType:   "user",
		TargetID:     actor.ID,
		Extra:        map[string]any{"user_id": actor.ID},
		DedupeWindow: 24 * time.Hour,
	})
}

func (s *Service) NotifyReportResolved(ctx context.Context, report model.Report, adminID uint, status string, adminNote string) {
	if report.ReporterID == 0 {
		return
	}
	statusText := "已处理"
	switch status {
	case model.ReportStatusResolvedDeleted:
		statusText = "已核实并删除违规内容"
	case model.ReportStatusResolvedHidden:
		statusText = "已核实并隐藏相关内容"
	case model.ReportStatusDismissed:
		statusText = "经审核暂未发现违规（已驳回）"
	}
	content := fmt.Sprintf("你举报的「%s」%s。", truncateRunes(report.TargetTitle, 60), statusText)
	if note := strings.TrimSpace(adminNote); note != "" {
		content += fmt.Sprintf(" 处理说明：%s", truncateRunes(note, 120))
	}
	adminPtr := &adminID
	s.Deliver(ctx, DeliverInput{
		RecipientID:      report.ReporterID,
		ActorName:        "系统",
		Type:             model.NotificationTypeReportResolved,
		Category:         model.NotificationCategoryModeration,
		Title:            "举报处理结果通知",
		Content:          content,
		TargetType:       "report",
		TargetID:         report.ID,
		CreatedByAdminID: adminPtr,
	})
}

func (s *Service) NotifyAppealResolved(ctx context.Context, report model.Report, adminID uint, approved bool, appealNote string) {
	if report.TargetAuthorID == 0 {
		return
	}
	resultText := "未通过"
	if approved {
		resultText = "已通过，相关内容已恢复"
	}
	content := fmt.Sprintf("你针对「%s」提交的申诉%s。", truncateRunes(report.TargetTitle, 60), resultText)
	if note := strings.TrimSpace(appealNote); note != "" {
		content += fmt.Sprintf(" 审核备注：%s", truncateRunes(note, 120))
	}
	adminPtr := &adminID
	s.Deliver(ctx, DeliverInput{
		RecipientID:      report.TargetAuthorID,
		ActorName:        "系统",
		Type:             model.NotificationTypeAppealResolved,
		Category:         model.NotificationCategoryModeration,
		Title:            "申诉审核结果通知",
		Content:          content,
		TargetType:       "report",
		TargetID:         report.ID,
		Extra:            map[string]any{"report_id": report.ID},
		CreatedByAdminID: adminPtr,
	})
}

func (s *Service) NotifyModerationAction(ctx context.Context, recipientID uint, adminID uint, targetType string, targetID uint, targetTitle string, action string, reason string, extra map[string]any) {
	if recipientID == 0 {
		return
	}
	var title, content string
	switch action {
	case model.ModerationActionHide:
		title = "你的内容已被隐藏"
		content = fmt.Sprintf("「%s」因违反社区规范已被隐藏。", truncateRunes(targetTitle, 60))
	case model.ModerationActionDelete:
		title = "你的内容已被删除"
		content = fmt.Sprintf("「%s」已被管理员移除。", truncateRunes(targetTitle, 60))
	case model.ModerationActionRestore:
		title = "你的内容已恢复显示"
		content = fmt.Sprintf("「%s」已恢复公开显示。", truncateRunes(targetTitle, 60))
	default:
		title = "内容状态变更通知"
		content = fmt.Sprintf("「%s」状态已更新。", truncateRunes(targetTitle, 60))
	}
	if r := strings.TrimSpace(reason); r != "" {
		content += fmt.Sprintf(" 原因：%s", truncateRunes(r, 120))
	}
	var adminPtr *uint
	if adminID != 0 {
		adminPtr = &adminID
	}
	s.Deliver(ctx, DeliverInput{
		RecipientID:      recipientID,
		ActorName:        "系统",
		Type:             model.NotificationTypeModerationAction,
		Category:         model.NotificationCategoryModeration,
		Title:            title,
		Content:          content,
		TargetType:       targetType,
		TargetID:         targetID,
		Extra:            extra,
		CreatedByAdminID: adminPtr,
	})
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-1]) + "…"
}
