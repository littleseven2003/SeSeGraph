package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/littleseven2003/SeSeGraph/backend/internal/posts"
)

// commitPostHandler 校验图片是否齐全，齐全后把帖子置为待上传。
func commitPostHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}

		post, err := deps.Posts.Get(c.Request.Context(), postID)
		if errors.Is(err, posts.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取帖子失败"})
			return
		}

		// 可选：草稿详情页在提交时选定发布方式；意图与入队在同一事务内原子生效。
		var intentReq struct {
			PublishIntent *string `json:"publish_intent"`
			UploadRound   *int    `json:"upload_round"`
		}
		_ = c.ShouldBindJSON(&intentReq)
		if intentReq.PublishIntent != nil {
			intent := *intentReq.PublishIntent
			if intent != "" && intent != posts.PublishIntentAuto {
				c.JSON(http.StatusBadRequest, gin.H{"error": "发布意图只能是自动发布或仅存图"})
				return
			}
		}
		expectedRound := -1
		if intentReq.UploadRound != nil {
			expectedRound = *intentReq.UploadRound
		}

		missing, enqueueErr := deps.Posts.EnqueueWithIntent(c.Request.Context(), postID, expectedRound, intentReq.PublishIntent)
		switch {
		case enqueueErr == nil:
		case errors.Is(enqueueErr, posts.ErrAlreadyQueued):
			// 已入队的帖子重复提交视为成功，避免网络重试造成误报。
			c.JSON(http.StatusOK, gin.H{
				"id":          post.ID,
				"status":      posts.StatusQueued,
				"image_count": post.ImageCount,
			})
			return
		case errors.Is(enqueueErr, posts.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
			return
		case errors.Is(enqueueErr, posts.ErrNotUploading):
			c.JSON(http.StatusConflict, gin.H{"error": "当前状态不允许提交"})
			return
		case errors.Is(enqueueErr, posts.ErrControlInvalid):
			// 过期轮次/已暂停：明确 409，而不是落到 500。
			c.JSON(http.StatusConflict, gin.H{"error": "上传轮次已过期，请刷新后重试"})
			return
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "校验图片完整性失败"})
			return
		}
		if len(missing) > 0 {
			c.JSON(http.StatusConflict, gin.H{
				"error":   "图片未上传完整",
				"missing": missing,
			})
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"id":          post.ID,
			"status":      posts.StatusQueued,
			"image_count": post.ImageCount,
		})
	}
}
