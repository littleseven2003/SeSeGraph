package posts

import (
	"context"
	"encoding/json"
	"testing"
)

// TestMetaFieldsRoundTrip 验证建帖、读取、详情与发布信息都带下载链接与处理方式。
func TestMetaFieldsRoundTrip(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.Create(ctx, Post{
		Title:         "元信息帖",
		DownloadURL:   "https://pan.example.com/s/abc",
		ProcessMethod: "原图直出",
		ImageCount:    1,
	})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}

	stored, err := repo.Get(ctx, id)
	if err != nil {
		t.Fatalf("读取帖子失败: %v", err)
	}
	if stored.DownloadURL != "https://pan.example.com/s/abc" || stored.ProcessMethod != "原图直出" {
		t.Errorf("Get 字段 = %q/%q", stored.DownloadURL, stored.ProcessMethod)
	}
	detail, err := repo.GalleryDetail(ctx, id)
	if err != nil {
		t.Fatalf("读取详情失败: %v", err)
	}
	if detail.DownloadURL != "https://pan.example.com/s/abc" || detail.ProcessMethod != "原图直出" {
		t.Errorf("详情字段 = %q/%q", detail.DownloadURL, detail.ProcessMethod)
	}
	info, err := repo.PublishInfo(ctx, id)
	if err != nil {
		t.Fatalf("读取发布信息失败: %v", err)
	}
	if info.DownloadURL != "https://pan.example.com/s/abc" || info.ProcessMethod != "原图直出" {
		t.Errorf("发布信息字段 = %q/%q", info.DownloadURL, info.ProcessMethod)
	}
	page, err := repo.ListGallery(ctx, GalleryQuery{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatalf("读取列表失败: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].DownloadURL != "https://pan.example.com/s/abc" ||
		page.Items[0].ProcessMethod != "原图直出" {
		t.Errorf("列表字段 = %+v", page.Items)
	}
}

// TestEditDraftMetaFieldsRoundTrip 验证待提交版本保存与读取字段，并保留旧接口的 PATCH 语义。
func TestEditDraftMetaFieldsRoundTrip(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.Create(ctx, Post{
		Title: "图集", ImageCount: 1,
		DownloadURL: "https://old.example.com/1", ProcessMethod: "旧处理",
	})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	if err := repo.SaveEditDraft(ctx, EditDraft{
		PostID: id, Title: "新版", Keys: []string{"k1"},
		DownloadURL: "https://new.example.com/2", ProcessMethod: "新处理",
	}); err != nil {
		t.Fatalf("保存待提交版本失败: %v", err)
	}
	draft, found, err := repo.GetEditDraft(ctx, id)
	if err != nil || !found {
		t.Fatalf("读取待提交版本失败: found=%v err=%v", found, err)
	}
	if draft.DownloadURL != "https://new.example.com/2" || draft.ProcessMethod != "新处理" {
		t.Errorf("待提交字段 = %q/%q", draft.DownloadURL, draft.ProcessMethod)
	}

	// 旧 UpdateDraftMeta 不带这两个字段时应保留原值。
	if err := repo.UpdateDraftMeta(ctx, id, "标题", "说明", "作者", "photo", nil, 0); err != nil {
		t.Fatalf("更新草稿失败: %v", err)
	}
	stored, err := repo.Get(ctx, id)
	if err != nil {
		t.Fatalf("读取帖子失败: %v", err)
	}
	if stored.DownloadURL != "https://old.example.com/1" || stored.ProcessMethod != "旧处理" {
		t.Errorf("旧接口抹掉了字段: %q/%q", stored.DownloadURL, stored.ProcessMethod)
	}

	// 新接口显式写入时覆盖。
	if err := repo.UpdateDraftMetaFields(ctx, id, "标题", "说明", "作者", "photo",
		"magnet:?xt=urn:btih:abc", "压缩包", nil, 0); err != nil {
		t.Fatalf("更新草稿字段失败: %v", err)
	}
	stored, err = repo.Get(ctx, id)
	if err != nil {
		t.Fatalf("读取帖子失败: %v", err)
	}
	if stored.DownloadURL != "magnet:?xt=urn:btih:abc" || stored.ProcessMethod != "压缩包" {
		t.Errorf("新接口字段 = %q/%q", stored.DownloadURL, stored.ProcessMethod)
	}
}

// TestRestorePublishVersionRestoresMetaFields 验证快照回滚会把链接与处理方式还原到上一版。
func TestRestorePublishVersionRestoresMetaFields(t *testing.T) {
	repo := newTestRepository(t)
	ctx := context.Background()
	id, err := repo.Create(ctx, Post{
		Title: "当前版", ImageCount: 1,
		DownloadURL: "https://new.example.com/2", ProcessMethod: "新处理",
	})
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	snapshot, err := json.Marshal(map[string]any{
		"title": "上一版", "description": "旧说明", "author_name": "",
		"download_url": "https://old.example.com/1", "process_method": "旧处理",
		"cover_sort_order": 0, "tags": []string{}, "image_count": 1, "cover_thumb_path": "",
	})
	if err != nil {
		t.Fatalf("编码快照失败: %v", err)
	}
	if _, err := repo.handle.ExecContext(ctx,
		`UPDATE posts SET publish_snapshot_meta = ?, publish_snapshot_version = 0 WHERE id = ?`, string(snapshot), id); err != nil {
		t.Fatalf("写入快照失败: %v", err)
	}
	found, err := repo.RestorePublishVersion(ctx, id)
	if err != nil || !found {
		t.Fatalf("恢复失败: found=%v err=%v", found, err)
	}
	stored, err := repo.Get(ctx, id)
	if err != nil {
		t.Fatalf("读取帖子失败: %v", err)
	}
	if stored.DownloadURL != "https://old.example.com/1" || stored.ProcessMethod != "旧处理" {
		t.Errorf("恢复后字段 = %q/%q", stored.DownloadURL, stored.ProcessMethod)
	}
}
