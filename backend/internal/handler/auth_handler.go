package handler

import (
	"context"
	"errors"
	"fmt"
	"hrbust-nekohub/internal/audit"
	"hrbust-nekohub/internal/config"
	"hrbust-nekohub/internal/middleware"
	"hrbust-nekohub/internal/model"
	"hrbust-nekohub/internal/moderation"
	"hrbust-nekohub/internal/pkg/jwtutil"
	"hrbust-nekohub/internal/pkg/mailer"
	"hrbust-nekohub/internal/pkg/s3util"
	"hrbust-nekohub/internal/ratelimit"
	"hrbust-nekohub/internal/verification"
	"net/http"
	"net/mail"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxAvatarSizeBytes int64 = 5 * 1024 * 1024 // 5 MB

// A precomputed bcrypt hash keeps unknown-account logins roughly as slow as
// real password checks, reducing email enumeration through timing.
var dummyPasswordHash = func() []byte {
	h, err := bcrypt.GenerateFromPassword([]byte("nekohub-timing-equalizer"), bcrypt.DefaultCost)
	if err != nil {
		return nil
	}
	return h
}()

var allowedAvatarExts = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
}

type AuthHandler struct {
	db         *gorm.DB
	cfg        *config.Config
	mailer     *mailer.Mailer
	s3Pool     *s3util.Pool
	verifySvc  *verification.Service
	loginGuard *ratelimit.FailureGuard
	audit      *audit.Recorder
	modSvc     *moderation.Service
}

func NewAuthHandler(db *gorm.DB, cfg *config.Config, m *mailer.Mailer, pool *s3util.Pool) *AuthHandler {
	return &AuthHandler{db: db, cfg: cfg, mailer: m, s3Pool: pool}
}

func (h *AuthHandler) WithVerification(svc *verification.Service) *AuthHandler {
	h.verifySvc = svc
	return h
}

func (h *AuthHandler) WithRateLimit(guard *ratelimit.FailureGuard) *AuthHandler {
	h.loginGuard = guard
	return h
}

func (h *AuthHandler) WithAudit(rec *audit.Recorder) *AuthHandler {
	h.audit = rec
	return h
}

func (h *AuthHandler) WithModeration(modSvc *moderation.Service) *AuthHandler {
	h.modSvc = modSvc
	return h
}

func (h *AuthHandler) moderateNickname(c *gin.Context, nickname string) bool {
	if h.modSvc == nil {
		return true
	}
	outcome := h.modSvc.EvaluateBeforeCreate(c.Request.Context(), nickname)
	switch outcome.Decision {
	case moderation.DecisionReject:
		c.JSON(http.StatusBadRequest, gin.H{
			"error": fmt.Sprintf("昵称未通过安全审核（%s），请修改后重试", outcome.Reason),
		})
		return false
	case moderation.DecisionRetry:
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"error": "昵称审核服务响应超时，请稍后重试",
		})
		return false
	case moderation.DecisionHide:
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "昵称暂未通过安全审核，请换一个昵称重试",
		})
		return false
	}
	return true
}

type sendCodeReq struct {
	Email string `json:"email" binding:"required"`
}

func (h *AuthHandler) SendCode(c *gin.Context) {
	var req sendCodeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入有效的邮箱地址"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if _, err := mail.ParseAddress(email); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "邮箱格式不正确"})
		return
	}

	var existingUser model.User
	if err := h.db.Where("email = ?", email).First(&existingUser).Error; err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "该邮箱已注册，请直接登录"})
		return
	}

	// 60-second rate limit per email for registration codes
	var recent model.EmailCode
	if err := h.db.Where("email = ? AND purpose = ? AND created_at > ?", email, model.EmailCodePurposeRegister, time.Now().Add(-60*time.Second)).
		Order("created_at DESC").First(&recent).Error; err == nil {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "发送过于频繁，请 60 秒后再试"})
		return
	}

	code, err := verification.Generate6DigitCode()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成验证码失败"})
		return
	}

	if !h.mailer.Enabled() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "邮件发送服务暂不可用，请联系管理员处理"})
		return
	}

	if err := h.mailer.SendVerificationCode(c.Request.Context(), email, code); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "验证码邮件发送失败，请稍后重试"})
		return
	}

	record := model.EmailCode{
		Email:     email,
		CodeHash:  verification.HashCode(email, code),
		Purpose:   model.EmailCodePurposeRegister,
		ExpiresAt: time.Now().Add(10 * time.Minute),
	}
	if err := h.db.Create(&record).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存验证码失败"})
		return
	}

	h.audit.Record(c, audit.Event{
		Category:    "auth",
		Action:      "auth.send_code",
		Result:      "success",
		TargetType:  "email",
		TargetLabel: audit.MaskEmail(email),
	})
	c.JSON(http.StatusOK, gin.H{"message": "验证码已发送至你的邮箱，10 分钟内有效"})
}

type registerReq struct {
	Email           string `json:"email" binding:"required"`
	Code            string `json:"code" binding:"required"`
	Password        string `json:"password" binding:"required"`
	ConfirmPassword string `json:"confirm_password" binding:"required"`
	Nickname        string `json:"nickname" binding:"required"`
	MajorID         uint   `json:"major_id" binding:"required"`
	Grade           int    `json:"grade" binding:"required"`
	AgreePrivacy    bool   `json:"agree_privacy"`
	PrivacyVersion  string `json:"privacy_version"`
}

func (h *AuthHandler) validatePasswordPair(email, password, confirm string) string {
	minLen := 8
	if h != nil && h.cfg != nil && h.cfg.PasswordMinLength > 0 {
		minLen = h.cfg.PasswordMinLength
	}
	if len(password) > 72 {
		return "密码长度不能超过 72 个字节"
	}
	if len([]rune(password)) < minLen {
		return fmt.Sprintf("密码长度至少为 %d 位", minLen)
	}
	if password != confirm {
		return "两次输入的密码不一致"
	}
	hasLetter, hasDigit := false, false
	for _, r := range password {
		if unicode.IsLetter(r) {
			hasLetter = true
		}
		if unicode.IsDigit(r) {
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return "密码需同时包含字母和数字"
	}
	if email != "" {
		local := strings.SplitN(strings.ToLower(strings.TrimSpace(email)), "@", 2)[0]
		if len(local) >= 3 && strings.EqualFold(local, password) {
			return "密码不能与邮箱前缀相同"
		}
	}
	return ""
}

func validateNickname(raw string) (string, string) {
	nickname := strings.TrimSpace(raw)
	if len([]rune(nickname)) < 2 || len([]rune(nickname)) > 20 {
		return "", "昵称长度需在 2 到 20 个字符之间"
	}
	return nickname, ""
}

func (h *AuthHandler) findMajorAndValidateGrade(majorID uint, grade int) (*model.Major, string) {
	if grade < 1 || grade > 5 {
		return nil, "请选择有效的年级（大一至大四、已毕业）"
	}
	var major model.Major
	if err := h.db.First(&major, majorID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "所选专业不存在"
		}
		return nil, "查询专业信息失败"
	}
	return &major, ""
}

func (h *AuthHandler) Register(c *gin.Context) {
	var req registerReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写完整的注册信息"})
		return
	}
	if !req.AgreePrivacy {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请先阅读并同意《隐私协议》与《用户协议》"})
		return
	}
	if ver := strings.TrimSpace(req.PrivacyVersion); ver != "" && ver != model.CurrentPrivacyPolicyVersion {
		c.JSON(http.StatusBadRequest, gin.H{"error": "隐私协议版本已更新，请刷新页面后重新确认"})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	code := strings.TrimSpace(req.Code)
	if _, err := mail.ParseAddress(email); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "邮箱格式不正确"})
		return
	}
	if h.loginGuard != nil {
		if ok, retry := h.loginGuard.Allow(email); !ok {
			writeRateLimited(c, "验证码尝试过于频繁，请稍后再试", retry)
			return
		}
	}
	if pwErr := h.validatePasswordPair(email, req.Password, req.ConfirmPassword); pwErr != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": pwErr})
		return
	}
	nickname, nickErr := validateNickname(req.Nickname)
	if nickErr != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": nickErr})
		return
	}
	major, metaErr := h.findMajorAndValidateGrade(req.MajorID, req.Grade)
	if metaErr != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": metaErr})
		return
	}

	var existing model.User
	if err := h.db.Where("email = ?", email).First(&existing).Error; err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "该邮箱已注册"})
		return
	}

	var emailCode model.EmailCode
	err := h.db.Where("email = ? AND purpose = ? AND used = ? AND expires_at > ?", email, model.EmailCodePurposeRegister, false, time.Now()).
		Order("created_at DESC").First(&emailCode).Error
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "验证码无效或已过期，请重新获取"})
		return
	}
	if emailCode.CodeHash != verification.HashCode(email, code) {
		if h.loginGuard != nil {
			h.loginGuard.RecordFailure(email)
		}
		h.recordAuthFailure(c, "auth.register", email, "验证码错误", "failure")
		c.JSON(http.StatusBadRequest, gin.H{"error": "验证码错误"})
		return
	}
	if !h.moderateNickname(c, nickname) {
		return
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码加密失败"})
		return
	}

	agreedAt := time.Now()
	user := model.User{
		Email:                email,
		PasswordHash:         string(pwHash),
		Nickname:             nickname,
		MajorID:              &major.ID,
		Grade:                req.Grade,
		Role:                 model.RoleUser,
		IsVerified:           false,
		IsBanned:             false,
		PasswordChangedAt:    &agreedAt,
		PrivacyPolicyVersion: model.CurrentPrivacyPolicyVersion,
		PrivacyAgreedAt:      &agreedAt,
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.EmailCode{}).
			Where("id = ? AND used = ?", emailCode.ID, false).
			Update("used", true)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("verification code already used")
		}
		return tx.Create(&user).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "注册失败，请稍后重试"})
		return
	}
	user.Major = major

	if h.loginGuard != nil {
		h.loginGuard.Reset(email)
	}
	h.audit.Record(c, audit.Event{
		Category:    "auth",
		Action:      "auth.register",
		Result:      "success",
		TargetType:  "user",
		TargetID:    user.ID,
		TargetLabel: user.Nickname,
	})

	token, err := jwtutil.Generate(h.cfg.JWTSecret, user.ID, user.Role, h.ttlForRole(user.Role))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "登录状态创建失败，请重试"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"token": token,
		"user":  userDTO(&user),
	})
}

type loginReq struct {
	Email    string `json:"email" binding:"required"`
	Password string `json:"password" binding:"required"`
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req loginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入邮箱和密码"})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if h.loginGuard != nil {
		if ok, retry := h.loginGuard.Allow(email); !ok {
			h.recordAuthFailure(c, "auth.login_failed", email, "账号暂时锁定", "denied")
			writeRateLimited(c, "登录尝试过于频繁，请稍后再试", retry)
			return
		}
	}

	var user model.User
	if err := h.db.Preload("Major").Where("email = ?", email).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Burn comparable time on unknown accounts to reduce enumeration.
			_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(req.Password))
			h.noteLoginFailure(c, email, "用户不存在")
			c.JSON(http.StatusUnauthorized, gin.H{"error": "邮箱或密码错误"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "登录查询失败"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		h.noteLoginFailure(c, email, "密码错误")
		c.JSON(http.StatusUnauthorized, gin.H{"error": "邮箱或密码错误"})
		return
	}

	token, err := jwtutil.Generate(h.cfg.JWTSecret, user.ID, user.Role, h.ttlForRole(user.Role))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "登录状态创建失败，请重试"})
		return
	}
	if h.loginGuard != nil {
		h.loginGuard.Reset(email)
	}
	h.audit.Record(c, audit.Event{
		Category:    "auth",
		Action:      "auth.login",
		Result:      "success",
		TargetType:  "user",
		TargetID:    user.ID,
		TargetLabel: user.Nickname,
	})

	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"user":  userDTO(&user),
	})
}

func (h *AuthHandler) ttlForRole(role string) time.Duration {
	if role == model.RoleAdmin && h.cfg != nil && h.cfg.AdminJWTTTL > 0 {
		return h.cfg.AdminJWTTTL
	}
	if h.cfg != nil && h.cfg.JWTTTL > 0 {
		return h.cfg.JWTTTL
	}
	return 7 * 24 * time.Hour
}

func (h *AuthHandler) noteLoginFailure(c *gin.Context, email, reason string) {
	if h.loginGuard != nil {
		h.loginGuard.RecordFailure(email)
	}
	h.recordAuthFailure(c, "auth.login_failed", email, reason, "failure")
}

func (h *AuthHandler) recordAuthFailure(c *gin.Context, action, email, reason, result string) {
	h.audit.Record(c, audit.Event{
		Category:    "auth",
		Action:      action,
		Result:      result,
		TargetType:  "email",
		TargetLabel: audit.MaskEmail(email),
		Reason:      reason,
	})
}

func writeRateLimited(c *gin.Context, message string, retry time.Duration) {
	seconds := int((retry + time.Second - 1) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	c.Header("Retry-After", strconv.Itoa(seconds))
	c.JSON(http.StatusTooManyRequests, gin.H{
		"error":               message,
		"retry_after_seconds": seconds,
	})
}

type betterHRBUSTAssertionReq struct {
	ClientToken string `json:"client_token" binding:"required"`
}

func maskEmailAddress(raw string) string {
	trimmed := strings.TrimSpace(raw)
	at := strings.IndexByte(trimmed, '@')
	if at <= 0 {
		return ""
	}
	local := trimmed[:at]
	domain := trimmed[at:]
	runes := []rune(local)
	switch {
	case len(runes) <= 1:
		return "*" + domain
	case len(runes) == 2:
		return string(runes[0]) + "*" + domain
	default:
		return string(runes[:2]) + "***" + domain
	}
}

// DetectBetterHRBUSTAccount 校验客户端签名的学号凭证，并以服务端 STUDENT_ID_HASH_SALT 比对哈希判断是否存在已绑定账号。
func (h *AuthHandler) DetectBetterHRBUSTAccount(c *gin.Context) {
	if h.verifySvc == nil {
		c.JSON(http.StatusOK, gin.H{"matched": false, "available": false})
		return
	}
	var req betterHRBUSTAssertionReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供客户端学号凭证"})
		return
	}
	studentID, err := h.verifySvc.VerifyClientAssertion(verification.PurposeClientDetect, req.ClientToken, false)
	if err != nil {
		if errors.Is(err, verification.ErrProviderUnavailable) {
			c.JSON(http.StatusOK, gin.H{"matched": false, "available": false})
			return
		}
		writeVerificationError(c, err)
		return
	}
	studentHash, err := verification.HashStudentID(h.cfg.StudentIDHashSalt, studentID)
	if err != nil {
		writeVerificationError(c, err)
		return
	}

	var user model.User
	if err := h.db.Where("student_id_hash = ?", studentHash).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusOK, gin.H{"matched": false, "available": true})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询绑定账号失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"matched":   true,
		"available": true,
		"account": gin.H{
			"id":           user.ID,
			"nickname":     user.Nickname,
			"avatar_url":   user.AvatarURL(),
			"email_masked": maskEmailAddress(user.Email),
			"is_verified":  user.IsVerified,
			"is_banned":    user.IsBanned,
			"badge":        user.BadgeKind(),
			"badge_label":  user.BadgeLabel(),
		},
	})
}

// QuickLoginBetterHRBUST 校验客户端单次签名的学号快捷登录凭证，比对加盐哈希后直接签发 NekoHub 会话。
func (h *AuthHandler) QuickLoginBetterHRBUST(c *gin.Context) {
	if h.verifySvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "BetterHRBUST 快捷登录暂不可用"})
		return
	}
	var req betterHRBUSTAssertionReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供快捷登录凭证"})
		return
	}
	studentID, err := h.verifySvc.VerifyClientAssertion(verification.PurposeQuickLogin, req.ClientToken, true)
	if err != nil {
		writeVerificationError(c, err)
		return
	}
	studentHash, err := verification.HashStudentID(h.cfg.StudentIDHashSalt, studentID)
	if err != nil {
		writeVerificationError(c, err)
		return
	}

	var user model.User
	if err := h.db.Preload("Major").Where("student_id_hash = ? AND is_verified = ?", studentHash, true).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "该学号尚未绑定任何理工猫咖账号"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "快捷登录查询失败"})
		return
	}

	h.audit.Record(c, audit.Event{
		Category:    "auth",
		Action:      "auth.betterhrbust",
		Result:      "success",
		TargetType:  "user",
		TargetID:    user.ID,
		TargetLabel: user.Nickname,
	})

	token, err := jwtutil.Generate(h.cfg.JWTSecret, user.ID, user.Role, h.ttlForRole(user.Role))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "登录状态创建失败，请重试"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"user":  userDTO(&user),
	})
}

func (h *AuthHandler) sendExistingUserCode(c *gin.Context, purpose string, sendFn func(context.Context, string, string) error) {
	var req sendCodeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入有效的邮箱地址"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if _, err := mail.ParseAddress(email); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "邮箱格式不正确"})
		return
	}
	if h.db == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "服务暂不可用"})
		return
	}

	var existingUser model.User
	if err := h.db.Where("email = ?", email).First(&existingUser).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "该邮箱尚未注册，请先注册"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询账号失败"})
		return
	}

	var recent model.EmailCode
	if err := h.db.Where("email = ? AND purpose = ? AND created_at > ?", email, purpose, time.Now().Add(-60*time.Second)).
		Order("created_at DESC").First(&recent).Error; err == nil {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "发送过于频繁，请 60 秒后再试"})
		return
	}

	code, err := verification.Generate6DigitCode()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "生成验证码失败"})
		return
	}

	if !h.mailer.Enabled() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "邮件发送服务暂不可用，请联系管理员处理"})
		return
	}

	if err := sendFn(c.Request.Context(), email, code); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "验证码邮件发送失败，请稍后重试"})
		return
	}

	record := model.EmailCode{
		UserID:    &existingUser.ID,
		Email:     email,
		CodeHash:  verification.HashCode(email, code),
		Purpose:   purpose,
		ExpiresAt: time.Now().Add(10 * time.Minute),
	}
	if err := h.db.Create(&record).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存验证码失败"})
		return
	}

	h.audit.Record(c, audit.Event{
		Category:    "auth",
		Action:      "auth.send_code",
		Result:      "success",
		TargetType:  "email",
		TargetLabel: audit.MaskEmail(email),
	})
	c.JSON(http.StatusOK, gin.H{"message": "验证码已发送至你的邮箱，10 分钟内有效"})
}

func (h *AuthHandler) SendLoginCode(c *gin.Context) {
	h.sendExistingUserCode(c, model.EmailCodePurposeLogin, h.mailer.SendLoginCode)
}

type loginCodeReq struct {
	Email string `json:"email" binding:"required"`
	Code  string `json:"code" binding:"required"`
}

func (h *AuthHandler) LoginWithCode(c *gin.Context) {
	var req loginCodeReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入邮箱和验证码"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	code := strings.TrimSpace(req.Code)
	if _, err := mail.ParseAddress(email); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "邮箱格式不正确"})
		return
	}
	if h.loginGuard != nil {
		if ok, retry := h.loginGuard.Allow(email); !ok {
			h.recordAuthFailure(c, "auth.login_code", email, "账号暂时锁定", "denied")
			writeRateLimited(c, "登录尝试过于频繁，请稍后再试", retry)
			return
		}
	}
	if len(code) != 6 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入 6 位数字验证码"})
		return
	}

	var user model.User
	if err := h.db.Preload("Major").Where("email = ?", email).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			h.noteLoginFailure(c, email, "用户不存在")
			c.JSON(http.StatusNotFound, gin.H{"error": "该邮箱尚未注册，请先注册"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "登录查询失败"})
		return
	}

	var emailCode model.EmailCode
	if err := h.db.Where("email = ? AND purpose = ? AND used = ? AND expires_at > ?", email, model.EmailCodePurposeLogin, false, time.Now()).
		Order("created_at DESC").First(&emailCode).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "验证码无效或已过期，请重新获取"})
		return
	}
	if emailCode.CodeHash != verification.HashCode(email, code) {
		h.noteLoginFailure(c, email, "验证码错误")
		c.JSON(http.StatusBadRequest, gin.H{"error": "验证码错误"})
		return
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.EmailCode{}).
			Where("id = ? AND used = ?", emailCode.ID, false).
			Update("used", true)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("verification code already used")
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "验证码已被使用，请重新获取"})
		return
	}

	if h.loginGuard != nil {
		h.loginGuard.Reset(email)
	}
	h.audit.Record(c, audit.Event{
		Category:    "auth",
		Action:      "auth.login_code",
		Result:      "success",
		TargetType:  "user",
		TargetID:    user.ID,
		TargetLabel: user.Nickname,
	})

	token, err := jwtutil.Generate(h.cfg.JWTSecret, user.ID, user.Role, h.ttlForRole(user.Role))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "登录状态创建失败，请重试"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"token": token,
		"user":  userDTO(&user),
	})
}

func (h *AuthHandler) SendResetPasswordCode(c *gin.Context) {
	h.sendExistingUserCode(c, model.EmailCodePurposeResetPassword, h.mailer.SendPasswordResetCode)
}

type resetPasswordReq struct {
	Email           string `json:"email" binding:"required"`
	Code            string `json:"code" binding:"required"`
	NewPassword     string `json:"new_password" binding:"required"`
	ConfirmPassword string `json:"confirm_password" binding:"required"`
}

func (h *AuthHandler) ResetPassword(c *gin.Context) {
	var req resetPasswordReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写完整的重置密码信息"})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	code := strings.TrimSpace(req.Code)
	if _, err := mail.ParseAddress(email); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "邮箱格式不正确"})
		return
	}
	if h.loginGuard != nil {
		if ok, retry := h.loginGuard.Allow(email); !ok {
			h.recordAuthFailure(c, "auth.reset_password", email, "账号暂时锁定", "denied")
			writeRateLimited(c, "重置密码请求过于频繁，请稍后再试", retry)
			return
		}
	}
	if len(code) != 6 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入 6 位数字验证码"})
		return
	}
	if pwErr := h.validatePasswordPair(email, req.NewPassword, req.ConfirmPassword); pwErr != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": pwErr})
		return
	}

	var user model.User
	if err := h.db.Where("email = ?", email).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "该邮箱尚未注册"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "查询账号失败"})
		return
	}

	var emailCode model.EmailCode
	if err := h.db.Where("email = ? AND purpose = ? AND used = ? AND expires_at > ?", email, model.EmailCodePurposeResetPassword, false, time.Now()).
		Order("created_at DESC").First(&emailCode).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "验证码无效或已过期，请重新获取"})
		return
	}
	if emailCode.CodeHash != verification.HashCode(email, code) {
		h.noteLoginFailure(c, email, "重置验证码错误")
		c.JSON(http.StatusBadRequest, gin.H{"error": "验证码错误"})
		return
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码加密失败"})
		return
	}

	changedAt := time.Now()
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.EmailCode{}).
			Where("id = ? AND used = ?", emailCode.ID, false).
			Update("used", true)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("verification code already used")
		}
		return tx.Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
			"password_hash":       string(pwHash),
			"password_changed_at": changedAt,
		}).Error
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "重置密码失败，请稍后重试"})
		return
	}

	if h.loginGuard != nil {
		h.loginGuard.Reset(email)
	}
	h.audit.Record(c, audit.Event{
		Category:    "auth",
		Action:      "auth.reset_password",
		Result:      "success",
		TargetType:  "user",
		TargetID:    user.ID,
		TargetLabel: user.Nickname,
	})

	c.JSON(http.StatusOK, gin.H{"message": "密码已重置，请使用新密码登录"})
}

type changePasswordReq struct {
	CurrentPassword string `json:"current_password" binding:"required"`
	NewPassword     string `json:"new_password" binding:"required"`
	ConfirmPassword string `json:"confirm_password" binding:"required"`
}

func (h *AuthHandler) ChangePassword(c *gin.Context) {
	var req changePasswordReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写完整的密码信息"})
		return
	}
	user := middleware.CurrentUser(c)
	if user == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "请先登录"})
		return
	}
	if pwErr := h.validatePasswordPair(user.Email, req.NewPassword, req.ConfirmPassword); pwErr != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": pwErr})
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.CurrentPassword)); err != nil {
		h.audit.Record(c, audit.Event{
			Category:    "auth",
			Action:      "auth.change_password",
			Result:      "failure",
			TargetType:  "user",
			TargetID:    user.ID,
			TargetLabel: user.Nickname,
			Reason:      "当前密码错误",
		})
		c.JSON(http.StatusBadRequest, gin.H{"error": "当前密码错误"})
		return
	}

	pwHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码加密失败"})
		return
	}
	changedAt := time.Now()
	if err := h.db.Model(user).Updates(map[string]any{
		"password_hash":       string(pwHash),
		"password_changed_at": changedAt,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "修改密码失败，请稍后重试"})
		return
	}
	user.PasswordHash = string(pwHash)
	user.PasswordChangedAt = &changedAt
	h.audit.Record(c, audit.Event{
		Category:    "auth",
		Action:      "auth.change_password",
		Result:      "success",
		TargetType:  "user",
		TargetID:    user.ID,
		TargetLabel: user.Nickname,
	})

	c.JSON(http.StatusOK, gin.H{"message": "密码已更新"})
}

func (h *AuthHandler) Me(c *gin.Context) {
	user := middleware.CurrentUser(c)
	c.JSON(http.StatusOK, gin.H{"user": userDTO(user)})
}

type agreePrivacyReq struct {
	Version string `json:"version"`
}

func (h *AuthHandler) AgreePrivacy(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var req agreePrivacyReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数格式不正确"})
		return
	}
	ver := strings.TrimSpace(req.Version)
	if ver != "" && ver != model.CurrentPrivacyPolicyVersion {
		c.JSON(http.StatusConflict, gin.H{"error": "隐私协议版本已更新，请刷新页面后重新确认"})
		return
	}
	now := time.Now()
	if err := h.db.Model(user).Updates(map[string]any{
		"privacy_policy_version": model.CurrentPrivacyPolicyVersion,
		"privacy_agreed_at":      now,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存隐私协议同意状态失败"})
		return
	}
	user.PrivacyPolicyVersion = model.CurrentPrivacyPolicyVersion
	user.PrivacyAgreedAt = &now
	c.JSON(http.StatusOK, gin.H{"user": userDTO(user)})
}

type incentiveBadge struct {
	Level string `json:"level"`
	Label string `json:"label"`
	Hint  string `json:"hint"`
}

func computeIncentiveBadge(uploads, downloads, likes int64) incentiveBadge {
	score := uploads*20 + downloads + likes*3
	switch {
	case score >= 500 || uploads >= 15:
		return incentiveBadge{Level: "luminary", Label: "理工之光", Hint: "累计分享众多优质资料，照亮全校同学的期末周"}
	case score >= 150 || uploads >= 6:
		return incentiveBadge{Level: "prolific", Label: "高产猫娘", Hint: "持续输出高价值课程资料，社区中坚力量"}
	case score >= 30 || uploads >= 2:
		return incentiveBadge{Level: "helper", Label: "热心学长", Hint: "积极分享学习笔记，帮助同学们少走弯路"}
	default:
		return incentiveBadge{Level: "newcomer", Label: "萌新学者", Hint: ""}
	}
}

func (h *AuthHandler) MyStats(c *gin.Context) {
	user := middleware.CurrentUser(c)
	var agg struct {
		UploadCount    int64
		TotalDownloads int64
		TotalLikes     int64
		TotalFavorites int64
	}
	if err := h.db.Model(&model.Material{}).
		Where("uploader_id = ? AND status = ?", user.ID, model.MaterialStatusActive).
		Select("COUNT(*) AS upload_count, COALESCE(SUM(download_count), 0) AS total_downloads, COALESCE(SUM(like_count), 0) AS total_likes, COALESCE(SUM(favorite_count), 0) AS total_favorites").
		Scan(&agg).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "统计个人贡献失败"})
		return
	}

	var commentCount int64
	_ = h.db.Model(&model.Comment{}).
		Where("user_id = ? AND status = ?", user.ID, model.CommentStatusActive).
		Count(&commentCount).Error

	c.JSON(http.StatusOK, gin.H{
		"upload_count":    agg.UploadCount,
		"total_downloads": agg.TotalDownloads,
		"total_likes":     agg.TotalLikes,
		"total_favorites": agg.TotalFavorites,
		"comment_count":   commentCount,
		"badge":           computeIncentiveBadge(agg.UploadCount, agg.TotalDownloads, agg.TotalLikes),
	})
}

type updateProfileReq struct {
	Nickname *string `json:"nickname"`
	MajorID  uint    `json:"major_id" binding:"required"`
	Grade    int     `json:"grade" binding:"required"`
}

func (h *AuthHandler) UpdateProfile(c *gin.Context) {
	var req updateProfileReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择完整的专业与年级信息"})
		return
	}
	major, metaErr := h.findMajorAndValidateGrade(req.MajorID, req.Grade)
	if metaErr != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": metaErr})
		return
	}

	user := middleware.CurrentUser(c)
	updates := map[string]any{
		"major_id": major.ID,
		"grade":    req.Grade,
	}
	if req.Nickname != nil {
		nickname, nickErr := validateNickname(*req.Nickname)
		if nickErr != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": nickErr})
			return
		}
		if user.Role != model.RoleAdmin && nickname != user.Nickname {
			if !h.moderateNickname(c, nickname) {
				return
			}
		}
		updates["nickname"] = nickname
		user.Nickname = nickname
	}

	if err := h.db.Model(user).Updates(updates).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存个人设置失败"})
		return
	}
	user.MajorID = &major.ID
	user.Major = major
	user.Grade = req.Grade

	c.JSON(http.StatusOK, gin.H{
		"message": "个人设置已保存",
		"user":    userDTO(user),
	})
}

type updateSpacePrivacyReq struct {
	AllowSpaceView  *bool `json:"allow_space_view"`
	ShowUploads     *bool `json:"show_uploads"`
	ShowCollections *bool `json:"show_collections"`
	ShowLikes       *bool `json:"show_likes"`
	ShowFavorites   *bool `json:"show_favorites"`
	ShowDynamics    *bool `json:"show_dynamics"`
	ShowFollowing   *bool `json:"show_following"`
	ShowFollowers   *bool `json:"show_followers"`
}

func (h *AuthHandler) UpdateSpacePrivacy(c *gin.Context) {
	var req updateSpacePrivacyReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的隐私设置参数"})
		return
	}

	user := middleware.CurrentUser(c)
	updates := map[string]any{}
	if req.AllowSpaceView != nil {
		updates["allow_space_view"] = *req.AllowSpaceView
		user.AllowSpaceView = *req.AllowSpaceView
	}
	if req.ShowUploads != nil {
		updates["show_uploads"] = *req.ShowUploads
		user.ShowUploads = *req.ShowUploads
	}
	if req.ShowCollections != nil {
		updates["show_collections"] = *req.ShowCollections
		user.ShowCollections = *req.ShowCollections
	}
	if req.ShowLikes != nil {
		updates["show_likes"] = *req.ShowLikes
		user.ShowLikes = *req.ShowLikes
	}
	if req.ShowFavorites != nil {
		updates["show_favorites"] = *req.ShowFavorites
		user.ShowFavorites = *req.ShowFavorites
	}
	if req.ShowDynamics != nil {
		updates["show_dynamics"] = *req.ShowDynamics
		user.ShowDynamics = *req.ShowDynamics
	}
	if req.ShowFollowing != nil {
		updates["show_following"] = *req.ShowFollowing
		user.ShowFollowing = *req.ShowFollowing
	}
	if req.ShowFollowers != nil {
		updates["show_followers"] = *req.ShowFollowers
		user.ShowFollowers = *req.ShowFollowers
	}

	if len(updates) > 0 {
		if err := h.db.Model(user).Updates(updates).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "保存空间隐私设置失败"})
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "空间隐私设置已保存",
		"user":    userDTO(user),
	})
}

type presignAvatarReq struct {
	FileName    string `json:"file_name" binding:"required"`
	FileSize    int64  `json:"file_size" binding:"required"`
	ContentType string `json:"content_type"`
}

func (h *AuthHandler) PresignAvatarUpload(c *gin.Context) {
	var req presignAvatarReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供有效的头像文件信息"})
		return
	}
	if req.FileSize <= 0 || req.FileSize > maxAvatarSizeBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": "头像文件大小需在 5MB 以内"})
		return
	}

	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(req.FileName)))
	defaultCT, ok := allowedAvatarExts[ext]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "仅支持 PNG、JPG、JPEG 或 WebP 格式头像"})
		return
	}
	contentType := strings.TrimSpace(req.ContentType)
	if contentType == "" {
		contentType = defaultCT
	}
	if h.s3Pool == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "存储服务未配置"})
		return
	}

	bucket, err := h.s3Pool.SelectBucketForUpload(c.Request.Context(), req.FileSize)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "当前可用存储空间不足，请联系管理员"})
		return
	}

	user := middleware.CurrentUser(c)
	storageKey := fmt.Sprintf("avatars/%d/%s%s", user.ID, uuid.NewString(), ext)
	uploadURL, err := h.s3Pool.PresignUpload(c.Request.Context(), bucket.ID, storageKey, contentType, 10*time.Minute)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "头像上传初始化失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"upload_url":  uploadURL,
		"bucket_id":   bucket.ID,
		"storage_key": storageKey,
	})
}

type confirmAvatarReq struct {
	BucketID   string `json:"bucket_id" binding:"required"`
	StorageKey string `json:"storage_key" binding:"required"`
}

func (h *AuthHandler) ConfirmAvatarUpload(c *gin.Context) {
	var req confirmAvatarReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少头像上传确认参数"})
		return
	}
	if h.s3Pool == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "存储服务未配置"})
		return
	}

	user := middleware.CurrentUser(c)
	expectedPrefix := fmt.Sprintf("avatars/%d/", user.ID)
	if !strings.HasPrefix(req.StorageKey, expectedPrefix) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权确认该头像路径"})
		return
	}
	ext := strings.ToLower(filepath.Ext(req.StorageKey))
	if _, ok := allowedAvatarExts[ext]; !ok {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的头像文件格式"})
		return
	}

	actualSize, err := h.s3Pool.HeadObject(c.Request.Context(), req.BucketID, req.StorageKey)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "未检测到已上传的头像文件，请重试"})
		return
	}
	if actualSize <= 0 || actualSize > maxAvatarSizeBytes {
		_ = h.s3Pool.DeleteObject(c.Request.Context(), req.BucketID, req.StorageKey)
		c.JSON(http.StatusBadRequest, gin.H{"error": "头像文件大小无效或超过 5MB 限制"})
		return
	}

	var oldBucketID, oldKey string
	var oldSize int64
	now := time.Now()

	if err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		// The user attached by authentication middleware may be stale. Serialize
		// avatar confirmations for the same user and read the committed avatar
		// inside the transaction before deciding how much capacity to charge.
		var previous model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "avatar_bucket_id", "avatar_key", "avatar_size").
			First(&previous, user.ID).Error; err != nil {
			return err
		}
		oldBucketID, oldKey, oldSize = previous.AvatarBucketID, previous.AvatarKey, previous.AvatarSize

		delta := actualSize
		if oldBucketID == req.BucketID && oldKey == req.StorageKey {
			// A successfully confirmed object may be retried, or the same key
			// may have been overwritten while its presigned PUT was valid.
			delta -= oldSize
		}
		if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
			"avatar_bucket_id":  req.BucketID,
			"avatar_key":        req.StorageKey,
			"avatar_size":       actualSize,
			"avatar_updated_at": &now,
		}).Error; err != nil {
			return err
		}
		res := tx.Model(&model.StorageBucket{}).Where("id = ?", req.BucketID).
			Update("used_bytes", gorm.Expr("CASE WHEN used_bytes + ? < 0 THEN 0 ELSE used_bytes + ? END", delta, delta))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return s3util.ErrBucketNotFound
		}
		return nil
	}); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存头像信息失败"})
		return
	}

	if oldBucketID != "" && oldKey != "" && (oldBucketID != req.BucketID || oldKey != req.StorageKey) {
		if err := h.s3Pool.DeleteObject(c.Request.Context(), oldBucketID, oldKey); err == nil && oldSize > 0 {
			_ = h.s3Pool.AddUsedBytes(c.Request.Context(), oldBucketID, -oldSize)
		}
	}

	user.AvatarBucketID = req.BucketID
	user.AvatarKey = req.StorageKey
	user.AvatarSize = actualSize
	user.AvatarUpdatedAt = &now

	c.JSON(http.StatusOK, gin.H{
		"message": "头像已更新",
		"user":    userDTO(user),
	})
}

func (h *AuthHandler) DeleteAvatar(c *gin.Context) {
	user := middleware.CurrentUser(c)
	oldBucketID := user.AvatarBucketID
	oldKey := user.AvatarKey
	oldSize := user.AvatarSize

	if err := h.db.Model(&model.User{}).Where("id = ?", user.ID).Updates(map[string]any{
		"avatar_bucket_id":  "",
		"avatar_key":        "",
		"avatar_size":       0,
		"avatar_updated_at": nil,
	}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "移除头像失败"})
		return
	}

	if h.s3Pool != nil && oldBucketID != "" && oldKey != "" {
		if err := h.s3Pool.DeleteObject(c.Request.Context(), oldBucketID, oldKey); err == nil && oldSize > 0 {
			_ = h.s3Pool.AddUsedBytes(c.Request.Context(), oldBucketID, -oldSize)
		}
	}

	user.AvatarBucketID = ""
	user.AvatarKey = ""
	user.AvatarSize = 0
	user.AvatarUpdatedAt = nil

	c.JSON(http.StatusOK, gin.H{
		"message": "已移除头像",
		"user":    userDTO(user),
	})
}

func (h *AuthHandler) GetUserAvatar(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.Status(http.StatusBadRequest)
		return
	}
	if h.db == nil || h.s3Pool == nil {
		c.Status(http.StatusNotFound)
		return
	}

	var user model.User
	if err := h.db.Select("id, avatar_bucket_id, avatar_key").First(&user, id).Error; err != nil {
		c.Status(http.StatusNotFound)
		return
	}
	if user.AvatarBucketID == "" || user.AvatarKey == "" {
		c.Status(http.StatusNotFound)
		return
	}

	ext := strings.ToLower(filepath.Ext(user.AvatarKey))
	contentType := allowedAvatarExts[ext]
	if contentType == "" {
		contentType = "image/png"
	}
	url, err := h.s3Pool.PresignPreview(c.Request.Context(), user.AvatarBucketID, user.AvatarKey, "avatar"+ext, contentType, 15*time.Minute)
	if err != nil {
		c.Status(http.StatusNotFound)
		return
	}

	c.Header("Cache-Control", "public, max-age=300")
	c.Redirect(http.StatusTemporaryRedirect, url)
}

func userDTO(u *model.User) gin.H {
	college, majorName := u.DisplayCollegeMajor()
	studentIDBound := u.StudentIDHash != nil && *u.StudentIDHash != ""
	dto := gin.H{
		"id":                              u.ID,
		"email":                           u.Email,
		"nickname":                        u.Nickname,
		"major_id":                        u.MajorID,
		"college":                         college,
		"major_name":                      majorName,
		"grade":                           u.Grade,
		"role":                            u.Role,
		"is_verified":                     u.IsVerified,
		"is_featured_author":              u.IsFeaturedAuthor,
		"is_contributor":                  u.IsContributor,
		"verification_method":             u.VerificationMethod,
		"verified_at":                     u.VerifiedAt,
		"student_id_bound":                studentIDBound,
		"is_banned":                       u.IsBanned,
		"badge":                           u.BadgeKind(),
		"badge_label":                     u.BadgeLabel(),
		"avatar_url":                      u.AvatarURL(),
		"privacy_policy_version":          u.PrivacyPolicyVersion,
		"privacy_agreed_at":               u.PrivacyAgreedAt,
		"privacy_policy_required_version": model.CurrentPrivacyPolicyVersion,
		"needs_privacy_consent":           u.PrivacyPolicyVersion != model.CurrentPrivacyPolicyVersion,
		"allow_space_view":                u.AllowSpaceView,
		"show_uploads":                    u.ShowUploads,
		"show_collections":                u.ShowCollections,
		"show_likes":                      u.ShowLikes,
		"show_favorites":                  u.ShowFavorites,
		"show_dynamics":                   u.ShowDynamics,
		"show_following":                  u.ShowFollowing,
		"show_followers":                  u.ShowFollowers,
		"created_at":                      u.CreatedAt,
	}
	if u.Role == model.RoleAdmin {
		dto["custom_college"] = u.CustomCollege
		dto["custom_major"] = u.CustomMajor
	}
	return dto
}
