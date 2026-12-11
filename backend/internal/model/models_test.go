package model

import "testing"

func TestUserBadgeLabel(t *testing.T) {
	tests := []struct {
		name           string
		role           string
		verified       bool
		featuredAuthor bool
		contributor    bool
		banned         bool
		wantLabel      string
		wantKind       string
	}{
		{"verified active", RoleUser, true, false, false, false, "已认证", BadgeVerified},
		{"featured author active", RoleUser, true, true, false, false, "精选作者", BadgeFeaturedAuthor},
		{"featured author takes precedence over contributor", RoleUser, true, true, true, false, "精选作者", BadgeFeaturedAuthor},
		{"contributor active", RoleUser, true, false, true, false, "贡献者", BadgeContributor},
		{"contributor banned falls back", RoleUser, true, false, true, true, "已认证 · 禁言", BadgeVerifiedBanned},
		{"contributor unverified ignored", RoleUser, false, false, true, false, "未认证", BadgeNone},
		{"admin ignores contributor label", RoleAdmin, true, false, true, false, "已认证", BadgeVerified},
		{"featured author banned falls back", RoleUser, true, true, false, true, "已认证 · 禁言", BadgeVerifiedBanned},
		{"featured author unverified ignored", RoleUser, false, true, false, false, "未认证", BadgeNone},
		{"admin ignores featured author label", RoleAdmin, true, true, false, false, "已认证", BadgeVerified},
		{"verified banned", RoleUser, true, false, false, true, "已认证 · 禁言", BadgeVerifiedBanned},
		{"unverified banned", RoleUser, false, false, false, true, "已禁言", BadgeBanned},
		{"unverified active", RoleUser, false, false, false, false, "未认证", BadgeNone},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			u := User{
				Role:             tc.role,
				IsVerified:       tc.verified,
				IsFeaturedAuthor: tc.featuredAuthor,
				IsContributor:    tc.contributor,
				IsBanned:         tc.banned,
			}
			if got := u.BadgeLabel(); got != tc.wantLabel {
				t.Fatalf("BadgeLabel() = %q, want %q", got, tc.wantLabel)
			}
			if got := u.BadgeKind(); got != tc.wantKind {
				t.Fatalf("BadgeKind() = %q, want %q", got, tc.wantKind)
			}
		})
	}
}
