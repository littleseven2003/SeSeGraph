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
