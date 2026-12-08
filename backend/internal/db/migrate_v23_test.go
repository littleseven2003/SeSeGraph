package db

import (
	"context"
	"path/filepath"
	"testing"
)

// legacyV22Schema 建出 v22 的 posts 与 post_edit_drafts：缺下载链接与处理方式两列。
// 其余列保持齐全，迁移里针对旧库的回填与索引才有可用的表结构。
var legacyV22Statements = []string{
	`CREATE TABLE posts (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		title TEXT NOT NULL,
		description TEXT DEFAULT '',
		author_name TEXT DEFAULT '',
		cover_thumb_path TEXT DEFAULT '',
		telegraph_urls TEXT DEFAULT '[]',
		telegraph_paths TEXT DEFAULT '[]',
		image_count INTEGER DEFAULT 0,
		upload_mode TEXT DEFAULT 'photo',
		status TEXT DEFAULT 'queued',
		control_state TEXT DEFAULT 'running',
		upload_round INTEGER NOT NULL DEFAULT 0,
		error_message TEXT DEFAULT '',
		is_disabled INTEGER DEFAULT 0,
		is_public INTEGER DEFAULT 0,
		cover_sort_order INTEGER DEFAULT NULL,
		publish_path_mode TEXT DEFAULT '',
		publish_slug TEXT DEFAULT '',
		publish_state TEXT DEFAULT 'idle',
		publish_error TEXT DEFAULT '',
		pending_delete INTEGER NOT NULL DEFAULT 0,
		published_at DATETIME DEFAULT NULL,
		views_count INTEGER NOT NULL DEFAULT 0,
		views_updated_at DATETIME DEFAULT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		compressed_count INTEGER,
		publish_intent TEXT DEFAULT '',
		maintenance INTEGER NOT NULL DEFAULT 0,
		publish_snapshot_paths TEXT DEFAULT '',
		publish_snapshot_urls TEXT DEFAULT '',
		public_version INTEGER NOT NULL DEFAULT 0,
		draft_version INTEGER NOT NULL DEFAULT 0,
		publish_snapshot_meta TEXT DEFAULT '',
		publish_snapshot_version INTEGER NOT NULL DEFAULT 0,
		worker_released INTEGER NOT NULL DEFAULT 0
	)`,
	`CREATE TABLE post_edit_drafts (
		post_id INTEGER PRIMARY KEY,
		title TEXT DEFAULT '',
		description TEXT DEFAULT '',
		author_name TEXT DEFAULT '',
		tags_json TEXT DEFAULT '[]',
		keys_json TEXT DEFAULT '[]',
		cover_sort_order INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (post_id) REFERENCES posts(id) ON DELETE CASCADE
	)`,
}

// TestMigrateAddsMetaFieldsV23 验证 v22 旧库升级后补上两列，旧数据默认空串，
// 二次迁移不覆盖已经写入的值。
func TestMigrateAddsMetaFieldsV23(t *testing.T) {
	handle, err := Open(filepath.Join(t.TempDir(), "legacy-v22.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	ctx := context.Background()

	for _, statement := range legacyV22Statements {
		if _, err := handle.ExecContext(ctx, statement); err != nil {
			t.Fatalf("创建旧表失败: %v", err)
		}
	}
	if _, err := handle.ExecContext(ctx,
		`INSERT INTO posts (id, title, status) VALUES (1, '旧图集', 'completed')`); err != nil {
		t.Fatalf("写入旧帖子失败: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		`INSERT INTO post_edit_drafts (post_id, title) VALUES (1, '旧待提交版本')`); err != nil {
		t.Fatalf("写入旧待提交版本失败: %v", err)
	}
	if _, err := handle.ExecContext(ctx, "PRAGMA user_version = 22"); err != nil {
		t.Fatalf("写入旧版本号失败: %v", err)
	}

	if err := Migrate(ctx, handle); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	var version int
	if err := handle.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatalf("读取版本号失败: %v", err)
	}
	if version != SchemaVersion {
		t.Fatalf("版本 = %d，期望 %d", version, SchemaVersion)
	}

	// 旧帖子与旧待提交版本都应补成空串，而不是 NULL。
	var postURL, postMethod, draftURL, draftMethod string
	if err := handle.QueryRowContext(ctx,
		`SELECT download_url, process_method FROM posts WHERE id = 1`).Scan(&postURL, &postMethod); err != nil {
		t.Fatalf("读取帖子新字段失败: %v", err)
	}
	if err := handle.QueryRowContext(ctx,
		`SELECT download_url, process_method FROM post_edit_drafts WHERE post_id = 1`).Scan(&draftURL, &draftMethod); err != nil {
		t.Fatalf("读取待提交新字段失败: %v", err)
	}
	if postURL != "" || postMethod != "" || draftURL != "" || draftMethod != "" {
		t.Fatalf("旧数据默认值应为空串，实际帖子 %q/%q，待提交 %q/%q", postURL, postMethod, draftURL, draftMethod)
	}

	// 写入新值后再次迁移，已有内容不能被默认值覆盖。
	if _, err := handle.ExecContext(ctx,
		`UPDATE posts SET download_url = 'https://pan.example.com/s/abc', process_method = '原图直出' WHERE id = 1`); err != nil {
		t.Fatalf("写入新字段失败: %v", err)
	}
	if _, err := handle.ExecContext(ctx,
		`UPDATE post_edit_drafts SET download_url = 'magnet:?xt=urn:btih:abc', process_method = '压缩包' WHERE post_id = 1`); err != nil {
		t.Fatalf("写入待提交新字段失败: %v", err)
	}
	if err := Migrate(ctx, handle); err != nil {
		t.Fatalf("重复迁移失败: %v", err)
	}
	if err := handle.QueryRowContext(ctx,
		`SELECT download_url, process_method FROM posts WHERE id = 1`).Scan(&postURL, &postMethod); err != nil {
		t.Fatalf("重复迁移后读取帖子失败: %v", err)
	}
	if err := handle.QueryRowContext(ctx,
		`SELECT download_url, process_method FROM post_edit_drafts WHERE post_id = 1`).Scan(&draftURL, &draftMethod); err != nil {
		t.Fatalf("重复迁移后读取待提交失败: %v", err)
	}
	if postURL != "https://pan.example.com/s/abc" || postMethod != "原图直出" ||
		draftURL != "magnet:?xt=urn:btih:abc" || draftMethod != "压缩包" {
		t.Fatalf("重复迁移改动了新字段，实际帖子 %q/%q，待提交 %q/%q", postURL, postMethod, draftURL, draftMethod)
	}
}
