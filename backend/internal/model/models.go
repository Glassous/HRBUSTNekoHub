package model

import (
	"fmt"
	"strings"
	"time"
)

const (
	RoleUser  = "user"
	RoleAdmin = "admin"

	MaterialStatusPending = "pending"
	MaterialStatusActive  = "active"
	MaterialStatusHidden  = "hidden"
	MaterialStatusDeleted = "deleted"

	MaterialCategoryCourse = "course"
	MaterialCategoryMajor  = "major"

	CollectionStatusActive = "active"
	CollectionStatusHidden = "hidden"

	CollectionScopePersonal = "personal"
	CollectionScopePublic   = "public"

	DynamicStatusActive  = "active"
	DynamicStatusHidden  = "hidden"
	DynamicStatusDeleted = "deleted"

	ReportStatusPending         = "pending"
	ReportStatusResolvedDeleted = "resolved_deleted"
	ReportStatusResolvedHidden  = "resolved_hidden"
	ReportStatusDismissed       = "dismissed"

	ReportTargetMaterial       = "material"
	ReportTargetComment        = "comment"
	ReportTargetDynamic        = "dynamic"
	ReportTargetDynamicComment = "dynamic_comment"

	OutdatedFeedbackPending   = "pending"
	OutdatedFeedbackAccepted  = "accepted"
	OutdatedFeedbackDismissed = "dismissed"

	ModerationTargetMaterial       = "material"
	ModerationTargetComment        = "comment"
	ModerationTargetDynamic        = "dynamic"
	ModerationTargetDynamicComment = "dynamic_comment"
	ModerationTargetCollection     = "collection"

	ModerationActionHide    = "hide"
	ModerationActionRestore = "restore"
	ModerationActionDelete  = "delete"

	ModerationSourceAdminManual  = "admin_manual"
	ModerationSourceReportAction = "report_action"
	ModerationSourceAutoAPI      = "auto_api"
	ModerationSourceReportThresh = "report_threshold"
	ModerationSourceReportAI     = "report_ai"

	AppealStatusNone     = ""
	AppealStatusPending  = "pending"
	AppealStatusApproved = "approved"
	AppealStatusRejected = "rejected"

	CommentStatusActive  = "active"
	CommentStatusHidden  = "hidden"
	CommentStatusDeleted = "deleted"

	BadgeVerified       = "verified"
	BadgeFeaturedAuthor = "featured_author"
	BadgeContributor    = "contributor"
	BadgeVerifiedBanned = "verified_banned"
	BadgeBanned         = "banned"
	BadgeNone           = "none"

	VerificationMethodEduEmail = "edu_email"
	VerificationMethodSSO      = "sso"
	VerificationMethodManual   = "manual"

	EmailCodePurposeRegister      = "register"
	EmailCodePurposeLogin         = "login"
	EmailCodePurposeResetPassword = "reset_password"
	EmailCodePurposeEduVerify     = "edu_verify"

	CourseShareMajor  = "major"
	CourseShareShared = "shared"
	CourseShareAll    = "all"

	AnnouncementLevelInfo      = "info"
	AnnouncementLevelImportant = "important"
	AnnouncementLevelFeature   = "feature"

	NotificationCategoryInteraction = "interaction"
	NotificationCategoryFeatured    = "featured"
	NotificationCategoryModeration  = "moderation"
	NotificationCategorySystem      = "system"

	NotificationTypeMaterialFavorited  = "material_favorited"
	NotificationTypeCommentFavorited   = "comment_favorited"
	NotificationTypeMaterialFeatured   = "material_featured"
	NotificationTypeUserFeaturedAuthor = "user_featured_author"
	NotificationTypeUserContributor    = "user_contributor"
	NotificationTypeMaterialCommented  = "material_commented"
	NotificationTypeCommentReplied     = "comment_replied"
	NotificationTypeDynamicCommented   = "dynamic_commented"
	NotificationTypeUserFollowed       = "user_followed"
	NotificationTypeModerationAction   = "moderation_action"
	NotificationTypeReportResolved     = "report_resolved"
	NotificationTypeAppealResolved     = "appeal_resolved"
	NotificationTypeSystemNotice       = "system_notice"

	CurrentPrivacyPolicyVersion = "1.0.0"
)

// User represents a registered platform account.
type User struct {
	ID                   uint       `gorm:"primaryKey" json:"id"`
	Email                string     `gorm:"uniqueIndex;size:255;not null" json:"email"`
	PasswordHash         string     `gorm:"size:255;not null" json:"-"`
	Nickname             string     `gorm:"size:64;not null" json:"nickname"`
	MajorID              *uint      `gorm:"index" json:"major_id,omitempty"`
	Major                *Major     `gorm:"foreignKey:MajorID" json:"major,omitempty"`
	CustomCollege        string     `gorm:"size:128;not null;default:''" json:"custom_college,omitempty"`
	CustomMajor          string     `gorm:"size:128;not null;default:''" json:"custom_major,omitempty"`
	Grade                int        `gorm:"not null;default:0" json:"grade"` // 0=未设置, 1=大一..4=大四, 5=已毕业
	Role                 string     `gorm:"size:16;not null;default:user" json:"role"`
	IsVerified           bool       `gorm:"not null;default:false;index:idx_user_verified_created,priority:1" json:"is_verified"`
	IsFeaturedAuthor     bool       `gorm:"not null;default:false" json:"is_featured_author"`
	IsContributor        bool       `gorm:"not null;default:false" json:"is_contributor"`
	VerifiedAt           *time.Time `json:"verified_at,omitempty"`
	StudentIDHash        *string    `gorm:"uniqueIndex;size:64" json:"-"`
	VerificationMethod   string     `gorm:"size:32;not null;default:''" json:"verification_method"`
	IsBanned             bool       `gorm:"not null;default:false;index:idx_user_banned_created,priority:1" json:"is_banned"`
	BannedAt             *time.Time `json:"banned_at,omitempty"`
	PasswordChangedAt    *time.Time `json:"-"`
	AvatarBucketID       string     `gorm:"size:64;not null;default:''" json:"-"`
	AvatarKey            string     `gorm:"size:512;not null;default:''" json:"-"`
	AvatarSize           int64      `gorm:"not null;default:0" json:"-"`
	AvatarUpdatedAt      *time.Time `json:"-"`
	PrivacyPolicyVersion string     `gorm:"size:32;not null;default:''" json:"privacy_policy_version"`
	PrivacyAgreedAt      *time.Time `json:"privacy_agreed_at,omitempty"`
	AllowSpaceView       bool       `gorm:"not null;default:true" json:"allow_space_view"`
	ShowUploads          bool       `gorm:"not null;default:true" json:"show_uploads"`
	ShowCollections      bool       `gorm:"not null;default:true" json:"show_collections"`
	ShowLikes            bool       `gorm:"not null;default:false" json:"show_likes"`
	ShowFavorites        bool       `gorm:"not null;default:false" json:"show_favorites"`
	ShowDynamics         bool       `gorm:"not null;default:true" json:"show_dynamics"`
	ShowFollowing        bool       `gorm:"not null;default:true" json:"show_following"`
	ShowFollowers        bool       `gorm:"not null;default:true" json:"show_followers"`
	CreatedAt            time.Time  `gorm:"index;index:idx_user_verified_created,priority:2;index:idx_user_banned_created,priority:2" json:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at"`
}

// DisplayCollegeMajor returns the user's effective college and major name,
// honoring admin-only custom college/major overrides when present.
func (u User) DisplayCollegeMajor() (college, majorName string) {
	if u.Major != nil {
		college = u.Major.College
		majorName = u.Major.Name
	}
	if u.Role == RoleAdmin {
		if c := strings.TrimSpace(u.CustomCollege); c != "" {
			college = c
		}
		if m := strings.TrimSpace(u.CustomMajor); m != "" {
			majorName = m
		}
	}
	return college, majorName
}

// AvatarURL returns the public avatar endpoint path with a cache-busting version query, or empty string if unset.
func (u User) AvatarURL() string {
	if u.ID == 0 || u.AvatarKey == "" {
		return ""
	}
	version := u.UpdatedAt.Unix()
	if u.AvatarUpdatedAt != nil {
		version = u.AvatarUpdatedAt.Unix()
	}
	return fmt.Sprintf("/api/users/%d/avatar?v=%d", u.ID, version)
}

// IsEffectiveFeaturedAuthor reports whether this account displays the featured-author tier.
// Admin accounts keep the gold admin badge and banned/unverified accounts fall back cleanly.
func (u User) IsEffectiveFeaturedAuthor() bool {
	return u.IsFeaturedAuthor && u.IsVerified && !u.IsBanned && u.Role != RoleAdmin
}

// IsEffectiveContributor reports whether this account displays the contributor tier.
func (u User) IsEffectiveContributor() bool {
	return u.IsContributor && u.IsVerified && !u.IsBanned && u.Role != RoleAdmin
}

// BadgeLabel returns the public status badge for this user.
func (u User) BadgeLabel() string {
	switch {
	case u.IsVerified && u.IsBanned:
		return "已认证 · 禁言"
	case u.IsEffectiveFeaturedAuthor():
		return "精选作者"
	case u.IsEffectiveContributor():
		return "贡献者"
	case u.IsVerified:
		return "已认证"
	case u.IsBanned:
		return "已禁言"
	default:
		return "未认证"
	}
}

// BadgeKind returns a stable enum for the status badge so clients do not have
// to branch on the localized BadgeLabel text.
func (u User) BadgeKind() string {
	switch {
	case u.IsVerified && u.IsBanned:
		return BadgeVerifiedBanned
	case u.IsEffectiveFeaturedAuthor():
		return BadgeFeaturedAuthor
	case u.IsEffectiveContributor():
		return BadgeContributor
	case u.IsVerified:
		return BadgeVerified
	case u.IsBanned:
		return BadgeBanned
	default:
		return BadgeNone
	}
}

// AgentUploadKey stores one revocable upload credential per account.
type AgentUploadKey struct {
	UserID    uint      `gorm:"primaryKey;autoIncrement:false"`
	User      User      `gorm:"constraint:OnDelete:CASCADE;"`
	TokenHash string    `gorm:"uniqueIndex;size:64;not null" json:"-"`
	ExpiresAt time.Time `gorm:"not null"`
}

// EmailCode stores short-lived email verification codes (hashed).
// For campus edu_verify purpose, Email stores a salted hash target key ("edu:<student_id_hash>")
// so plaintext student IDs and campus emails are never persisted.
type EmailCode struct {
	ID        uint      `gorm:"primaryKey"`
	UserID    *uint     `gorm:"index"`
	Email     string    `gorm:"index;size:255;not null"`
	CodeHash  string    `gorm:"size:255;not null"`
	Purpose   string    `gorm:"index;size:32;not null;default:register"`
	ExpiresAt time.Time `gorm:"index;not null"`
	Used      bool      `gorm:"not null;default:false"`
	CreatedAt time.Time
}

// Major represents an academic major (or general education category).
type Major struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	College   string    `gorm:"index;size:128;not null" json:"college"`
	Code      string    `gorm:"size:32;not null" json:"code"`
	Name      string    `gorm:"size:128;not null" json:"name"`
	IsCustom  bool      `gorm:"not null;default:false" json:"is_custom"`
	SortOrder int       `gorm:"not null;default:0" json:"sort_order"`
	CreatedAt time.Time `json:"created_at"`
}

// Course represents a course under a major/grade or shared across majors/all majors.
type Course struct {
	ID         uint      `gorm:"primaryKey" json:"id"`
	MajorID    *uint     `gorm:"index" json:"major_id"`
	Grade      int       `gorm:"index;not null;default:0" json:"grade"` // 0=通用, 1=大一..4=大四
	Name       string    `gorm:"index;size:128;not null" json:"name"`
	ShareScope string    `gorm:"index;size:16;not null;default:major" json:"share_scope"` // major | shared | all
	IsCustom   bool      `gorm:"not null;default:false" json:"is_custom"`
	CreatedBy  *uint     `json:"created_by,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// CourseMajor links a course to additional majors that share its materials without duplicate uploads.
type CourseMajor struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	CourseID  uint      `gorm:"uniqueIndex:idx_course_major;not null" json:"course_id"`
	MajorID   uint      `gorm:"uniqueIndex:idx_course_major;index;not null" json:"major_id"`
	Grade     int       `gorm:"not null;default:0" json:"grade"`
	CreatedBy *uint     `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// StorageBucket represents an S3-compatible bucket in the multi-account R2 pool.
type StorageBucket struct {
	ID              string    `gorm:"primaryKey;size:64" json:"id"`
	Name            string    `gorm:"size:128;not null" json:"name"`
	Endpoint        string    `gorm:"size:255;not null" json:"endpoint"`
	Region          string    `gorm:"size:64;not null;default:auto" json:"region"`
	Bucket          string    `gorm:"size:128;not null" json:"bucket"`
	AccessKeyID     string    `gorm:"size:255;not null" json:"access_key_id"`
	SecretAccessKey string    `gorm:"size:255;not null" json:"-"`
	ForcePathStyle  bool      `gorm:"not null;default:false" json:"force_path_style"`
	QuotaBytes         int64      `gorm:"not null;default:10200547328" json:"quota_bytes"`
	UsedBytes          int64      `gorm:"not null;default:0" json:"used_bytes"`
	Enabled            bool       `gorm:"not null;default:true" json:"enabled"`
	LastCheckAt        *time.Time `json:"last_check_at"`
	LastCheckOK        *bool      `json:"last_check_ok"`
	LastCheckLatencyMs *int64     `json:"last_check_latency_ms"`
	LastCheckError     string     `gorm:"type:text;not null;default:''" json:"last_check_error"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// Material represents a shared study resource.
type Material struct {
	ID                  uint       `gorm:"primaryKey" json:"id"`
	Category            string     `gorm:"index;size:16;not null;default:course" json:"category"`
	Title               string     `gorm:"index;size:200;not null" json:"title"`
	Description         string     `gorm:"type:text" json:"description"`
	MajorID             *uint      `gorm:"index;index:idx_mat_major_grade,priority:1" json:"major_id"`
	Major               *Major     `gorm:"foreignKey:MajorID" json:"major,omitempty"`
	CourseID            *uint      `gorm:"index" json:"course_id,omitempty"`
	CourseName          string     `gorm:"index;index:idx_mat_course_status,priority:1;size:128;not null;default:''" json:"course_name"`
	Grade               int        `gorm:"index;index:idx_mat_major_grade,priority:2;not null;default:0" json:"grade"` // 1~4, 0=通用
	FileName            string     `gorm:"size:255;not null" json:"file_name"`
	FileSize            int64      `gorm:"not null" json:"file_size"`
	FileExt             string     `gorm:"size:32;not null" json:"file_ext"`
	FileHash            string     `gorm:"index;size:64" json:"file_hash,omitempty"`
	Semester            string     `gorm:"index;size:32" json:"semester"`
	Tags                string     `gorm:"size:255" json:"tags"`
	BucketID            string     `gorm:"index;size:64;not null" json:"-"`
	StorageKey          string     `gorm:"size:512;not null" json:"-"`
	UploaderID          uint       `gorm:"index;index:idx_mat_uploader_created,priority:1;not null" json:"uploader_id"`
	Uploader            User       `gorm:"foreignKey:UploaderID" json:"uploader,omitempty"`
	DownloadCount       int64      `gorm:"not null;default:0" json:"download_count"`
	LikeCount           int64      `gorm:"not null;default:0" json:"like_count"`
	FavoriteCount       int64      `gorm:"not null;default:0" json:"favorite_count"`
	CommentCount        int64      `gorm:"not null;default:0" json:"comment_count"`
	ShareCount          int64      `gorm:"not null;default:0" json:"share_count"`
	IsFeatured          bool       `gorm:"index;not null;default:false" json:"is_featured"`
	FeaturedAt          *time.Time `gorm:"index" json:"featured_at,omitempty"`
	FeaturedBy          *uint      `json:"featured_by,omitempty"`
	PendingShareScope     string     `gorm:"size:16;not null;default:''" json:"-"`
	PendingSharedMajors   string     `gorm:"size:512;not null;default:''" json:"-"`
	Status                string     `gorm:"index;index:idx_mat_status_created,priority:1;index:idx_mat_major_grade,priority:3;index:idx_mat_course_status,priority:2;size:16;not null;default:pending" json:"status"`
	IsOutdated            bool       `gorm:"index;not null;default:false" json:"is_outdated"`
	OutdatedReason        string     `gorm:"size:255;not null;default:''" json:"outdated_reason,omitempty"`
	OutdatedAt            *time.Time `json:"outdated_at,omitempty"`
	OutdatedBy            *uint      `json:"outdated_by,omitempty"`
	OutdatedFeedbackCount int64      `gorm:"not null;default:0" json:"outdated_feedback_count"`
	HiddenReason          string     `gorm:"size:255;not null;default:''" json:"hidden_reason,omitempty"`
	HiddenAt              *time.Time `json:"hidden_at,omitempty"`
	HiddenBy              *uint      `json:"hidden_by,omitempty"`
	CreatedAt             time.Time  `gorm:"index;index:idx_mat_status_created,priority:2;index:idx_mat_uploader_created,priority:2" json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

// MaterialOutdatedFeedback records a registered user's outdated report/feedback on a material.
type MaterialOutdatedFeedback struct {
	ID         uint       `gorm:"primaryKey" json:"id"`
	MaterialID uint       `gorm:"uniqueIndex:idx_outdated_fb_mat_user;index;not null" json:"material_id"`
	Material   Material   `gorm:"foreignKey:MaterialID" json:"-"`
	UserID     uint       `gorm:"uniqueIndex:idx_outdated_fb_mat_user;index;not null" json:"user_id"`
	User       User       `gorm:"foreignKey:UserID" json:"-"`
	Reason     string     `gorm:"size:255;not null;default:''" json:"reason"`
	Status     string     `gorm:"index;size:16;not null;default:pending" json:"status"`
	HandledBy  *uint      `json:"handled_by,omitempty"`
	HandledAt  *time.Time `json:"handled_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// MaterialLike records a user's like on a material.
type MaterialLike struct {
	ID         uint `gorm:"primaryKey"`
	UserID     uint `gorm:"uniqueIndex:idx_mat_like_user_mat;not null"`
	MaterialID uint `gorm:"uniqueIndex:idx_mat_like_user_mat;index;not null"`
	CreatedAt  time.Time
}

// MaterialFavorite records a user's favorite on a material.
type MaterialFavorite struct {
	ID         uint `gorm:"primaryKey"`
	UserID     uint `gorm:"uniqueIndex:idx_mat_fav_user_mat;not null"`
	MaterialID uint `gorm:"uniqueIndex:idx_mat_fav_user_mat;index;not null"`
	CreatedAt  time.Time
}

// Comment represents a Douyin-style comment or nested reply on a material.
type Comment struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	MaterialID       uint       `gorm:"index;index:idx_comment_mat_status_created,priority:1;not null" json:"material_id"`
	Material         Material   `gorm:"foreignKey:MaterialID" json:"-"`
	UserID           uint       `gorm:"index;index:idx_comment_user_status_created,priority:1;not null" json:"user_id"`
	User             User       `gorm:"foreignKey:UserID" json:"-"`
	RootID           *uint      `gorm:"index" json:"root_id,omitempty"`
	ParentID         *uint      `gorm:"index" json:"parent_id,omitempty"`
	ReplyToUserID    *uint      `json:"reply_to_user_id,omitempty"`
	ReplyToUser      *User      `gorm:"foreignKey:ReplyToUserID" json:"-"`
	Content          string     `gorm:"type:text;not null" json:"content"`
	LikeCount        int64      `gorm:"not null;default:0" json:"like_count"`
	ReplyCount       int64      `gorm:"not null;default:0" json:"reply_count"`
	FavoriteCount    int64      `gorm:"not null;default:0" json:"favorite_count"`
	ShareCount       int64      `gorm:"not null;default:0" json:"share_count"`
	Status           string     `gorm:"index;index:idx_comment_mat_status_created,priority:2;index:idx_comment_user_status_created,priority:2;size:16;not null;default:active" json:"status"`
	AutoHideImmune   bool       `gorm:"not null;default:false" json:"auto_hide_immune"`
	ModerationSource string     `gorm:"size:32;not null;default:''" json:"moderation_source,omitempty"`
	ModerationReason string     `gorm:"size:255;not null;default:''" json:"moderation_reason,omitempty"`
	AutoHiddenAt     *time.Time `json:"auto_hidden_at,omitempty"`
	HiddenBy         *uint      `json:"hidden_by,omitempty"`
	CreatedAt        time.Time  `gorm:"index;index:idx_comment_mat_status_created,priority:3;index:idx_comment_user_status_created,priority:3" json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// CommentLike records a user's like on a comment.
type CommentLike struct {
	ID        uint `gorm:"primaryKey"`
	UserID    uint `gorm:"uniqueIndex:idx_cmt_like_user_cmt;not null"`
	CommentID uint `gorm:"uniqueIndex:idx_cmt_like_user_cmt;index;not null"`
	CreatedAt time.Time
}

// CommentFavorite records a user's favorite on a comment.
type CommentFavorite struct {
	ID        uint `gorm:"primaryKey"`
	UserID    uint `gorm:"uniqueIndex:idx_cmt_fav_user_cmt;not null"`
	CommentID uint `gorm:"uniqueIndex:idx_cmt_fav_user_cmt;index;not null"`
	CreatedAt time.Time
}

// Report represents a user report against a material, comment, or dynamic post.
type Report struct {
	ID             uint         `gorm:"primaryKey" json:"id"`
	TargetType       string          `gorm:"index;index:idx_report_target_status_created,priority:1;size:24;not null;default:material" json:"target_type"`
	MaterialID       uint            `gorm:"index;not null;default:0" json:"material_id"`
	Material         Material        `gorm:"foreignKey:MaterialID" json:"material,omitempty"`
	CommentID        *uint           `gorm:"index" json:"comment_id,omitempty"`
	Comment          *Comment        `gorm:"foreignKey:CommentID" json:"-"`
	DynamicID        *uint           `gorm:"index" json:"dynamic_id,omitempty"`
	Dynamic          *DynamicPost    `gorm:"foreignKey:DynamicID" json:"-"`
	DynamicCommentID *uint           `gorm:"index" json:"dynamic_comment_id,omitempty"`
	DynamicComment   *DynamicComment `gorm:"foreignKey:DynamicCommentID" json:"-"`
	TargetAuthorID uint       `gorm:"index;not null;default:0" json:"target_author_id"`
	TargetTitle    string     `gorm:"size:255" json:"target_title"`
	TargetSnippet  string     `gorm:"type:text" json:"target_snippet"`
	ReporterID     uint       `gorm:"index;index:idx_report_reporter_created,priority:1;not null" json:"reporter_id"`
	Reporter       User       `gorm:"foreignKey:ReporterID" json:"reporter,omitempty"`
	ReasonType     string     `gorm:"size:32;not null" json:"reason_type"`
	Detail         string     `gorm:"type:text" json:"detail"`
	Status         string     `gorm:"index;index:idx_report_status_created,priority:1;index:idx_report_target_status_created,priority:2;size:32;not null;default:pending" json:"status"`
	HandledBy      *uint      `json:"handled_by,omitempty"`
	HandledAt      *time.Time `json:"handled_at,omitempty"`
	AdminNote      string     `gorm:"type:text" json:"admin_note"`
	AppealStatus   string     `gorm:"index;size:16;not null;default:''" json:"appeal_status"`
	AppealTag      string     `gorm:"size:64" json:"appeal_tag"`
	AppealDetail   string     `gorm:"type:text" json:"appeal_detail"`
	AppealedAt     *time.Time `json:"appealed_at,omitempty"`
	AppealNote     string     `gorm:"type:text" json:"appeal_note"`
	AIReviewStatus string     `gorm:"size:24;not null;default:''" json:"ai_review_status"`
	AIReviewReason string     `gorm:"size:255;not null;default:''" json:"ai_review_reason"`
	AIReviewedAt   *time.Time `json:"ai_reviewed_at,omitempty"`
	CreatedAt      time.Time  `gorm:"index;index:idx_report_status_created,priority:2;index:idx_report_target_status_created,priority:3;index:idx_report_reporter_created,priority:2" json:"created_at"`
}

// AIUsageLog records token usage for each AI moderation/review API invocation.
type AIUsageLog struct {
	ID               uint      `gorm:"primaryKey" json:"id"`
	Scene            string    `gorm:"index;size:32;not null" json:"scene"` // comment_create | report_review
	TargetID         uint      `gorm:"index;not null;default:0" json:"target_id"`
	Model            string    `gorm:"size:128;not null;default:''" json:"model"`
	PromptTokens     int64     `gorm:"not null;default:0" json:"prompt_tokens"`
	CachedTokens     int64     `gorm:"not null;default:0" json:"cached_tokens"`
	CompletionTokens int64     `gorm:"not null;default:0" json:"completion_tokens"`
	TotalTokens      int64     `gorm:"not null;default:0" json:"total_tokens"`
	Success          bool      `gorm:"not null;default:true" json:"success"`
	CreatedAt        time.Time `gorm:"index" json:"created_at"`
}

// AIPricingSetting stores admin-configured RMB unit prices per 1M tokens.
type AIPricingSetting struct {
	ID                         uint      `gorm:"primaryKey" json:"id"`
	InputPricePerMillion       float64   `gorm:"not null;default:0" json:"input_price_per_million"`
	CachedInputPricePerMillion float64   `gorm:"not null;default:0" json:"cached_input_price_per_million"`
	OutputPricePerMillion      float64   `gorm:"not null;default:0" json:"output_price_per_million"`
	UpdatedAt                  time.Time `json:"updated_at"`
}

// Collection represents a user-created study material collection/series.
type Collection struct {
	ID           uint        `gorm:"primaryKey" json:"id"`
	UserID       uint        `gorm:"index;not null" json:"user_id"`
	User         User        `gorm:"foreignKey:UserID" json:"-"`
	Scope        string      `gorm:"index;size:16;not null;default:personal" json:"scope"`
	ParentID     *uint       `gorm:"index" json:"parent_id,omitempty"`
	Parent       *Collection `gorm:"foreignKey:ParentID;constraint:OnDelete:RESTRICT" json:"-"`
	Title        string      `gorm:"size:80;not null" json:"title"`
	Description  string      `gorm:"type:text" json:"description"`
	Status       string      `gorm:"index;size:16;not null;default:active" json:"status"`
	HiddenReason string      `gorm:"size:255;not null;default:''" json:"hidden_reason,omitempty"`
	HiddenAt     *time.Time  `json:"hidden_at,omitempty"`
	HiddenBy     *uint       `json:"hidden_by,omitempty"`
	CreatedAt    time.Time   `gorm:"index" json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
}

// CollectionItem links a material to a user's collection.
type CollectionItem struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	CollectionID uint       `gorm:"uniqueIndex:idx_col_item_col_mat;index;not null" json:"collection_id"`
	Collection   Collection `gorm:"foreignKey:CollectionID" json:"-"`
	MaterialID   uint       `gorm:"uniqueIndex:idx_col_item_col_mat;index;not null" json:"material_id"`
	Material     Material   `gorm:"foreignKey:MaterialID" json:"-"`
	SortOrder    int        `gorm:"not null;default:0" json:"sort_order"`
	CreatedAt    time.Time  `json:"created_at"`
}

// UserFollow records a follower -> following relationship between users.
type UserFollow struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	FollowerID  uint      `gorm:"uniqueIndex:idx_user_follow;index;not null" json:"follower_id"`
	Follower    User      `gorm:"foreignKey:FollowerID" json:"-"`
	FollowingID uint      `gorm:"uniqueIndex:idx_user_follow;index;not null" json:"following_id"`
	Following   User      `gorm:"foreignKey:FollowingID" json:"-"`
	CreatedAt   time.Time `json:"created_at"`
}

// DynamicPost represents a community campus dynamic / study moment post.
type DynamicPost struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	UserID           uint       `gorm:"index;index:idx_dyn_user_status_created,priority:1;not null" json:"user_id"`
	User             User       `gorm:"foreignKey:UserID" json:"-"`
	Content          string     `gorm:"type:text;not null" json:"content"`
	MajorID          *uint      `gorm:"index" json:"major_id,omitempty"`
	Major            *Major     `gorm:"foreignKey:MajorID" json:"-"`
	CourseName       string     `gorm:"index;size:128;not null;default:''" json:"course_name,omitempty"`
	MaterialID       *uint      `gorm:"index" json:"material_id,omitempty"`
	Material         *Material  `gorm:"foreignKey:MaterialID" json:"-"`
	Tags             string     `gorm:"size:255;not null;default:''" json:"-"`
	LikeCount        int64      `gorm:"not null;default:0" json:"like_count"`
	CommentCount     int64      `gorm:"not null;default:0" json:"comment_count"`
	ShareCount       int64      `gorm:"not null;default:0" json:"share_count"`
	Status           string     `gorm:"index;index:idx_dyn_user_status_created,priority:2;index:idx_dyn_status_created,priority:1;size:16;not null;default:active" json:"status"`
	ModerationSource string     `gorm:"size:32;not null;default:''" json:"moderation_source,omitempty"`
	HiddenReason     string     `gorm:"size:255;not null;default:''" json:"hidden_reason,omitempty"`
	HiddenAt         *time.Time `json:"hidden_at,omitempty"`
	HiddenBy         *uint      `json:"hidden_by,omitempty"`
	CreatedAt        time.Time  `gorm:"index;index:idx_dyn_user_status_created,priority:3;index:idx_dyn_status_created,priority:2" json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// DynamicLike records a user's like on a dynamic post.
type DynamicLike struct {
	ID        uint      `gorm:"primaryKey"`
	UserID    uint      `gorm:"uniqueIndex:idx_dyn_like_user_dyn;not null"`
	DynamicID uint      `gorm:"uniqueIndex:idx_dyn_like_user_dyn;index;not null"`
	CreatedAt time.Time
}

// DynamicComment represents a comment or reply on a dynamic post.
type DynamicComment struct {
	ID               uint        `gorm:"primaryKey" json:"id"`
	DynamicID        uint        `gorm:"index;not null" json:"dynamic_id"`
	Dynamic          DynamicPost `gorm:"foreignKey:DynamicID" json:"-"`
	UserID           uint        `gorm:"index;not null" json:"user_id"`
	User             User        `gorm:"foreignKey:UserID" json:"-"`
	RootID           *uint       `gorm:"index" json:"root_id,omitempty"`
	ParentID         *uint       `gorm:"index" json:"parent_id,omitempty"`
	ReplyToUserID    *uint       `json:"reply_to_user_id,omitempty"`
	ReplyToUser      *User       `gorm:"foreignKey:ReplyToUserID" json:"-"`
	Content          string      `gorm:"type:text;not null" json:"content"`
	Status           string      `gorm:"index;size:16;not null;default:active" json:"status"`
	AutoHideImmune   bool        `gorm:"not null;default:false" json:"auto_hide_immune"`
	ModerationSource string      `gorm:"size:32;not null;default:''" json:"moderation_source,omitempty"`
	ModerationReason string      `gorm:"size:255;not null;default:''" json:"moderation_reason,omitempty"`
	AutoHiddenAt     *time.Time  `json:"auto_hidden_at,omitempty"`
	HiddenBy         *uint       `json:"hidden_by,omitempty"`
	LikeCount        int64       `gorm:"not null;default:0" json:"like_count"`
	ReplyCount       int64       `gorm:"not null;default:0" json:"reply_count"`
	ShareCount       int64       `gorm:"not null;default:0" json:"share_count"`
	CreatedAt        time.Time   `gorm:"index" json:"created_at"`
	UpdatedAt        time.Time   `json:"updated_at"`
}

// DynamicCommentLike records a user's like on a dynamic comment.
type DynamicCommentLike struct {
	ID               uint      `gorm:"primaryKey"`
	UserID           uint      `gorm:"uniqueIndex:idx_dcl_user_cmt;not null"`
	DynamicCommentID uint      `gorm:"uniqueIndex:idx_dcl_user_cmt;index;not null"`
	CreatedAt        time.Time
}

// ModerationLog records hide, restore, and delete operations for auditability.
type ModerationLog struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	TargetType     string    `gorm:"index;index:idx_modlog_target;size:24;not null" json:"target_type"`
	TargetID       uint      `gorm:"index;index:idx_modlog_target;not null" json:"target_id"`
	TargetSnapshot string    `gorm:"size:255;not null;default:''" json:"target_snapshot"`
	Action         string    `gorm:"index;size:24;not null" json:"action"`
	OperatorID     *uint     `gorm:"index;index:idx_modlog_operator_created,priority:1" json:"operator_id,omitempty"`
	OperatorName   string    `gorm:"size:64;not null;default:''" json:"operator_name"`
	Source         string    `gorm:"size:32;not null;default:''" json:"source"`
	Reason         string    `gorm:"size:255;not null;default:''" json:"reason"`
	CreatedAt      time.Time `gorm:"index;index:idx_modlog_operator_created,priority:2" json:"created_at"`
}

// AuditLog is the cross-cutting security audit trail for admin actions,
// authentication events and key user operations.
type AuditLog struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	Category    string    `gorm:"index:idx_audit_category_created,priority:1;size:24;not null" json:"category"`
	Action      string    `gorm:"index:idx_audit_action_created,priority:1;size:64;not null" json:"action"`
	Result      string    `gorm:"index;size:16;not null;default:'success'" json:"result"`
	ActorID     *uint     `gorm:"index:idx_audit_actor_created,priority:1" json:"actor_id,omitempty"`
	ActorName   string    `gorm:"size:64;not null;default:''" json:"actor_name"`
	ActorRole   string    `gorm:"size:16;not null;default:''" json:"actor_role"`
	TargetType  string    `gorm:"index:idx_audit_target,priority:1;size:32;not null;default:''" json:"target_type"`
	TargetID    uint      `gorm:"index:idx_audit_target,priority:2;not null;default:0" json:"target_id"`
	TargetLabel string    `gorm:"size:255;not null;default:''" json:"target_label"`
	Reason      string    `gorm:"size:512;not null;default:''" json:"reason"`
	Detail      string    `gorm:"type:text" json:"detail"`
	IP          string    `gorm:"size:64;not null;default:''" json:"ip"`
	UserAgent   string    `gorm:"size:255;not null;default:''" json:"user_agent"`
	RequestID   string    `gorm:"index;size:64;not null;default:''" json:"request_id"`
	CreatedAt   time.Time `gorm:"index:idx_audit_category_created,priority:2;index:idx_audit_action_created,priority:2;index:idx_audit_actor_created,priority:2;index" json:"created_at"`
}

// Announcement represents a platform-wide announcement published by admins.
type Announcement struct {
	ID          uint       `gorm:"primaryKey" json:"id"`
	Title       string     `gorm:"size:160;not null" json:"title"`
	Content     string     `gorm:"type:text;not null" json:"content"`
	Level       string     `gorm:"size:16;not null;default:info" json:"level"` // info | important | feature
	IsPinned    bool       `gorm:"index;not null;default:false" json:"is_pinned"`
	IsPublished bool       `gorm:"index;not null;default:false" json:"is_published"`
	PublishedAt *time.Time `gorm:"index" json:"published_at,omitempty"`
	CreatedBy   uint       `gorm:"index;not null" json:"created_by"`
	UpdatedBy   *uint      `json:"updated_by,omitempty"`
	CreatedAt   time.Time  `gorm:"index" json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// AnnouncementRead tracks which announcements a user has read.
type AnnouncementRead struct {
	ID             uint      `gorm:"primaryKey" json:"id"`
	UserID         uint      `gorm:"uniqueIndex:idx_ann_read_user_ann;not null" json:"user_id"`
	AnnouncementID uint      `gorm:"uniqueIndex:idx_ann_read_user_ann;index;not null" json:"announcement_id"`
	ReadAt         time.Time `gorm:"not null" json:"read_at"`
}

// Notification represents a one-way site inbox message delivered to a user.
// There is no user-to-user direct messaging; notifications are system/event-driven
// or sent as official one-way notices by admins.
type Notification struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	RecipientID      uint       `gorm:"index:idx_notif_recipient_read_created,priority:1;index:idx_notif_dedupe,priority:1;not null" json:"recipient_id"`
	ActorID          *uint      `gorm:"index;index:idx_notif_dedupe,priority:3" json:"actor_id,omitempty"`
	ActorName        string     `gorm:"size:64;not null;default:''" json:"actor_name"`
	Type             string     `gorm:"index;index:idx_notif_dedupe,priority:2;size:32;not null" json:"type"`
	Category         string     `gorm:"index;size:16;not null;default:system" json:"category"`
	Title            string     `gorm:"size:160;not null" json:"title"`
	Content          string     `gorm:"type:text" json:"content"`
	TargetType       string     `gorm:"index:idx_notif_dedupe,priority:4;size:32;not null;default:''" json:"target_type"`
	TargetID         uint       `gorm:"index:idx_notif_dedupe,priority:5;not null;default:0" json:"target_id"`
	ExtraJSON        string     `gorm:"type:text" json:"extra_json,omitempty"`
	IsRead           bool       `gorm:"index:idx_notif_recipient_read_created,priority:2;not null;default:false" json:"is_read"`
	ReadAt           *time.Time `json:"read_at,omitempty"`
	CreatedByAdminID *uint      `gorm:"index" json:"created_by_admin_id,omitempty"`
	CreatedAt        time.Time  `gorm:"index:idx_notif_recipient_read_created,priority:3;index" json:"created_at"`
}
