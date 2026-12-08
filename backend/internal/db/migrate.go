package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SchemaVersion 是当前代码期望的数据库结构版本，写入 SQLite 的 user_version。
const SchemaVersion = 23

// schemaStatements 是首次建库所需的语句，顺序即执行顺序。
var schemaStatements = []string{
	`CREATE TABLE IF NOT EXISTS settings (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`,
	`CREATE TABLE IF NOT EXISTS posts (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		title TEXT NOT NULL,
		description TEXT DEFAULT '',
		author_name TEXT DEFAULT '',
		download_url TEXT NOT NULL DEFAULT '',
		process_method TEXT NOT NULL DEFAULT '',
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
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`,
	`CREATE TABLE IF NOT EXISTS post_images (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		post_id INTEGER NOT NULL,
		sort_order INTEGER NOT NULL,
		item_key TEXT NOT NULL DEFAULT '',
		short_code TEXT NOT NULL UNIQUE,
		storage_provider TEXT DEFAULT 'telegram',
		remote_file_id TEXT DEFAULT '',
		remote_message_id INTEGER DEFAULT 0,
		mime_type TEXT DEFAULT 'image/jpeg',
		file_size INTEGER DEFAULT 0,
		temp_file_path TEXT DEFAULT '',
		status TEXT DEFAULT 'pending',
		error_message TEXT DEFAULT '',
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (post_id) REFERENCES posts(id) ON DELETE CASCADE
	)`,
	`CREATE INDEX IF NOT EXISTS idx_post_images_post_id ON post_images(post_id, sort_order)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_post_images_short_code ON post_images(short_code)`,
	`CREATE TABLE IF NOT EXISTS post_edit_drafts (
		post_id INTEGER PRIMARY KEY,
		title TEXT DEFAULT '',
		description TEXT DEFAULT '',
		author_name TEXT DEFAULT '',
		download_url TEXT NOT NULL DEFAULT '',
		process_method TEXT NOT NULL DEFAULT '',
		tags_json TEXT DEFAULT '[]',
		keys_json TEXT DEFAULT '[]',
		cover_sort_order INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		FOREIGN KEY (post_id) REFERENCES posts(id) ON DELETE CASCADE
	)`,
	`CREATE TABLE IF NOT EXISTS tags (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE
	)`,
	`CREATE TABLE IF NOT EXISTS post_version_images (
		post_id INTEGER NOT NULL,
		version INTEGER NOT NULL,
		image_id INTEGER NOT NULL,
		sort_order INTEGER NOT NULL,
		PRIMARY KEY (post_id, version, image_id),
		FOREIGN KEY (post_id) REFERENCES posts(id) ON DELETE CASCADE,
		FOREIGN KEY (image_id) REFERENCES post_images(id) ON DELETE CASCADE
	)`,
	`CREATE INDEX IF NOT EXISTS idx_post_version_images_lookup ON post_version_images(post_id, version, sort_order)`,
	`CREATE TRIGGER IF NOT EXISTS trg_post_images_member_ins AFTER INSERT ON post_images BEGIN
		INSERT OR IGNORE INTO post_version_images (post_id, version, image_id, sort_order) VALUES (NEW.post_id, 0, NEW.id, NEW.sort_order);
	END`,
	`CREATE TRIGGER IF NOT EXISTS trg_post_images_member_upd AFTER UPDATE OF sort_order ON post_images BEGIN
		UPDATE post_version_images SET sort_order = NEW.sort_order WHERE image_id = NEW.id AND version = 0;
	END`,
	`CREATE TABLE IF NOT EXISTS image_file_refs (
		image_id INTEGER NOT NULL,
		bot_id INTEGER NOT NULL,
		file_id TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (image_id, bot_id),
		FOREIGN KEY (image_id) REFERENCES post_images(id) ON DELETE CASCADE
	)`,
	`CREATE INDEX IF NOT EXISTS idx_image_file_refs_image ON image_file_refs(image_id)`,
	`CREATE TABLE IF NOT EXISTS post_tags (
		post_id INTEGER NOT NULL,
		tag_id INTEGER NOT NULL,
		PRIMARY KEY (post_id, tag_id),
		FOREIGN KEY (post_id) REFERENCES posts(id) ON DELETE CASCADE,
		FOREIGN KEY (tag_id) REFERENCES tags(id) ON DELETE CASCADE
	)`,
	`CREATE TABLE IF NOT EXISTS admin_users (
		id INTEGER PRIMARY KEY CHECK (id = 1),
		username TEXT NOT NULL,
		password_hash TEXT NOT NULL,
		session_version INTEGER NOT NULL DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`,
	`CREATE INDEX IF NOT EXISTS idx_posts_status_created ON posts(status, created_at)`,
	`CREATE INDEX IF NOT EXISTS idx_post_images_status ON post_images(status)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS idx_post_images_post_order ON post_images(post_id, sort_order)`,
	`CREATE TABLE IF NOT EXISTS traffic_stats (
		month TEXT PRIMARY KEY,
		bytes_out INTEGER DEFAULT 0,
		request_count INTEGER DEFAULT 0,
		alert_sent INTEGER DEFAULT 0,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	)`,
}

// Migrate 按 user_version 升级数据库结构，可重复调用。
// 结构版本已满足时直接返回，不修改任何数据。
func Migrate(ctx context.Context, handle *sql.DB) error {
	if handle == nil {
		return errors.New("数据库连接为空")
	}

	var current int
	if err := handle.QueryRowContext(ctx, "PRAGMA user_version").Scan(&current); err != nil {
		return errors.New("读取数据库结构版本失败")
	}
	if current >= SchemaVersion {
		return nil
	}

	tx, err := handle.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("开启迁移事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	for _, stmt := range schemaStatements {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return errors.New("执行初始迁移失败")
		}
	}
	// 旧库升级：post 表补公开标记，默认关闭，需要管理员确认后才开启。
	if err := ensureColumn(ctx, tx, "posts", "is_public", "ALTER TABLE posts ADD COLUMN is_public INTEGER DEFAULT 0"); err != nil {
		return errors.New("升级帖子公开标记失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "publish_state", "ALTER TABLE posts ADD COLUMN publish_state TEXT DEFAULT 'idle'"); err != nil {
		return errors.New("升级发布状态失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "publish_error", "ALTER TABLE posts ADD COLUMN publish_error TEXT DEFAULT ''"); err != nil {
		return errors.New("升级发布状态失败")
	}
	// 旧库升级：补首次发布成功的时间。已发布帖用升级前的更新时间回填，未发布帖留空。
	if err := ensureColumn(ctx, tx, "posts", "published_at", "ALTER TABLE posts ADD COLUMN published_at DATETIME DEFAULT NULL"); err != nil {
		return errors.New("升级发布时间失败")
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE posts SET published_at = updated_at
		 WHERE publish_state = 'published' AND (published_at IS NULL OR published_at = '')`); err != nil {
		return errors.New("回填发布时间失败")
	}
	// 旧库升级：补浏览量缓存。visits 为空表示尚未同步，0 配合时间戳才是已确认的零浏览。
	if err := ensureColumn(ctx, tx, "posts", "views_count", "ALTER TABLE posts ADD COLUMN views_count INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级浏览量失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "views_updated_at", "ALTER TABLE posts ADD COLUMN views_updated_at DATETIME DEFAULT NULL"); err != nil {
		return errors.New("升级浏览量同步时间失败")
	}
	// 旧库升级：删除流程标记。置位后短码立即 404，远端页面清空成功才真正删本地记录。
	if err := ensureColumn(ctx, tx, "posts", "pending_delete", "ALTER TABLE posts ADD COLUMN pending_delete INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级删除标记失败")
	}
	// 旧库升级：会话版本用于让改密后的旧 Cookie 立即失效，默认 0 与升级前的令牌兼容。
	if err := ensureColumn(ctx, tx, "admin_users", "session_version", "ALTER TABLE admin_users ADD COLUMN session_version INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级会话版本失败")
	}
	// 旧库升级：任务控制状态与上传轮次。暂停可恢复，停止为终态。
	if err := ensureColumn(ctx, tx, "posts", "control_state", "ALTER TABLE posts ADD COLUMN control_state TEXT DEFAULT 'running'"); err != nil {
		return errors.New("升级任务控制状态失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "upload_round", "ALTER TABLE posts ADD COLUMN upload_round INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级上传轮次失败")
	}
	// 旧库升级：封面来源序号。空值表示沿用旧行为，不前置任何媒体。
	if err := ensureColumn(ctx, tx, "posts", "cover_sort_order", "ALTER TABLE posts ADD COLUMN cover_sort_order INTEGER DEFAULT NULL"); err != nil {
		return errors.New("升级封面序号失败")
	}
	// 旧库升级：一次性清掉历史遗留的孤立标签，并补上按标签反查帖子的索引。
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM tags WHERE id NOT IN (SELECT DISTINCT tag_id FROM post_tags)`); err != nil {
		return errors.New("清理孤立标签失败")
	}
	if _, err := tx.ExecContext(ctx,
		`CREATE INDEX IF NOT EXISTS idx_post_tags_tag_id ON post_tags(tag_id)`); err != nil {
		return errors.New("创建标签索引失败")
	}
	// 旧库升级：逐图缩略图的内容版本与落盘记录。内容版本随每次覆盖上传刷新，
	// 迟到的缩略图请求带着旧版本会被拒绝，不会覆盖替换后的媒体。
	if err := ensureColumn(ctx, tx, "post_images", "media_version", "ALTER TABLE post_images ADD COLUMN media_version TEXT DEFAULT ''"); err != nil {
		return errors.New("升级媒体内容版本失败")
	}
	if err := ensureColumn(ctx, tx, "post_images", "thumb_path", "ALTER TABLE post_images ADD COLUMN thumb_path TEXT DEFAULT ''"); err != nil {
		return errors.New("升级小图路径失败")
	}
	if err := ensureColumn(ctx, tx, "post_images", "thumb_bytes", "ALTER TABLE post_images ADD COLUMN thumb_bytes INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级小图体积失败")
	}
	if err := ensureColumn(ctx, tx, "post_images", "thumb_at", "ALTER TABLE post_images ADD COLUMN thumb_at DATETIME DEFAULT NULL"); err != nil {
		return errors.New("升级小图时间失败")
	}
	// 旧库升级：为已有媒体补一个稳定的内容版本。没有版本的记录会让抽屉跳过回存，
	// 这里一次性写入 12 位十六进制值，之后只有覆盖上传才换新。
	if _, err := tx.ExecContext(ctx,
		`UPDATE post_images SET media_version = lower(substr(hex(randomblob(6)), 1, 12))
		 WHERE COALESCE(media_version, '') = ''`); err != nil {
		return errors.New("回填媒体内容版本失败")
	}
	// 旧库升级：首次入队时冻结的链接生成方式与随机短码，重启后沿用同一套取值。
	if err := ensureColumn(ctx, tx, "posts", "publish_path_mode", "ALTER TABLE posts ADD COLUMN publish_path_mode TEXT DEFAULT ''"); err != nil {
		return errors.New("升级链接生成方式失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "publish_slug", "ALTER TABLE posts ADD COLUMN publish_slug TEXT DEFAULT ''"); err != nil {
		return errors.New("升级链接短码失败")
	}
	// 旧库升级：压缩在浏览器里完成，记录提交时已处理的项数；
	// 旧任务留空表示没有这项记录，界面按未记录展示而不是补一个猜测值。
	if err := ensureColumn(ctx, tx, "posts", "compressed_count", "ALTER TABLE posts ADD COLUMN compressed_count INTEGER"); err != nil {
		return errors.New("升级压缩进度字段失败")
	}
	// 旧库升级：提交时选择的发布意图。空值表示只存图或旧任务，保持原有权限。
	if err := ensureColumn(ctx, tx, "posts", "publish_intent", "ALTER TABLE posts ADD COLUMN publish_intent TEXT DEFAULT ''"); err != nil {
		return errors.New("升级发布意图字段失败")
	}
	// 旧库升级：记录每张图的来源 Bot 与原频道，供封禁后由池内其他 Bot 接管。
	if err := ensureColumn(ctx, tx, "post_images", "source_bot_id", "ALTER TABLE post_images ADD COLUMN source_bot_id INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级图片来源 Bot 失败")
	}
	if err := ensureColumn(ctx, tx, "post_images", "source_chat_id", "ALTER TABLE post_images ADD COLUMN source_chat_id TEXT NOT NULL DEFAULT ''"); err != nil {
		return errors.New("升级图片来源频道失败")
	}
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS image_file_refs (
		image_id INTEGER NOT NULL,
		bot_id INTEGER NOT NULL,
		file_id TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		PRIMARY KEY (image_id, bot_id),
		FOREIGN KEY (image_id) REFERENCES post_images(id) ON DELETE CASCADE
	)`); err != nil {
		return errors.New("升级图片文件引用表失败")
	}
	if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_image_file_refs_image ON image_file_refs(image_id)`); err != nil {
		return errors.New("升级图片文件引用索引失败")
	}
	// 已存图片的来源按升级前的全局归属回填：只对「低于 v15 的旧库」执行一次，
	// 避免已在 v15+ 的库重复回填把未知来源写成当前全局 Bot/频道（多 Bot 场景会张冠李戴）。
	if current < 15 {
		if _, err := tx.ExecContext(ctx, `UPDATE post_images
			SET source_bot_id = COALESCE((SELECT CAST(value AS INTEGER) FROM settings WHERE key = 'telegram.bot_id'), 0)
			WHERE status = 'stored' AND source_bot_id = 0`); err != nil {
			return errors.New("回填图片来源 Bot 失败")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE post_images
			SET source_chat_id = COALESCE((SELECT value FROM settings WHERE key = 'telegram.channel_id'), '')
			WHERE status = 'stored' AND source_chat_id = ''`); err != nil {
			return errors.New("回填图片来源频道失败")
		}
	}
	// 旧库升级：为每条媒体补稳定条目身份 item_key。v15 已有行按 legacy-<id> 回填，
	// 原 id、短码、Bot 文件引用与 Telegraph 路径保持不动；之后的上传/续传按 key 寻址。
	if err := ensureColumn(ctx, tx, "post_images", "item_key", "ALTER TABLE post_images ADD COLUMN item_key TEXT NOT NULL DEFAULT ''"); err != nil {
		return errors.New("升级条目身份字段失败")
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE post_images SET item_key = 'legacy-' || id WHERE COALESCE(item_key, '') = ''`); err != nil {
		return errors.New("回填条目身份失败")
	}
	if _, err := tx.ExecContext(ctx,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_post_images_post_key ON post_images(post_id, item_key) WHERE item_key <> ''`); err != nil {
		return errors.New("创建条目身份索引失败")
	}
	// 发布修改维护窗口与失败恢复：应用修改期间短暂锁定公开媒体，并快照上一版路径/地址用于恢复。
	if err := ensureColumn(ctx, tx, "posts", "maintenance", "ALTER TABLE posts ADD COLUMN maintenance INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级维护窗口字段失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "publish_snapshot_paths", "ALTER TABLE posts ADD COLUMN publish_snapshot_paths TEXT DEFAULT ''"); err != nil {
		return errors.New("升级发布快照字段失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "publish_snapshot_urls", "ALTER TABLE posts ADD COLUMN publish_snapshot_urls TEXT DEFAULT ''"); err != nil {
		return errors.New("升级发布快照地址字段失败")
	}
	// 已发布编辑的媒体版本归属：post_images.version 标记所属版本，posts.public_version 指向当前对外版本，
	// draft_version 指向编辑中的待提交版本。旧数据统一回填为版本 0（即当前公开版本）。
	if err := ensureColumn(ctx, tx, "post_images", "version", "ALTER TABLE post_images ADD COLUMN version INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级媒体版本字段失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "public_version", "ALTER TABLE posts ADD COLUMN public_version INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级公开版本字段失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "draft_version", "ALTER TABLE posts ADD COLUMN draft_version INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级草稿版本字段失败")
	}
	// 只在「低于 v20 的旧库」首次升级时回填版本 0 成员；v20+ 已迁移库重复启动不得改回公开成员
	//（否则会把暂存未应用的 pending 图重新加回公开版本）。
	// 回填范围含 stored 与 uploaded：v15 旧库里「已上传待同步」的图升级后由 Worker 存成 stored，
	// 若首次迁移不建成员关系，会出现存图成功但图集显示 0 张。
	if current < 20 {
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO post_version_images (post_id, version, image_id, sort_order)
			 SELECT post_id, 0, id, sort_order FROM post_images WHERE status IN (?, ?)`, "stored", "uploaded"); err != nil {
			return errors.New("回填媒体版本成员失败")
		}
	}
	// 恢复上一版所需快照：上一版元信息（标题/说明/作者/封面/标签）与版本号。
	if err := ensureColumn(ctx, tx, "posts", "publish_snapshot_meta", "ALTER TABLE posts ADD COLUMN publish_snapshot_meta TEXT DEFAULT ''"); err != nil {
		return errors.New("升级恢复元信息快照字段失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "publish_snapshot_version", "ALTER TABLE posts ADD COLUMN publish_snapshot_version INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级恢复版本快照字段失败")
	}
	// Worker 显式交还标记：处理完当前项、把任务放回队列时置 1，编辑端据此判断可重排。
	if err := ensureColumn(ctx, tx, "posts", "worker_released", "ALTER TABLE posts ADD COLUMN worker_released INTEGER NOT NULL DEFAULT 0"); err != nil {
		return errors.New("升级 Worker 交还标记失败")
	}
	// 旧库升级：下载链接与处理方式都是选填元信息，统一按「缺省空串」补齐，
	// 升级后旧帖子读出来仍是空串，不需要额外回填。
	if err := ensureColumn(ctx, tx, "posts", "download_url", "ALTER TABLE posts ADD COLUMN download_url TEXT NOT NULL DEFAULT ''"); err != nil {
		return errors.New("升级下载链接字段失败")
	}
	if err := ensureColumn(ctx, tx, "posts", "process_method", "ALTER TABLE posts ADD COLUMN process_method TEXT NOT NULL DEFAULT ''"); err != nil {
		return errors.New("升级处理方式字段失败")
	}
	if err := ensureColumn(ctx, tx, "post_edit_drafts", "download_url", "ALTER TABLE post_edit_drafts ADD COLUMN download_url TEXT NOT NULL DEFAULT ''"); err != nil {
		return errors.New("升级待提交下载链接字段失败")
	}
	if err := ensureColumn(ctx, tx, "post_edit_drafts", "process_method", "ALTER TABLE post_edit_drafts ADD COLUMN process_method TEXT NOT NULL DEFAULT ''"); err != nil {
		return errors.New("升级待提交处理方式字段失败")
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)); err != nil {
		return errors.New("写入数据库结构版本失败")
	}
	if err := tx.Commit(); err != nil {
		return errors.New("提交迁移事务失败")
	}
	return nil
}

// ensureColumn 在列缺失时执行加列语句，保证旧库升级可重复执行。
func ensureColumn(ctx context.Context, tx *sql.Tx, table, column, ddl string) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info("+table+")")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			cid        int
			name       string
			typeName   string
			notNull    int
			defaultV   sql.NullString
			primaryKey int
		)
		if err := rows.Scan(&cid, &name, &typeName, &notNull, &defaultV, &primaryKey); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, ddl)
	return err
}
