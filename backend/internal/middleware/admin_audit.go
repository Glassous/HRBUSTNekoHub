package middleware

import (
	"net/http"
	"strconv"
	"strings"

	"hrbust-nekohub/internal/audit"

	"github.com/gin-gonic/gin"
)

var adminAuditActions = map[string]string{
	"PATCH /api/admin/materials/:id/feature":       "admin.material.feature",
	"POST /api/admin/materials/batch-feature":      "admin.material.batch_feature",
	"PATCH /api/admin/materials/:id/outdated":      "admin.material.outdated",
	"POST /api/admin/materials/batch-outdated":     "admin.material.batch_outdated",
	"DELETE /api/admin/materials/:id":              "admin.material.delete",
	"POST /api/admin/materials/batch-delete":       "admin.material.batch_delete",
	"POST /api/admin/reports/:id/resolve":          "admin.report.resolve",
	"POST /api/admin/reports/:id/appeal":           "admin.report.appeal",
	"POST /api/admin/reports/batch-resolve":        "admin.report.batch_resolve",
	"POST /api/admin/comments/:id/approve":         "admin.comment.approve",
	"POST /api/admin/moderation/hide":              "admin.moderation.hide",
	"POST /api/admin/moderation/restore":           "admin.moderation.restore",
	"POST /api/admin/moderation/batch-restore":     "admin.moderation.batch_restore",
	"POST /api/admin/moderation/delete":            "admin.moderation.delete",
	"PUT /api/admin/ai-usage/pricing":              "admin.ai_pricing.update",
	"PATCH /api/admin/users/:id/verify":            "admin.user.verify",
	"PATCH /api/admin/users/:id/featured-author":   "admin.user.featured_author",
	"PATCH /api/admin/users/:id/contributor":       "admin.user.contributor",
	"PATCH /api/admin/users/:id/ban":               "admin.user.ban",
	"POST /api/admin/buckets":                      "admin.bucket.create",
	"POST /api/admin/buckets/check":                "admin.bucket.check_all",
	"PATCH /api/admin/buckets/:id":                 "admin.bucket.update",
	"DELETE /api/admin/buckets/:id":                "admin.bucket.delete",
	"POST /api/admin/buckets/:id/recalculate":      "admin.bucket.recalculate",
	"POST /api/admin/buckets/:id/check":            "admin.bucket.check",
	"PUT /api/admin/courses/:id/sharing":           "admin.course.sharing",
	"DELETE /api/admin/courses/:id":                "admin.course.delete",
	"POST /api/admin/courses/import":               "admin.course.import",
}

// AdminAudit records every non-read admin request after it completes. Handlers
// can call audit.SetReason/SetDetail/SetTarget to enrich the row.
func AdminAudit(rec *audit.Recorder) gin.HandlerFunc {
	return func(c *gin.Context) {
		if rec == nil {
			c.Next()
			return
		}
		c.Next()

		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			return
		}
		fullPath := c.FullPath()
		if fullPath == "" {
			return
		}
		action := adminAuditActions[c.Request.Method+" "+fullPath]
		if action == "" {
			action = "admin." + strings.ToLower(c.Request.Method) + "." + strings.TrimPrefix(fullPath, "/api/admin/")
		}

		targetType, targetID, targetLabel := inferAuditTarget(c, fullPath)
		if enriched, ok := audit.TargetFromContext(c); ok {
			if enriched.Type != "" {
				targetType = enriched.Type
			}
			if enriched.ID != 0 {
				targetID = enriched.ID
			}
			if enriched.Label != "" {
				targetLabel = enriched.Label
			}
		}

		detail := audit.MergeDetail(c, map[string]any{
			"method": c.Request.Method,
			"path":   fullPath,
			"status": c.Writer.Status(),
		})
		if ids := c.Query("ids"); ids != "" {
			detail["ids_query"] = ids
		}

		rec.Record(c, audit.Event{
			Category:    "admin",
			Action:      action,
			Result:      auditResult(c.Writer.Status()),
			TargetType:  targetType,
			TargetID:    targetID,
			TargetLabel: targetLabel,
			Detail:      detail,
		})
	}
}

func auditResult(status int) string {
	switch {
	case status >= 200 && status < 400:
		return "success"
	case status == http.StatusForbidden || status == http.StatusUnauthorized:
		return "denied"
	default:
		return "failure"
	}
}

func inferAuditTarget(c *gin.Context, fullPath string) (string, uint, string) {
	idRaw := c.Param("id")
	id, _ := strconv.ParseUint(idRaw, 10, 64)

	switch {
	case strings.HasPrefix(fullPath, "/api/admin/materials"):
		return "material", uint(id), ""
	case strings.HasPrefix(fullPath, "/api/admin/users"):
		return "user", uint(id), ""
	case strings.HasPrefix(fullPath, "/api/admin/reports"):
		return "report", uint(id), ""
	case strings.HasPrefix(fullPath, "/api/admin/comments"):
		return "comment", uint(id), ""
	case strings.HasPrefix(fullPath, "/api/admin/buckets"):
		// Bucket ids are strings (for example "r2-1"), so keep them in the label.
		return "bucket", 0, idRaw
	case strings.HasPrefix(fullPath, "/api/admin/courses"):
		return "course", uint(id), ""
	case strings.HasPrefix(fullPath, "/api/admin/moderation"):
		return "moderation", uint(id), ""
	default:
		return "system", 0, ""
	}
}
