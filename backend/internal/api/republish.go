package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/littleseven2003/SeSeGraph/backend/internal/posts"
	"github.com/littleseven2003/SeSeGraph/backend/internal/publisher"
)

// republishPostHandler 把当前版本重新同步到 Telegraph（发布修改）：保留首页路径，逐页更新，
// 分页增长补建、缩减改「图集已更新」。仅已发布且有远端页面时可用。
func republishPostHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		if deps.Editor == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Telegraph 未配置，暂不能发布修改"})
			return
		}
		err := deps.Editor.Republish(c.Request.Context(), postID)
		switch {
		case err == nil:
			c.JSON(http.StatusOK, gin.H{"ok": true})
		case errors.Is(err, publisher.ErrPublishInProgress),
			errors.Is(err, posts.ErrPendingDelete):
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		case errors.Is(err, publisher.ErrPublicURLInvalid):
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "发布修改失败，请稍后重试"})
		}
	}
}

// restorePublishHandler 用上一版快照恢复公开路径/地址（发布修改失败后的「恢复上一版」）。
func restorePublishHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		if deps.Editor != nil {
			err := deps.Editor.RestorePublish(c.Request.Context(), postID)
			switch {
			case errors.Is(err, posts.ErrNotFound):
				c.JSON(http.StatusNotFound, gin.H{"error": "没有可恢复的版本"})
			case errors.Is(err, publisher.ErrPublicURLInvalid):
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			case err != nil:
				c.JSON(http.StatusInternalServerError, gin.H{"error": "恢复上一版失败，可重试"})
			default:
				c.JSON(http.StatusOK, gin.H{"ok": true})
			}
			return
		}
		found, err := deps.Posts.RestorePublishSnapshot(c.Request.Context(), postID)
		switch {
		case errors.Is(err, posts.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
		case err != nil:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "恢复上一版失败"})
		case !found:
			c.JSON(http.StatusNotFound, gin.H{"error": "没有可恢复的版本"})
		default:
			c.JSON(http.StatusOK, gin.H{"ok": true})
		}
	}
}

// stageEditDraftHandler 为待提交版本的新增媒体预建 pending 行（不切公开版本），返回新轮次。
func stageEditDraftHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		round, err := deps.Posts.StageEditDraft(c.Request.Context(), postID)
		switch {
		case errors.Is(err, posts.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "没有待提交版本"})
		case err != nil:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "暂存待提交版本失败"})
		default:
			c.JSON(http.StatusOK, gin.H{"upload_round": round})
		}
	}
}
