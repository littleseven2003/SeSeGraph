package api

import (
	"encoding/base64"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/littleseven2003/SeSeGraph/backend/internal/media"
	"github.com/littleseven2003/SeSeGraph/backend/internal/posts"
	"github.com/littleseven2003/SeSeGraph/backend/internal/settings"
)

const (
	maxTitleRunes       = 200
	maxDescriptionRunes = 5000
	maxAuthorRunes      = 100
	maxImageCount       = 500
	maxTagCount         = 20
	maxTagRunes         = 30
	// maxCoverBytes 是封面缩略图解码后的上限，浏览器生成约 20–40KB。
	maxCoverBytes = 128 << 10
	// maxCreatePostBodyBytes 是建任务请求体的上限，先于 JSON 解码生效。
	maxCreatePostBodyBytes = 256 << 10
)

// createPostRequest 是新建帖子的请求体。
type createPostRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	AuthorName  string `json:"author_name"`
	// DownloadURL 与 ProcessMethod 是选填元信息，缺省为空串。
	DownloadURL   string `json:"download_url"`
	ProcessMethod string `json:"process_method"`
	UploadMode    string `json:"upload_mode"`
	// CoverSortOrder 是封面来源序号，与缩略图一起提交。
	CoverSortOrder int `json:"cover_sort_order"`
	ImageCount     int `json:"image_count"`
	// CompressedCount 是浏览器提交前已处理的项数，缺省表示本次没有上报。
	CompressedCount *int `json:"compressed_count"`
	// PublishIntent 是提交时选择的发布意图：auto 表示同步完成后自动发布。
	PublishIntent  string   `json:"publish_intent"`
	CoverThumbnail string   `json:"cover_thumbnail"`
	Tags           []string `json:"tags"`
	// Draft 表示这是先建立、稍后再补标题与上传的私有草稿：允许标题为空。
	Draft bool `json:"draft"`
	// ItemKeys 是有序的稳定条目身份清单（与 image_count 等长），用于预建 pending 行与按 key 上传。
	ItemKeys []string `json:"item_keys"`
}

// rejectPendingDelete 在帖子进入删除流程后阻止恢复、编辑与重新发布。
func rejectPendingDelete(c *gin.Context, deps Deps, postID int64) bool {
	pending, err := deps.Posts.PendingDelete(c.Request.Context(), postID)
	switch {
	case errors.Is(err, posts.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
		return true
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取帖子状态失败"})
		return true
	case pending:
		c.JSON(http.StatusConflict, gin.H{"error": "帖子正在删除，无法继续操作"})
		return true
	}
	return false
}

// deletePostHandler 永久删除帖子：先停用短码并清空远端页面，成功后才删本地记录。
// 远端清理失败时保留待删除标记，短码继续 404，可再次调用重试。
func deletePostHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}

		// 先标记待删除（立刻让后续编辑返回 409），再取图集锁做撤回，避免在途编辑写回已删页。
		paths, err := deps.Posts.MarkPendingDelete(c.Request.Context(), postID)
		switch {
		case errors.Is(err, posts.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
			return
		case errors.Is(err, posts.ErrTaskRunning):
			c.JSON(http.StatusConflict, gin.H{"error": "任务正在进行中，完成或失败后再删除"})
			return
		case err != nil:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "删除帖子失败"})
			return
		}

		// 与编辑/应用/恢复共用同一把图集锁：等已进入的编辑写完，再撤回覆盖，最终状态一定是已撤回。
		if deps.Editor != nil {
			postLock := deps.Editor.LockPost(postID)
			postLock.Lock()
			defer postLock.Unlock()
		}
		// 先清空远端页面：昵称、图片与互链导航都会被替换成撤回提示。
		if len(paths) > 0 {
			if deps.Editor == nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"error": "Telegraph 未配置，暂时无法撤回远端页面"})
				return
			}
			if err := deps.Editor.Withdraw(c.Request.Context(), paths); err != nil {
				c.JSON(http.StatusBadGateway, gin.H{"error": "远端页面撤回未完成，已保留待删除记录，可稍后重试"})
				return
			}
		}

		post, postErr := deps.Posts.Get(c.Request.Context(), postID)

		// 先清理本地文件；失败时保留待删除记录，短码继续 404，可再次重试。
		if postErr == nil && post.CoverThumbPath != "" {
			if err := os.Remove(filepath.Join(deps.DataDir, post.CoverThumbPath)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				c.JSON(http.StatusBadGateway, gin.H{"error": "本地文件清理失败，已保留待删除记录，可稍后重试"})
				return
			}
		}
		if err := os.RemoveAll(filepath.Join(deps.DataDir, "tmp", strconv.FormatInt(postID, 10))); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "本地文件清理失败，已保留待删除记录，可稍后重试"})
			return
		}
		// 逐图缩略图跟着帖子一起清掉，避免留下无人引用的缓存。
		if err := media.RemovePost(deps.DataDir, postID); err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "本地文件清理失败，已保留待删除记录，可稍后重试"})
			return
		}

		if err := deps.Posts.Delete(c.Request.Context(), postID); err != nil {
			switch {
			case errors.Is(err, posts.ErrNotFound):
				c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
			case errors.Is(err, posts.ErrTaskRunning):
				c.JSON(http.StatusConflict, gin.H{"error": "任务正在进行中，完成或失败后再删除"})
			default:
				c.JSON(http.StatusInternalServerError, gin.H{"error": "删除帖子失败"})
			}
			return
		}
		c.Status(http.StatusNoContent)
	}
}

// createPostHandler 保存帖子元数据与可选封面，随后由上传接口补齐图片。
func createPostHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req createPostRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "请求体过大"})
				return
			}
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式不正确"})
			return
		}

		title := strings.TrimSpace(req.Title)
		switch {
		case (!req.Draft && title == "") || utf8.RuneCountInString(title) > maxTitleRunes:
			c.JSON(http.StatusBadRequest, gin.H{"error": "标题不能为空且不超过 200 字"})
			return
		case utf8.RuneCountInString(req.Description) > maxDescriptionRunes:
			c.JSON(http.StatusBadRequest, gin.H{"error": "说明不超过 5000 字"})
			return
		case utf8.RuneCountInString(req.AuthorName) > maxAuthorRunes:
			c.JSON(http.StatusBadRequest, gin.H{"error": "作者名不超过 100 字"})
			return
		case req.UploadMode != "" && req.UploadMode != "photo" && req.UploadMode != "document":
			c.JSON(http.StatusBadRequest, gin.H{"error": "画质模式只能是 photo 或 document"})
			return
		case req.ImageCount < 1 || req.ImageCount > maxImageCount:
			c.JSON(http.StatusBadRequest, gin.H{"error": "图片数量需在 1 到 500 之间"})
			return
		case req.CompressedCount != nil && (*req.CompressedCount < 0 || *req.CompressedCount > req.ImageCount):
			c.JSON(http.StatusBadRequest, gin.H{"error": "压缩进度不能超过图片数量"})
			return
		case req.PublishIntent != "" && req.PublishIntent != posts.PublishIntentAuto:
			c.JSON(http.StatusBadRequest, gin.H{"error": "发布意图只能是自动发布或仅存图"})
			return
		case len(req.ItemKeys) > 0 && len(req.ItemKeys) != req.ImageCount:
			c.JSON(http.StatusBadRequest, gin.H{"error": "条目清单数量与图片数量不一致"})
			return
		}
		// 条目身份必须非空且（在同一请求内）唯一，交给数据库唯一索引兜底跨请求冲突。
		seenKeys := make(map[string]bool, len(req.ItemKeys))
		for _, key := range req.ItemKeys {
			trimmed := strings.TrimSpace(key)
			if trimmed == "" || seenKeys[trimmed] {
				c.JSON(http.StatusBadRequest, gin.H{"error": "条目身份不能为空或重复"})
				return
			}
			seenKeys[trimmed] = true
		}

		tags, tagErr := normalizeTags(req.Tags)
		if tagErr != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": tagErr})
			return
		}
		downloadURL, problem := normalizeDownloadURL(req.DownloadURL)
		if problem != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": problem})
			return
		}
		processMethod, problem := normalizeProcessMethod(req.ProcessMethod)
		if problem != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": problem})
			return
		}

		cover, decodeErr := decodeCover(req.CoverThumbnail)
		if decodeErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "封面缩略图不合法或过大"})
			return
		}

		if req.CoverSortOrder < 0 || req.CoverSortOrder > req.ImageCount {
			c.JSON(http.StatusBadRequest, gin.H{"error": "封面序号超出图片数量"})
			return
		}

		mode := req.UploadMode
		if mode == "" {
			// 未指定时沿用全局默认画质（UPLOAD_MODE 或设置页保存值）。
			mode = settings.DefaultUploadMode
			if deps.Settings != nil {
				if effective, err := deps.Settings.Effective(c.Request.Context()); err == nil && effective.UploadMode.Value != "" {
					mode = effective.UploadMode.Value
				}
			}
		}
		// 自动发布沿用提交时冻结的链接口径：设置页之后的改动不影响这条任务。
		freezeMode := ""
		freezeSlug := ""
		if req.PublishIntent == posts.PublishIntentAuto {
			freezeMode = settings.PathModeTitle
			if deps.Settings != nil {
				if effective, err := deps.Settings.Effective(c.Request.Context()); err == nil {
					freezeMode = effective.TelegraphPathMode.Value
				}
			}
			if freezeMode == settings.PathModeSlug {
				generated, err := posts.NewPublishSlug()
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": "生成链接短码失败"})
					return
				}
				freezeSlug = generated
			}
		}

		post := posts.Post{
			Title:           title,
			Description:     req.Description,
			AuthorName:      strings.TrimSpace(req.AuthorName),
			DownloadURL:     downloadURL,
			ProcessMethod:   processMethod,
			ImageCount:      req.ImageCount,
			UploadMode:      mode,
			Status:          posts.StatusUploading,
			CompressedCount: req.CompressedCount,
			PublishIntent:   req.PublishIntent,
			PublishPathMode: freezeMode,
			PublishSlug:     freezeSlug,
			Tags:            tags,
		}
		var id int64
		var err error
		if len(req.ItemKeys) > 0 {
			// 建帖与条目清单在同一事务原子完成，避免「有 key 校验、无占位行」导致上传无法按 key 落位。
			id, err = deps.Posts.CreateWithImages(c.Request.Context(), post, req.ItemKeys)
		} else {
			id, err = deps.Posts.Create(c.Request.Context(), post)
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "创建帖子失败"})
			return
		}

		coverPath := ""
		if len(cover) > 0 {
			coverPath, err = posts.SaveCover(deps.DataDir, id, cover)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "保存封面失败"})
				return
			}
		}
		if len(cover) > 0 || req.CoverSortOrder > 0 {
			if err := deps.Posts.SetCoverSelection(c.Request.Context(), id, req.CoverSortOrder, coverPath); err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "保存封面失败"})
				return
			}
		}

		c.JSON(http.StatusCreated, gin.H{
			"id":               id,
			"title":            title,
			"description":      req.Description,
			"author_name":      strings.TrimSpace(req.AuthorName),
			"download_url":     downloadURL,
			"process_method":   processMethod,
			"tags":             tags,
			"status":           posts.StatusUploading,
			"image_count":      req.ImageCount,
			"compressed_count": req.CompressedCount,
			"publish_intent":   req.PublishIntent,
			"upload_mode":      mode,
			"cover_thumb_path": coverPath,
		})
	}
}

// decodeCover 解析可选的 base64 封面，允许带 data URI 前缀。
func decodeCover(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if index := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && index > 0 {
		raw = raw[index+1:]
	}
	decoded, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, errors.New("封面解码失败")
	}
	if len(decoded) > maxCoverBytes {
		return nil, errors.New("封面过大")
	}
	return decoded, nil
}

// normalizeTags 去掉空白与重复标签，同时校验数量与长度。
// 返回空字符串表示通过。
func normalizeTags(raw []string) ([]string, string) {
	seen := make(map[string]bool, len(raw))
	tags := make([]string, 0, len(raw))
	for _, item := range raw {
		tag := strings.TrimSpace(item)
		if tag == "" {
			continue
		}
		if utf8.RuneCountInString(tag) > maxTagRunes {
			return nil, "单个标签不超过 30 字"
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		tags = append(tags, tag)
	}
	if len(tags) > maxTagCount {
		return nil, "标签数量不超过 20 个"
	}
	return tags, ""
}

// reorderImagesHandler 按有序 key 清单重排/增删条目，返回新的数量与上传轮次。
func reorderImagesHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		var req struct {
			Keys           []string `json:"keys"`
			CoverSortOrder int      `json:"cover_sort_order"`
			UploadRound    int      `json:"upload_round"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式不正确"})
			return
		}
		if len(req.Keys) == 0 || len(req.Keys) > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "条目清单为空或超过上限"})
			return
		}
		result, err := deps.Posts.ReorderImages(c.Request.Context(), postID, req.Keys, req.CoverSortOrder, req.UploadRound)
		switch {
		case errors.Is(err, posts.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
			return
		case errors.Is(err, posts.ErrNotUploading):
			c.JSON(http.StatusConflict, gin.H{"error": "当前状态不允许修改，请先暂停任务"})
			return
		case err != nil:
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		// 清理被删除条目的临时文件与缩略图。
		for _, path := range result.RemovedTemp {
			posts.RemoveTempFile(deps.DataDir, path)
		}
		for _, path := range result.RemovedThumb {
			media.Remove(deps.DataDir, path)
		}
		c.JSON(http.StatusOK, gin.H{"image_count": result.ImageCount, "upload_round": result.UploadRound})
	}
}

// editDraftHandler 读取已发布图集的待提交版本（编辑态初值）。
func editDraftHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		draft, found, err := deps.Posts.GetEditDraft(c.Request.Context(), postID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取待提交版本失败"})
			return
		}
		if !found {
			c.JSON(http.StatusNotFound, gin.H{"error": "没有待提交版本"})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"title": draft.Title, "description": draft.Description, "author_name": draft.AuthorName,
			"download_url": draft.DownloadURL, "process_method": draft.ProcessMethod,
			"tags": draft.Tags, "keys": draft.Keys, "cover_sort_order": draft.CoverSortOrder,
		})
	}
}

// saveEditDraftHandler 保存已发布图集的待提交版本，不影响公开版本。
func saveEditDraftHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		var req struct {
			Title          string   `json:"title"`
			Description    string   `json:"description"`
			AuthorName     string   `json:"author_name"`
			DownloadURL    *string  `json:"download_url"`
			ProcessMethod  *string  `json:"process_method"`
			Tags           []string `json:"tags"`
			Keys           []string `json:"keys"`
			CoverSortOrder int      `json:"cover_sort_order"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式不正确"})
			return
		}
		if len(req.Keys) > 500 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "条目数量超过上限"})
			return
		}
		// 既有待提交版本优先沿用；还没有时回落到帖子的当前元信息，避免局部提交抹掉旧值。
		currentDownload, currentProcess := "", ""
		if existing, found, draftErr := deps.Posts.GetEditDraft(c.Request.Context(), postID); draftErr == nil && found {
			currentDownload, currentProcess = existing.DownloadURL, existing.ProcessMethod
		} else if draftErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取待提交版本失败"})
			return
		} else if post, postErr := deps.Posts.Get(c.Request.Context(), postID); postErr == nil {
			currentDownload, currentProcess = post.DownloadURL, post.ProcessMethod
		} else if !errors.Is(postErr, posts.ErrNotFound) {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取帖子失败"})
			return
		}
		downloadURL, processMethod, problem := resolveMetaPatch(req.DownloadURL, req.ProcessMethod, currentDownload, currentProcess)
		if problem != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": problem})
			return
		}
		draft := posts.EditDraft{
			PostID: postID, Title: strings.TrimSpace(req.Title), Description: req.Description,
			AuthorName: strings.TrimSpace(req.AuthorName), DownloadURL: downloadURL, ProcessMethod: processMethod,
			Tags: req.Tags, Keys: req.Keys, CoverSortOrder: req.CoverSortOrder,
		}
		if err := deps.Posts.SaveEditDraft(c.Request.Context(), draft); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "保存待提交版本失败"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

// deleteEditDraftHandler 丢弃待提交版本（取消编辑）。
func deleteEditDraftHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		if err := deps.Posts.DeleteEditDraft(c.Request.Context(), postID); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "删除待提交版本失败"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

// applyEditDraftHandler 把待提交版本应用到仅存图（未发布）图集；已发布走发布修改。
func applyEditDraftHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		// 共用状态门禁：维护窗口进行中或待删除时不允许再发起应用，避免并发切换版本。
		if active, gateErr := deps.Posts.MaintenanceActive(c.Request.Context(), postID); gateErr == nil && active {
			c.JSON(http.StatusConflict, gin.H{"error": "图集维护中，请稍后重试"})
			return
		}
		if pending, gateErr := deps.Posts.PendingDelete(c.Request.Context(), postID); gateErr == nil && pending {
			c.JSON(http.StatusConflict, gin.H{"error": "图集正在删除"})
			return
		}
		result, err := deps.Posts.ApplyEditDraft(c.Request.Context(), postID)
		switch {
		case errors.Is(err, posts.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "没有待提交版本"})
			return
		case err != nil:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "应用待提交版本失败"})
			return
		}
		for _, path := range result.RemovedTemp {
			posts.RemoveTempFile(deps.DataDir, path)
		}
		for _, path := range result.RemovedThumb {
			media.Remove(deps.DataDir, path)
		}
		c.JSON(http.StatusOK, gin.H{"applied": true, "image_count": result.ImageCount, "upload_round": result.UploadRound})
	}
}

// setCompressedCountHandler 记录浏览器完成压缩的项数，关页后任务页仍能看到实际进度。
func setCompressedCountHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		var req struct {
			CompressedCount *int `json:"compressed_count"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || req.CompressedCount == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少压缩项数"})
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
		if post.Status != posts.StatusUploading {
			c.JSON(http.StatusConflict, gin.H{"error": "当前状态不允许记录压缩进度"})
			return
		}
		count := *req.CompressedCount
		if count < 0 || count > post.ImageCount {
			c.JSON(http.StatusBadRequest, gin.H{"error": "压缩项数超出范围"})
			return
		}
		if err := deps.Posts.SetCompressedCount(c.Request.Context(), postID, count); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "记录压缩进度失败"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"compressed_count": count})
	}
}

// updateDraftMetaHandler 草稿阶段写回标题/说明/作者/画质/标签/封面序号（供预建草稿后补全再提交）。
func updateDraftMetaHandler(deps Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		postID, parseErr := strconv.ParseInt(c.Param("id"), 10, 64)
		if parseErr != nil || postID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "帖子编号不合法"})
			return
		}
		var req struct {
			Title          string   `json:"title"`
			Description    string   `json:"description"`
			AuthorName     string   `json:"author_name"`
			DownloadURL    *string  `json:"download_url"`
			ProcessMethod  *string  `json:"process_method"`
			UploadMode     string   `json:"upload_mode"`
			Tags           []string `json:"tags"`
			CoverSortOrder int      `json:"cover_sort_order"`
			CoverThumbnail string   `json:"cover_thumbnail"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求格式不正确"})
			return
		}
		cover, decodeErr := decodeCover(req.CoverThumbnail)
		if decodeErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "封面缩略图不合法或过大"})
			return
		}
		title := strings.TrimSpace(req.Title)
		if title == "" || utf8.RuneCountInString(title) > maxTitleRunes {
			c.JSON(http.StatusBadRequest, gin.H{"error": "标题不能为空且不超过 200 字"})
			return
		}
		mode := req.UploadMode
		if mode != "photo" && mode != "document" {
			mode = "photo"
		}
		tags, tagErr := normalizeTags(req.Tags)
		if tagErr != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": tagErr})
			return
		}
		current, postErr := deps.Posts.Get(c.Request.Context(), postID)
		switch {
		case errors.Is(postErr, posts.ErrNotFound):
			c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
			return
		case postErr != nil:
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取帖子失败"})
			return
		}
		downloadURL, processMethod, problem := resolveMetaPatch(req.DownloadURL, req.ProcessMethod, current.DownloadURL, current.ProcessMethod)
		if problem != "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": problem})
			return
		}
		if err := deps.Posts.UpdateDraftMetaFields(c.Request.Context(), postID, title, req.Description, strings.TrimSpace(req.AuthorName), mode, downloadURL, processMethod, tags, req.CoverSortOrder); err != nil {
			switch {
			case errors.Is(err, posts.ErrNotFound):
				c.JSON(http.StatusNotFound, gin.H{"error": "帖子不存在"})
			case errors.Is(err, posts.ErrNotUploading):
				c.JSON(http.StatusConflict, gin.H{"error": "当前状态不允许修改草稿"})
			default:
				c.JSON(http.StatusInternalServerError, gin.H{"error": "更新草稿失败"})
			}
			return
		}
		// 草稿阶段一并写回实际封面图（不只字段），避免提交后封面缺失。
		if len(cover) > 0 && req.CoverSortOrder > 0 {
			coverPath, saveErr := posts.SaveCover(deps.DataDir, postID, cover)
			if saveErr != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "保存封面失败"})
				return
			}
			if setErr := deps.Posts.SetCoverSelection(c.Request.Context(), postID, req.CoverSortOrder, coverPath); setErr != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "保存封面失败"})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}
