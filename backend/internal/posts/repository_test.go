package posts

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/littleseven2003/SeSeGraph/backend/internal/db"
)

func newTestRepository(t *testing.T) *Repository {
	t.Helper()
	handle, err := db.Open(filepath.Join(t.TempDir(), "sesegraph.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if err := db.Migrate(context.Background(), handle); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return NewRepository(handle)
}

func TestCreateAndGetPost(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	id, err := repo.Create(ctx, Post{
		Title:       "测试帖子",
		Description: "说明",
		AuthorName:  "SeSe",
		ImageCount:  2,
		UploadMode:  "document",
	})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}

	stored, err := repo.Get(ctx, id)
	if err != nil {
		t.Fatalf("读取帖子失败: %v", err)
	}
	if stored.Title != "测试帖子" || stored.ImageCount != 2 || stored.UploadMode != "document" {
		t.Errorf("字段不符: %+v", stored)
	}
	if stored.Status != StatusUploading {
		t.Errorf("状态 = %q，期望 %q", stored.Status, StatusUploading)
	}
}

func TestGetMissingPost(t *testing.T) {
	repo := newTestRepository(t)
	if _, err := repo.Get(context.Background(), 999); err == nil {
		t.Error("不存在的帖子应返回错误")
	}
}

func TestSetCoverAndUpdateStatus(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	id, err := repo.Create(ctx, Post{Title: "封面帖子", ImageCount: 1})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	if err := repo.SetCover(ctx, id, "thumbs/1.webp"); err != nil {
		t.Fatalf("保存封面路径失败: %v", err)
	}
	if err := repo.UpdateStatus(ctx, id, StatusQueued); err != nil {
		t.Fatalf("更新状态失败: %v", err)
	}

	stored, err := repo.Get(ctx, id)
	if err != nil {
		t.Fatalf("读取帖子失败: %v", err)
	}
	if stored.CoverThumbPath != "thumbs/1.webp" || stored.Status != StatusQueued {
		t.Errorf("更新未生效: %+v", stored)
	}

	if err := repo.UpdateStatus(ctx, 999, StatusQueued); err == nil {
		t.Error("更新不存在的帖子应返回错误")
	}
}

func TestAttachImageReplacesSameOrder(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	id, err := repo.Create(ctx, Post{Title: "图片帖子", ImageCount: 2})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}

	if _, err := repo.AttachImage(ctx, Image{PostID: id, SortOrder: 1, MimeType: "image/jpeg", FileSize: 100, TempFilePath: "tmp/1/first.part", Status: ImageStatusUploaded}); err != nil {
		t.Fatalf("保存图片失败: %v", err)
	}
	previous, err := repo.AttachImage(ctx, Image{PostID: id, SortOrder: 1, MimeType: "image/png", FileSize: 250, TempFilePath: "tmp/1/second.part", Status: ImageStatusUploaded})
	if err != nil {
		t.Fatalf("重复保存图片失败: %v", err)
	}
	if previous.PreviousTemp != "tmp/1/first.part" {
		t.Errorf("应返回被替换的旧路径，实际 %q", previous.PreviousTemp)
	}
	if len(previous.MediaVersion) != 12 {
		t.Errorf("覆盖上传应分配新的内容版本，实际 %q", previous.MediaVersion)
	}

	images, err := repo.ListImages(ctx, id)
	if err != nil {
		t.Fatalf("读取图片列表失败: %v", err)
	}
	if len(images) != 1 {
		t.Fatalf("图片记录数 = %d，期望 1（同序号应覆盖）", len(images))
	}
	if images[0].MimeType != "image/png" || images[0].FileSize != 250 {
		t.Errorf("覆盖后字段不符: %+v", images[0])
	}
	if len(images[0].ShortCode) != 12 {
		t.Errorf("短码长度 = %d，期望 12", len(images[0].ShortCode))
	}
}

func TestMissingOrders(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	id, err := repo.Create(ctx, Post{Title: "缺图帖子", ImageCount: 3})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}

	missing, err := repo.MissingOrders(ctx, id, 3)
	if err != nil {
		t.Fatalf("统计缺图失败: %v", err)
	}
	if len(missing) != 3 || missing[0] != 1 || missing[2] != 3 {
		t.Errorf("缺图序号 = %v，期望 [1 2 3]", missing)
	}

	for _, order := range []int{1, 3} {
		if _, err := repo.AttachImage(ctx, Image{PostID: id, SortOrder: order, MimeType: "image/jpeg", Status: ImageStatusUploaded}); err != nil {
			t.Fatalf("保存图片失败: %v", err)
		}
	}
	missing, err = repo.MissingOrders(ctx, id, 3)
	if err != nil {
		t.Fatalf("统计缺图失败: %v", err)
	}
	if len(missing) != 1 || missing[0] != 2 {
		t.Errorf("缺图序号 = %v，期望 [2]", missing)
	}
}

func TestAttachImageRejectsWhenNotUploading(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	id, err := repo.Create(ctx, Post{Title: "已入队", ImageCount: 1})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	if err := repo.UpdateStatus(ctx, id, StatusQueued); err != nil {
		t.Fatalf("更新状态失败: %v", err)
	}

	if _, err := repo.AttachImage(ctx, Image{PostID: id, SortOrder: 1, Status: ImageStatusUploaded}); !errors.Is(err, ErrNotUploading) {
		t.Fatalf("错误 = %v，期望 ErrNotUploading", err)
	}
}

func TestEnqueueMissingAndQueued(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	id, err := repo.Create(ctx, Post{Title: "入队测试", ImageCount: 2})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}

	missing, err := repo.Enqueue(ctx, id)
	if err != nil {
		t.Fatalf("缺图统计失败: %v", err)
	}
	if len(missing) != 2 {
		t.Errorf("缺图 = %v，期望 2 项", missing)
	}

	for _, order := range []int{1, 2} {
		if _, err := repo.AttachImage(ctx, Image{PostID: id, SortOrder: order, Status: ImageStatusUploaded, TempFilePath: "tmp/x.part"}); err != nil {
			t.Fatalf("保存图片失败: %v", err)
		}
	}
	if missing, err := repo.Enqueue(ctx, id); err != nil || len(missing) != 0 {
		t.Fatalf("入队失败: missing=%v err=%v", missing, err)
	}
	if _, err := repo.Enqueue(ctx, id); !errors.Is(err, ErrAlreadyQueued) {
		t.Errorf("重复入队应返回 ErrAlreadyQueued，实际 %v", err)
	}
}

func TestAttachAndEnqueueInterleave(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	for round := 0; round < 20; round++ {
		id, err := repo.Create(ctx, Post{Title: "交错测试", ImageCount: 1})
		if err != nil {
			t.Fatalf("创建帖子失败: %v", err)
		}

		var (
			wg          sync.WaitGroup
			attachErr   error
			enqueueErr  error
			enqueueMiss []int
		)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, attachErr = repo.AttachImage(ctx, Image{PostID: id, SortOrder: 1, Status: ImageStatusUploaded, TempFilePath: "tmp/x.part"})
		}()
		go func() {
			defer wg.Done()
			enqueueMiss, enqueueErr = repo.Enqueue(ctx, id)
		}()
		wg.Wait()

		if attachErr != nil && !errors.Is(attachErr, ErrNotUploading) {
			t.Fatalf("第 %d 轮上传错误: %v", round, attachErr)
		}
		if enqueueErr != nil && !errors.Is(enqueueErr, ErrAlreadyQueued) {
			t.Fatalf("第 %d 轮入队错误: %v", round, enqueueErr)
		}

		stored, err := repo.Get(ctx, id)
		if err != nil {
			t.Fatalf("读取帖子失败: %v", err)
		}
		images, err := repo.ListImages(ctx, id)
		if err != nil {
			t.Fatalf("读取图片失败: %v", err)
		}
		if stored.Status == StatusQueued && len(images) != 1 {
			t.Fatalf("第 %d 轮出现已入队但无图片记录", round)
		}
		if stored.Status == StatusQueued && len(enqueueMiss) != 0 {
			t.Fatalf("第 %d 轮已入队却报告缺图 %v", round, enqueueMiss)
		}
	}
}

func TestCreatePostStoresTags(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	id, err := repo.Create(ctx, Post{
		Title:      "带标签的帖子",
		ImageCount: 1,
		Tags:       []string{"写真", "海边"},
	})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}

	tags, err := repo.ListTags(ctx, id)
	if err != nil {
		t.Fatalf("读取标签失败: %v", err)
	}
	if len(tags) != 2 || tags[0] != "写真" || tags[1] != "海边" {
		t.Errorf("标签 = %v，期望 [写真 海边]", tags)
	}
}

func TestCreatePostReusesExistingTagRow(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	first, err := repo.Create(ctx, Post{Title: "第一篇", ImageCount: 1, Tags: []string{"合集"}})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	second, err := repo.Create(ctx, Post{Title: "第二篇", ImageCount: 1, Tags: []string{"合集"}})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}

	for _, id := range []int64{first, second} {
		tags, err := repo.ListTags(ctx, id)
		if err != nil {
			t.Fatalf("读取标签失败: %v", err)
		}
		if len(tags) != 1 || tags[0] != "合集" {
			t.Errorf("帖子 %d 标签 = %v，期望 [合集]", id, tags)
		}
	}

	var tagRows int
	if err := repo.handle.QueryRowContext(ctx, `SELECT COUNT(*) FROM tags`).Scan(&tagRows); err != nil {
		t.Fatalf("统计标签失败: %v", err)
	}
	if tagRows != 1 {
		t.Errorf("标签表行数 = %d，期望 1（复用已有标签）", tagRows)
	}
}

func TestCreatePostWithoutTags(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	id, err := repo.Create(ctx, Post{Title: "无标签", ImageCount: 1})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	tags, err := repo.ListTags(ctx, id)
	if err != nil {
		t.Fatalf("读取标签失败: %v", err)
	}
	if len(tags) != 0 {
		t.Errorf("标签 = %v，期望空列表", tags)
	}
}

// mustStoredImage 建一条已存图记录，返回短码。
func mustStoredImage(t *testing.T, repo *Repository, postID int64, order int) string {
	t.Helper()
	ctx := context.Background()
	if _, err := repo.AttachImage(ctx, Image{
		PostID: postID, SortOrder: order, Status: ImageStatusUploaded,
		MimeType: "image/png", FileSize: 10, TempFilePath: "tmp/x.part",
	}); err != nil {
		t.Fatalf("保存图片记录失败: %v", err)
	}
	images, err := repo.ListImages(ctx, postID)
	if err != nil {
		t.Fatalf("读取图片失败: %v", err)
	}
	for _, image := range images {
		if image.SortOrder != order {
			continue
		}
		if err := repo.MarkImageStored(ctx, image.ID, "remote-file-"+strconv.Itoa(order), 1, "telegram"); err != nil {
			t.Fatalf("标记存图失败: %v", err)
		}
		return image.ShortCode
	}
	t.Fatalf("没有找到序号 %d 的图片", order)
	return ""
}

func TestPublicImageRequiresPublicFlag(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	postID, err := repo.Create(ctx, Post{Title: "公开图", ImageCount: 1, UploadMode: "document"})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	shortCode := mustStoredImage(t, repo, postID, 1)
	if err := repo.MarkPostFinished(ctx, postID, StatusCompleted, ""); err != nil {
		t.Fatalf("标记完成失败: %v", err)
	}

	// 存图完成、帖已完成但未标记公开：旧任务升级后依然不可访问。
	if _, err := repo.PublicImage(ctx, shortCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未公开帖应返回 ErrNotFound，实际: %v", err)
	}

	if err := repo.SetPublic(ctx, postID, true); err != nil {
		t.Fatalf("设置公开失败: %v", err)
	}
	image, err := repo.PublicImage(ctx, shortCode)
	if err != nil {
		t.Fatalf("公开图片查询失败: %v", err)
	}
	if image.RemoteFileID != "remote-file-1" || image.UploadMode != "document" || image.MIMEType != "image/png" {
		t.Errorf("字段不符: %+v", image)
	}

	if err := repo.SetPublic(ctx, postID, false); err != nil {
		t.Fatalf("取消公开失败: %v", err)
	}
	if _, err := repo.PublicImage(ctx, shortCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("取消公开后应返回 ErrNotFound，实际: %v", err)
	}
	if err := repo.SetPublic(ctx, 999, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("不存在的帖子应返回 ErrNotFound，实际: %v", err)
	}
}

func TestPublicImageRejectsDisabledPost(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	postID, err := repo.Create(ctx, Post{Title: "禁用图", ImageCount: 1})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	shortCode := mustStoredImage(t, repo, postID, 1)
	if err := repo.MarkPostFinished(ctx, postID, StatusCompleted, ""); err != nil {
		t.Fatalf("标记完成失败: %v", err)
	}
	if err := repo.SetPublic(ctx, postID, true); err != nil {
		t.Fatalf("设置公开失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx, `UPDATE posts SET is_disabled = 1 WHERE id = ?`, postID); err != nil {
		t.Fatalf("禁用帖子失败: %v", err)
	}

	if _, err := repo.PublicImage(ctx, shortCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("禁用帖应返回 ErrNotFound，实际: %v", err)
	}
}

func TestPublicImageRejectsUnstoredAndUnknown(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	postID, err := repo.Create(ctx, Post{Title: "未存图", ImageCount: 1})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	if _, err := repo.AttachImage(ctx, Image{
		PostID: postID, SortOrder: 1, Status: ImageStatusUploaded,
		MimeType: "image/jpeg", TempFilePath: "tmp/y.part",
	}); err != nil {
		t.Fatalf("保存图片记录失败: %v", err)
	}
	images, err := repo.ListImages(ctx, postID)
	if err != nil || len(images) != 1 {
		t.Fatalf("读取图片失败: %v", err)
	}
	if err := repo.MarkPostFinished(ctx, postID, StatusCompleted, ""); err != nil {
		t.Fatalf("标记完成失败: %v", err)
	}
	if err := repo.SetPublic(ctx, postID, true); err != nil {
		t.Fatalf("设置公开失败: %v", err)
	}
	if _, err := repo.PublicImage(ctx, images[0].ShortCode); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未存图应返回 ErrNotFound，实际: %v", err)
	}
	if _, err := repo.PublicImage(ctx, "doesnotexist"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未知短码应返回 ErrNotFound，实际: %v", err)
	}
	if _, err := repo.PublicImage(ctx, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("空短码应返回 ErrNotFound，实际: %v", err)
	}
}

func TestRequestPublishRequiresCompleted(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	postID, err := repo.Create(ctx, Post{Title: "待发布", ImageCount: 1})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	if err := repo.RequestPublish(ctx, postID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("未完成帖发布错误 = %v，期望 ErrNotFound", err)
	}

	if err := repo.MarkPostFinished(ctx, postID, StatusCompleted, ""); err != nil {
		t.Fatalf("标记完成失败: %v", err)
	}
	if err := repo.RequestPublish(ctx, postID); err != nil {
		t.Fatalf("发布失败: %v", err)
	}

	info, err := repo.PublishInfo(ctx, postID)
	if err != nil {
		t.Fatalf("读取发布信息失败: %v", err)
	}
	if info.State != PublishPending {
		t.Errorf("状态 = %q，期望 pending", info.State)
	}
	var public int
	if err := repo.handle.QueryRowContext(ctx, `SELECT is_public FROM posts WHERE id = ?`, postID).Scan(&public); err != nil {
		t.Fatalf("读取公开标记失败: %v", err)
	}
	if public != 1 {
		t.Errorf("is_public = %d，期望 1", public)
	}

	if err := repo.RequestPublish(ctx, postID); !errors.Is(err, ErrNotFound) {
		t.Errorf("重复发布错误 = %v，期望 ErrNotFound", err)
	}
}

func TestClaimPublishableAndRecover(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	postID, err := repo.Create(ctx, Post{Title: "队列", ImageCount: 1})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	if err := repo.MarkPostFinished(ctx, postID, StatusCompleted, ""); err != nil {
		t.Fatalf("标记完成失败: %v", err)
	}
	if _, ok, err := repo.ClaimPublishable(ctx); err != nil || ok {
		t.Fatalf("空队列不应领取到任务: ok=%v err=%v", ok, err)
	}

	if err := repo.RequestPublish(ctx, postID); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	claimed, ok, err := repo.ClaimPublishable(ctx)
	if err != nil || !ok || claimed != postID {
		t.Fatalf("领取 = %d ok=%v err=%v", claimed, ok, err)
	}
	if _, ok, _ := repo.ClaimPublishable(ctx); ok {
		t.Error("同一任务不应被重复领取")
	}

	recovered, err := repo.RecoverPublish(ctx)
	if err != nil || recovered != 1 {
		t.Fatalf("恢复数量 = %d err=%v", recovered, err)
	}
	if claimed, ok, _ := repo.ClaimPublishable(ctx); !ok || claimed != postID {
		t.Error("恢复后应能重新领取")
	}
}

func TestSavePublishPathsAndMarkPublished(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()

	postID, err := repo.Create(ctx, Post{Title: "路径", ImageCount: 1})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	if err := repo.SavePublishPaths(ctx, postID, []string{"Path-1"}); err != nil {
		t.Fatalf("保存路径失败: %v", err)
	}
	info, err := repo.PublishInfo(ctx, postID)
	if err != nil {
		t.Fatalf("读取发布信息失败: %v", err)
	}
	if len(info.Paths) != 1 || info.Paths[0] != "Path-1" {
		t.Errorf("路径 = %v", info.Paths)
	}

	if err := repo.MarkPublished(ctx, postID, []string{"Path-1"}, []string{"https://telegra.ph/Path-1"}); err != nil {
		t.Fatalf("标记发布失败: %v", err)
	}
	info, err = repo.PublishInfo(ctx, postID)
	if err != nil {
		t.Fatalf("读取发布信息失败: %v", err)
	}
	if info.State != PublishPublished {
		t.Errorf("状态 = %q，期望 published", info.State)
	}

	var urls string
	if err := repo.handle.QueryRowContext(ctx, `SELECT telegraph_urls FROM posts WHERE id = ?`, postID).Scan(&urls); err != nil {
		t.Fatalf("读取链接失败: %v", err)
	}
	if !strings.Contains(urls, "https://telegra.ph/Path-1") {
		t.Errorf("链接 = %s", urls)
	}

	// 失败标记只作用于正在发布的记录；重新领取后再记失败。
	if _, err := repo.handle.ExecContext(ctx,
		`UPDATE posts SET publish_state = 'publishing' WHERE id = ?`, postID); err != nil {
		t.Fatalf("重置发布状态失败: %v", err)
	}
	if err := repo.MarkPublishFailed(ctx, postID, "失败"); err != nil {
		t.Fatalf("标记失败失败: %v", err)
	}
	info, _ = repo.PublishInfo(ctx, postID)
	if info.State != PublishFailed {
		t.Errorf("状态 = %q，期望 failed", info.State)
	}
}

func TestCreateWithImagesWritesVersionMembers(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "图集", ImageCount: 2, UploadMode: "photo", Status: StatusUploading}, []string{"k1", "k2"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	var members int
	if err := repo.handle.QueryRowContext(ctx, `SELECT COUNT(*) FROM post_version_images WHERE post_id = ? AND version = 0`, id).Scan(&members); err != nil {
		t.Fatalf("查询成员行失败: %v", err)
	}
	if members != 2 {
		t.Fatalf("成员行 = %d，期望 2", members)
	}
	// 模拟已存图 + 公开：公开查询应能按短码取到当前公开版本的图。
	if _, err := repo.handle.ExecContext(ctx, `UPDATE post_images SET status = ?, remote_file_id = 'file-x' WHERE post_id = ?`, ImageStatusStored, id); err != nil {
		t.Fatalf("更新图片失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx, `UPDATE posts SET is_public = 1 WHERE id = ?`, id); err != nil {
		t.Fatalf("更新公开失败: %v", err)
	}
	var code string
	if err := repo.handle.QueryRowContext(ctx, `SELECT short_code FROM post_images WHERE post_id = ? AND item_key = 'k1'`, id).Scan(&code); err != nil {
		t.Fatalf("取短码失败: %v", err)
	}
	img, err := repo.PublicImage(ctx, code)
	if err != nil {
		t.Fatalf("公开读图失败（成员表/公开查询未打通）: %v", err)
	}
	if img.PostID != id {
		t.Fatalf("公开读图帖子 = %d，期望 %d", img.PostID, id)
	}
}

func TestApplyEditDraftSwitchesPublicVersionMembers(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "原版", ImageCount: 2, UploadMode: "photo", Status: StatusUploading}, []string{"k1", "k2"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	mustExec := func(q string, args ...any) {
		if _, e := repo.handle.ExecContext(ctx, q, args...); e != nil {
			t.Fatalf("执行失败: %v", e)
		}
	}
	mustExec(`UPDATE post_images SET status = ?, remote_file_id = 'f' WHERE post_id = ?`, ImageStatusStored, id)
	mustExec(`UPDATE posts SET is_public = 1, status = ? WHERE id = ?`, StatusCompleted, id)
	var code1, code2 string
	_ = repo.handle.QueryRowContext(ctx, `SELECT short_code FROM post_images WHERE post_id=? AND item_key='k1'`, id).Scan(&code1)
	_ = repo.handle.QueryRowContext(ctx, `SELECT short_code FROM post_images WHERE post_id=? AND item_key='k2'`, id).Scan(&code2)
	if _, err := repo.PublicImage(ctx, code2); err != nil {
		t.Fatalf("切前 k2 应可读: %v", err)
	}
	// 待提交版本：保留 k1、移除 k2、新增 k3，并带上新的选填元信息。
	if err := repo.SaveEditDraft(ctx, EditDraft{
		PostID: id, Title: "新版", Keys: []string{"k1", "k3"}, Tags: []string{},
		DownloadURL: "https://pan.example.com/s/new", ProcessMethod: "原图直出",
	}); err != nil {
		t.Fatalf("保存待提交版本失败: %v", err)
	}
	if _, err := repo.StageEditDraft(ctx, id); err != nil {
		t.Fatalf("暂存失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx, `UPDATE post_images SET status=?, remote_file_id='f3' WHERE post_id=? AND item_key='k3'`, ImageStatusStored, id); err != nil {
		t.Fatalf("补传 k3 失败: %v", err)
	}
	if _, err := repo.ApplyEditDraft(ctx, id); err != nil {
		t.Fatalf("应用版本失败: %v", err)
	}
	applied, err := repo.Get(ctx, id)
	if err != nil {
		t.Fatalf("读取应用后的帖子失败: %v", err)
	}
	if applied.DownloadURL != "https://pan.example.com/s/new" || applied.ProcessMethod != "原图直出" {
		t.Errorf("应用后的选填字段 = %q/%q", applied.DownloadURL, applied.ProcessMethod)
	}
	// 保留项短码不变、仍可读。
	if _, err := repo.PublicImage(ctx, code1); err != nil {
		t.Fatalf("切后 k1 应仍可读: %v", err)
	}
	// 被移除项切换后不可读。
	if _, err := repo.PublicImage(ctx, code2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("切后 k2 应 404，实得 %v", err)
	}
	// 新增项在存图后按新短码可读。
	mustExec(`UPDATE post_images SET status = ?, remote_file_id = 'f3' WHERE post_id = ? AND item_key = 'k3'`, ImageStatusStored, id)
	var code3 string
	_ = repo.handle.QueryRowContext(ctx, `SELECT short_code FROM post_images WHERE post_id=? AND item_key='k3'`, id).Scan(&code3)
	if _, err := repo.PublicImage(ctx, code3); err != nil {
		t.Fatalf("切后新增 k3 存图应可读: %v", err)
	}
	var pv int
	_ = repo.handle.QueryRowContext(ctx, `SELECT public_version FROM posts WHERE id=?`, id).Scan(&pv)
	if pv == 0 {
		t.Fatalf("public_version 应已切换，实为 %d", pv)
	}
}

func TestRestorePublishVersionRevertsToPrevious(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "原版", ImageCount: 2, UploadMode: "photo", Status: StatusUploading}, []string{"k1", "k2"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	exec := func(q string, args ...any) {
		if _, e := repo.handle.ExecContext(ctx, q, args...); e != nil {
			t.Fatalf("执行失败: %v", e)
		}
	}
	exec(`UPDATE post_images SET status = ?, remote_file_id = 'f' WHERE post_id = ?`, ImageStatusStored, id)
	exec(`UPDATE posts SET is_public = 1, status = ? WHERE id = ?`, StatusCompleted, id)
	var code2 string
	_ = repo.handle.QueryRowContext(ctx, `SELECT short_code FROM post_images WHERE post_id=? AND item_key='k2'`, id).Scan(&code2)
	if err := repo.SaveEditDraft(ctx, EditDraft{PostID: id, Title: "新版", Keys: []string{"k1", "k3"}, Tags: []string{}}); err != nil {
		t.Fatalf("保存待提交版本失败: %v", err)
	}
	if _, err := repo.StageEditDraft(ctx, id); err != nil {
		t.Fatalf("暂存失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx, `UPDATE post_images SET status=?, remote_file_id='f3' WHERE post_id=? AND item_key='k3'`, ImageStatusStored, id); err != nil {
		t.Fatalf("补传 k3 失败: %v", err)
	}
	if _, err := repo.ApplyEditDraft(ctx, id); err != nil {
		t.Fatalf("应用版本失败: %v", err)
	}
	if _, err := repo.PublicImage(ctx, code2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("切后 k2 应 404")
	}
	ok, err := repo.RestorePublishVersion(ctx, id)
	if err != nil || !ok {
		t.Fatalf("恢复失败: ok=%v err=%v", ok, err)
	}
	// 切回旧版本：k2 复现可读、标题还原。
	if _, err := repo.PublicImage(ctx, code2); err != nil {
		t.Fatalf("恢复后 k2 应可读: %v", err)
	}
	var title string
	var pv int
	_ = repo.handle.QueryRowContext(ctx, `SELECT title, public_version FROM posts WHERE id=?`, id).Scan(&title, &pv)
	if title != "原版" || pv != 0 {
		t.Fatalf("恢复后 title=%q public_version=%d，期望 原版/0", title, pv)
	}
}

func TestBeginRepublishMaintenanceWindow(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "x", ImageCount: 1, UploadMode: "photo", Status: StatusUploading}, []string{"k1"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	if err := repo.BeginRepublish(ctx, id, []string{"a"}, []string{"u1"}); err != nil {
		t.Fatalf("进入维护窗口失败: %v", err)
	}
	if active, err := repo.MaintenanceActive(ctx, id); err != nil || !active {
		t.Fatalf("应处于维护窗口 active=%v err=%v", active, err)
	}
	if err := repo.FinishRepublish(ctx, id, false); err != nil {
		t.Fatalf("结束维护窗口失败: %v", err)
	}
	if active, _ := repo.MaintenanceActive(ctx, id); active {
		t.Fatalf("失败结束后维护窗口应解除")
	}
}

func TestRestorePublishVersionSnapshotRetainedForRetry(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "原版", ImageCount: 1, UploadMode: "photo", Status: StatusUploading}, []string{"k1"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	_, _ = repo.handle.ExecContext(ctx, `UPDATE post_images SET status=?, remote_file_id='f' WHERE post_id=?`, ImageStatusStored, id)
	_, _ = repo.handle.ExecContext(ctx, `UPDATE posts SET is_public=1, status=? WHERE id=?`, StatusCompleted, id)
	if err := repo.SaveEditDraft(ctx, EditDraft{PostID: id, Title: "新版", Keys: []string{"k2"}, Tags: []string{}}); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if _, err := repo.StageEditDraft(ctx, id); err != nil {
		t.Fatalf("暂存失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx, `UPDATE post_images SET status=?, remote_file_id='f2' WHERE post_id=? AND item_key='k2'`, ImageStatusStored, id); err != nil {
		t.Fatalf("补传 k2 失败: %v", err)
	}
	if _, err := repo.ApplyEditDraft(ctx, id); err != nil {
		t.Fatalf("应用失败: %v", err)
	}
	if ok, err := repo.RestorePublishVersion(ctx, id); !ok || err != nil {
		t.Fatalf("首次恢复应成功: ok=%v err=%v", ok, err)
	}
	// 未调用 ClearRestoreSnapshot 前，快照应保留，再次恢复仍可成功（失败重试不 404）。
	if ok, err := repo.RestorePublishVersion(ctx, id); !ok || err != nil {
		t.Fatalf("重试恢复应仍成功（快照未被提前清除）: ok=%v err=%v", ok, err)
	}
	if err := repo.ClearRestoreSnapshot(ctx, id); err != nil {
		t.Fatalf("清理快照失败: %v", err)
	}
	if ok, _ := repo.RestorePublishVersion(ctx, id); ok {
		t.Fatalf("清理后不应再有可恢复快照")
	}
}

func TestEnqueueWithIntentRejectsStaleRound(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "x", ImageCount: 1, UploadMode: "photo", Status: StatusUploading}, []string{"k1"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	// 过期轮次（当前为 0）应被拒绝，而不是 200 queued。
	if _, err := repo.EnqueueWithIntent(ctx, id, 999, nil); !errors.Is(err, ErrControlInvalid) {
		t.Fatalf("过期轮次应返回 ErrControlInvalid，实得 %v", err)
	}
}

func TestPublishInfoUsesVersionMemberOrder(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "原", ImageCount: 2, UploadMode: "photo", Status: StatusUploading}, []string{"k1", "k2"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	exec := func(q string, args ...any) {
		if _, e := repo.handle.ExecContext(ctx, q, args...); e != nil {
			t.Fatalf("执行失败: %v", e)
		}
	}
	exec(`UPDATE post_images SET status=?, remote_file_id='f' WHERE post_id=?`, ImageStatusStored, id)
	exec(`UPDATE posts SET is_public=1, status=? WHERE id=?`, StatusCompleted, id)
	if err := repo.SaveEditDraft(ctx, EditDraft{PostID: id, Title: "新", Keys: []string{"k1", "k3"}, Tags: []string{}}); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if _, err := repo.StageEditDraft(ctx, id); err != nil {
		t.Fatalf("暂存失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx, `UPDATE post_images SET status=?, remote_file_id='f3' WHERE post_id=? AND item_key='k3'`, ImageStatusStored, id); err != nil {
		t.Fatalf("补传 k3 失败: %v", err)
	}
	if _, err := repo.ApplyEditDraft(ctx, id); err != nil {
		t.Fatalf("应用失败: %v", err)
	}
	exec(`UPDATE post_images SET status=?, remote_file_id='f3' WHERE post_id=? AND item_key='k3'`, ImageStatusStored, id)
	info, err := repo.PublishInfo(ctx, id)
	if err != nil {
		t.Fatalf("读取发布信息失败: %v", err)
	}
	keys := make([]string, 0, len(info.Images))
	for _, image := range info.Images {
		keys = append(keys, image.ItemKey)
	}
	if len(keys) != 2 || keys[0] != "k1" || keys[1] != "k3" {
		t.Fatalf("发布取图顺序 = %v，期望 [k1 k3]（不含已删 k2、按成员顺序）", keys)
	}
}

func TestApplyEditDraftRejectsPendingNewMedia(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "原", ImageCount: 1, UploadMode: "photo", Status: StatusUploading}, []string{"k1"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	_, _ = repo.handle.ExecContext(ctx, `UPDATE post_images SET status=?, remote_file_id='f' WHERE post_id=?`, ImageStatusStored, id)
	_, _ = repo.handle.ExecContext(ctx, `UPDATE posts SET is_public=1, status=? WHERE id=?`, StatusCompleted, id)
	if err := repo.SaveEditDraft(ctx, EditDraft{PostID: id, Title: "新", Keys: []string{"k1", "k3"}, Tags: []string{}}); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if _, err := repo.StageEditDraft(ctx, id); err != nil {
		t.Fatalf("暂存失败: %v", err)
	}
	// k3 仍 pending：切换应被拒绝。
	if _, err := repo.ApplyEditDraft(ctx, id); err == nil {
		t.Fatalf("新增项 pending 时不应允许切换公开版本")
	}
	// 存图后再切成功。
	_, _ = repo.handle.ExecContext(ctx, `UPDATE post_images SET status=?, remote_file_id='f3' WHERE post_id=? AND item_key='k3'`, ImageStatusStored, id)
	if _, err := repo.ApplyEditDraft(ctx, id); err != nil {
		t.Fatalf("存图后应可切换: %v", err)
	}
}

func TestReorderAllowsPausedQueuedAndBlocksProcessing(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "x", ImageCount: 2, UploadMode: "photo", Status: StatusUploading}, []string{"k1", "k2"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	// 从未被 Worker 领取：queued + paused（released 未置位）允许编辑。
	if _, err := repo.handle.ExecContext(ctx, `UPDATE posts SET status=?, control_state=?, worker_released=0 WHERE id=?`, StatusQueued, ControlPaused, id); err != nil {
		t.Fatalf("置状态失败: %v", err)
	}
	if _, err := repo.ReorderImages(ctx, id, []string{"k2", "k1"}, 1, -1); err != nil {
		t.Fatalf("从未领取的暂停任务应可重排: %v", err)
	}
	// Worker 在途（publishing）禁止。
	if _, err := repo.handle.ExecContext(ctx, `UPDATE posts SET status=? WHERE id=?`, StatusPublishing, id); err != nil {
		t.Fatalf("置状态失败: %v", err)
	}
	if _, err := repo.ReorderImages(ctx, id, []string{"k1", "k2"}, 1, -1); err == nil {
		t.Fatalf("publishing 在途应拒绝重排")
	}
	// 已交还：queued + paused + released=1 允许。
	if _, err := repo.handle.ExecContext(ctx, `UPDATE posts SET status=?, worker_released=1 WHERE id=?`, StatusQueued, id); err != nil {
		t.Fatalf("置状态失败: %v", err)
	}
	if _, err := repo.ReorderImages(ctx, id, []string{"k1", "k2"}, 1, -1); err != nil {
		t.Fatalf("已交还的暂停任务应可重排: %v", err)
	}
}

// TestApplyEditDraftAppendsWithoutRetransmitting 覆盖纯追加：旧图零重传、新图入库后切换公开版本，
// 并校验恢复上一版会把公开版张数一起还原。
func TestApplyEditDraftAppendsWithoutRetransmitting(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "原版", ImageCount: 2, UploadMode: "photo", Status: StatusUploading}, []string{"k1", "k2"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	exec := func(q string, args ...any) {
		if _, e := repo.handle.ExecContext(ctx, q, args...); e != nil {
			t.Fatalf("执行失败: %v", e)
		}
	}
	exec(`UPDATE post_images SET status = ?, remote_file_id = 'f', file_size = 100 WHERE post_id = ?`, ImageStatusStored, id)
	exec(`UPDATE posts SET is_public = 1, status = ?, cover_thumb_path = 'thumbs/media/1/old.webp', telegraph_paths = '["/a"]', telegraph_urls = '["https://t/a"]' WHERE id = ?`, StatusCompleted, id)

	// 记录旧图身份，追加后必须原样保留（未被重传覆盖）。
	before := map[string]struct {
		fileSize int64
		remote   string
	}{}
	rows, err := repo.handle.QueryContext(ctx, `SELECT item_key, file_size, COALESCE(remote_file_id,'') FROM post_images WHERE post_id = ?`, id)
	if err != nil {
		t.Fatalf("读取旧条目失败: %v", err)
	}
	for rows.Next() {
		var key, remote string
		var size int64
		if scanErr := rows.Scan(&key, &size, &remote); scanErr != nil {
			rows.Close()
			t.Fatalf("扫描旧条目失败: %v", scanErr)
		}
		before[key] = struct {
			fileSize int64
			remote   string
		}{size, remote}
	}
	rows.Close()

	if err := repo.SaveEditDraft(ctx, EditDraft{PostID: id, Title: "原版", Keys: []string{"k1", "k2", "k3"}, Tags: []string{}}); err != nil {
		t.Fatalf("保存待提交版本失败: %v", err)
	}
	round, err := repo.StageEditDraft(ctx, id)
	if err != nil {
		t.Fatalf("暂存失败: %v", err)
	}
	if round <= 0 {
		t.Fatalf("暂存应返回递增后的轮次，实得 %d", round)
	}
	var newSort int
	var newStatus string
	if err := repo.handle.QueryRowContext(ctx, `SELECT sort_order, status FROM post_images WHERE post_id = ? AND item_key = 'k3'`, id).Scan(&newSort, &newStatus); err != nil {
		t.Fatalf("新增条目未预建: %v", err)
	}
	if newSort != 3 || newStatus != ImageStatusPending {
		t.Fatalf("新增条目 sort=%d status=%s，期望 3/pending", newSort, newStatus)
	}
	// 新增项补传完成（key 不变、序号允许大于公开版张数）。
	exec(`UPDATE post_images SET status = ?, remote_file_id = 'f3', file_size = 300 WHERE post_id = ? AND item_key = 'k3'`, ImageStatusStored, id)
	if _, err := repo.ApplyEditDraft(ctx, id); err != nil {
		t.Fatalf("应用版本失败: %v", err)
	}

	var count int
	var urls string
	if err := repo.handle.QueryRowContext(ctx, `SELECT image_count, COALESCE(telegraph_urls,'') FROM posts WHERE id = ?`, id).Scan(&count, &urls); err != nil {
		t.Fatalf("读取图集失败: %v", err)
	}
	if count != 3 {
		t.Fatalf("公开版张数 = %d，期望 3", count)
	}
	if urls != `["https://t/a"]` {
		t.Fatalf("追加不应改动原分享链接，实得 %s", urls)
	}
	// 换封面后恢复上一版：封面缩略图也要回到上一版，不能继续显示已删旧封面。
	exec(`UPDATE posts SET cover_thumb_path = 'thumbs/media/1/new.webp' WHERE id = ?`, id)
	for key, old := range before {
		var size int64
		var remote string
		if err := repo.handle.QueryRowContext(ctx, `SELECT file_size, COALESCE(remote_file_id,'') FROM post_images WHERE post_id = ? AND item_key = ?`, id, key).Scan(&size, &remote); err != nil {
			t.Fatalf("读取旧条目 %s 失败: %v", key, err)
		}
		if size != old.fileSize || remote != old.remote {
			t.Fatalf("旧条目 %s 被重传覆盖：size=%d remote=%s", key, size, remote)
		}
	}

	if ok, err := repo.RestorePublishVersion(ctx, id); !ok || err != nil {
		t.Fatalf("恢复失败: ok=%v err=%v", ok, err)
	}
	if err := repo.handle.QueryRowContext(ctx, `SELECT image_count FROM posts WHERE id = ?`, id).Scan(&count); err != nil {
		t.Fatalf("恢复后读取张数失败: %v", err)
	}
	if count != 2 {
		t.Fatalf("恢复后公开版张数 = %d，期望回到 2", count)
	}
	var coverThumb string
	if err := repo.handle.QueryRowContext(ctx, `SELECT COALESCE(cover_thumb_path,'') FROM posts WHERE id = ?`, id).Scan(&coverThumb); err != nil {
		t.Fatalf("恢复后读取封面失败: %v", err)
	}
	if coverThumb != "thumbs/media/1/old.webp" {
		t.Fatalf("恢复后封面缩略图 = %q，期望回到上一版", coverThumb)
	}
}

// TestUpdateDraftMetaAllowsPausedQueued 覆盖 Worker 已交还的暂停任务：元信息可保存，
// 未暂停的排队任务仍拒绝，避免与 Worker 领取竞争。
func TestUpdateDraftMetaAllowsPausedQueued(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "暂停草稿", ImageCount: 1, UploadMode: "photo"}, []string{"k1"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx,
		`UPDATE posts SET status = ?, control_state = ? WHERE id = ?`, StatusQueued, ControlPaused, id); err != nil {
		t.Fatalf("设置暂停状态失败: %v", err)
	}
	if err := repo.UpdateDraftMeta(ctx, id, "暂停后标题", "说明", "作者", "photo", []string{"标签"}, 1); err != nil {
		t.Fatalf("暂停任务应允许保存元信息: %v", err)
	}
	var title string
	if err := repo.handle.QueryRowContext(ctx, `SELECT title FROM posts WHERE id = ?`, id).Scan(&title); err != nil || title != "暂停后标题" {
		t.Fatalf("标题未写入: %q err=%v", title, err)
	}
	if _, err := repo.handle.ExecContext(ctx, `UPDATE posts SET control_state = ? WHERE id = ?`, ControlRunning, id); err != nil {
		t.Fatalf("恢复运行状态失败: %v", err)
	}
	if err := repo.UpdateDraftMeta(ctx, id, "运行中标题", "", "", "photo", nil, 1); !errors.Is(err, ErrNotUploading) {
		t.Fatalf("未暂停的排队任务应拒绝，实得 %v", err)
	}
}

// TestMarkRepublishFailedKeepsPublishedState 确认发布修改失败只写可读原因，不改变公开状态，
// 且没有快照时不写，避免详情页出现无法执行的恢复入口；同步成功会清掉失败原因。
func TestMarkRepublishFailedKeepsPublishedState(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "已发布", ImageCount: 1, UploadMode: "photo", Status: StatusCompleted}, []string{"k1"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx,
		`UPDATE posts SET publish_state = ?, is_public = 1 WHERE id = ?`, PublishPublished, id); err != nil {
		t.Fatalf("设置发布状态失败: %v", err)
	}
	if err := repo.MarkRepublishFailed(ctx, id, "失败原因"); err != nil {
		t.Fatalf("记录失败出错: %v", err)
	}
	var note string
	_ = repo.handle.QueryRowContext(ctx, `SELECT COALESCE(publish_error,'') FROM posts WHERE id = ?`, id).Scan(&note)
	if note != "" {
		t.Fatalf("没有快照时不应写失败原因，实得 %q", note)
	}
	if _, err := repo.handle.ExecContext(ctx, `UPDATE posts SET publish_snapshot_paths = '["/a"]' WHERE id = ?`, id); err != nil {
		t.Fatalf("写快照失败: %v", err)
	}
	if err := repo.MarkRepublishFailed(ctx, id, "失败原因"); err != nil {
		t.Fatalf("记录失败出错: %v", err)
	}
	var state string
	_ = repo.handle.QueryRowContext(ctx, `SELECT COALESCE(publish_state,''), COALESCE(publish_error,'') FROM posts WHERE id = ?`, id).Scan(&state, &note)
	if state != PublishPublished || note != "失败原因" {
		t.Fatalf("失败后 state=%q note=%q，期望保持 published 并写入原因", state, note)
	}
	if err := repo.FinishRepublish(ctx, id, true); err != nil {
		t.Fatalf("结束发布失败: %v", err)
	}
	_ = repo.handle.QueryRowContext(ctx, `SELECT COALESCE(publish_error,'') FROM posts WHERE id = ?`, id).Scan(&note)
	if note != "" {
		t.Fatalf("同步成功后应清掉失败原因，实得 %q", note)
	}
}

// TestPublishSnapshotCoverPathReadsMeta 确认快照封面路径可读，供换封面时避免删除仍被引用的文件。
func TestPublishSnapshotCoverPathReadsMeta(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.CreateWithImages(ctx, Post{Title: "封面", ImageCount: 1, UploadMode: "photo"}, []string{"k1"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx,
		`UPDATE posts SET publish_snapshot_meta = '{"cover_thumb_path":"covers/old.webp"}' WHERE id = ?`, id); err != nil {
		t.Fatalf("写快照失败: %v", err)
	}
	path, err := repo.PublishSnapshotCoverPath(ctx, id)
	if err != nil || path != "covers/old.webp" {
		t.Fatalf("读取快照封面 = %q err=%v", path, err)
	}
}
