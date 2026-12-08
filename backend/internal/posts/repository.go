package posts

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 帖子状态取值。
const (
	StatusUploading  = "uploading"
	StatusQueued     = "queued"
	StatusPublishing = "publishing"
	StatusCompleted  = "completed"
	StatusFailed     = "failed"
	// StatusStopped 是用户主动停止后的终态，不再被上传与发布队列领取。
	StatusStopped = "stopped"
)

// 任务控制状态：运行中、已暂停、已停止。
const (
	ControlRunning = "running"
	ControlPaused  = "paused"
	ControlStopped = "stopped"
)

// 发布状态取值：idle 未发布、pending 待发布、publishing 发布中、published 已发布、failed 发布失败。
const (
	PublishIdle       = "idle"
	PublishPending    = "pending"
	PublishPublishing = "publishing"
	PublishPublished  = "published"
	PublishFailed     = "failed"
)

// PublishIntentAuto 表示提交时选择了「提交并发布」，同步完成后自动入发布队列。
const PublishIntentAuto = "auto"

// 图片状态取值。
const (
	ImageStatusPending  = "pending"
	ImageStatusUploaded = "uploaded"
	ImageStatusStored   = "stored"
	ImageStatusFailed   = "failed"
)

var (
	// ErrNotFound 表示帖子或图片记录不存在。
	ErrNotFound = errors.New("帖子不存在")
	// ErrNotUploading 表示帖子已不在可上传状态。
	ErrNotUploading = errors.New("当前状态不允许继续上传")
	// ErrAlreadyQueued 表示帖子已经入队，重复提交视为成功。
	ErrAlreadyQueued = errors.New("帖子已入队")
	// ErrPublishBusy 表示帖子正在发布队列中或已有可复用的远端页面，暂不可本地改写。
	ErrPublishBusy = errors.New("帖子正在发布流程中")
	// ErrTaskRunning 表示帖子仍在进行中的任务里，删除会与队列交错。
	ErrTaskRunning = errors.New("任务正在进行中")
	// ErrItemUnknown 表示上传带的 item_key 不在该帖已声明的条目里（未知、已删或跨帖）。
	ErrItemUnknown = errors.New("条目未知或已删除")
	// ErrEditPublished 表示已发布图集需走发布修改流程，不能直接应用待提交版本。
	ErrEditPublished = errors.New("已发布图集需走发布修改")
	// ErrEditMediaChange 表示仅存图版本暂只支持改元信息/封面，媒体增删走发布修改。
	ErrEditMediaChange = errors.New("仅存图版本暂只支持修改元信息与封面")
)

// Post 是帖子元数据。
type Post struct {
	ID          int64
	Title       string
	Description string
	AuthorName  string
	// DownloadURL 是选填的下载链接，空串表示未填写。
	DownloadURL string
	// ProcessMethod 是选填的处理方式说明，空串表示未填写。
	ProcessMethod  string
	CoverThumbPath string
	ImageCount     int
	UploadMode     string
	Status         string
	ControlState   string
	UploadRound    int
	// CompressedCount 是提交时浏览器已处理的项数；nil 表示旧任务没有这项记录。
	CompressedCount *int
	// PublishIntent 是提交时选择的发布意图：auto 表示同步完成后自动入发布队列。
	PublishIntent string
	// PublishPathMode 与 PublishSlug 是提交时冻结的链接口径，与意图同事务写入。
	PublishPathMode string
	PublishSlug     string
	// ErrorMessage 是任务失败的可读原因，未失败时为空。
	ErrorMessage string
	// PublishError 是发布失败的可读原因，未发布失败时为空。
	PublishError string
	Tags         []string
}

// PublishInfo 是发布一帖所需的元数据与已存图列表。
type PublishInfo struct {
	PostID      int64
	Title       string
	Description string
	AuthorName  string
	// DownloadURL 与 ProcessMethod 是发布时写入正文的选填元信息。
	DownloadURL   string
	ProcessMethod string
	State         string
	Images        []Image
	Paths         []string
	// CoverSortOrder 是封面来源序号，0 表示未选择封面。
	CoverSortOrder int
	// PathMode 是入队时冻结的链接生成方式，Slug 是随之冻结的随机短码。
	PathMode string
	Slug     string
}

// PublicImage 是网关可以对外转发的图片信息，仅包含必要字段。
type PublicImage struct {
	ImageID      int64
	PostID       int64
	RemoteFileID string
	MIMEType     string
	UploadMode   string
	// SourceBotID 是存下这张图的 Bot 编号，0 表示升级前的旧数据还没回填。
	// 读图网关据此在没有其他引用时回到原 Bot 直读。
	SourceBotID int64
	// SourceChatID 与 SourceMessageID 定位原消息，供其他 Bot 借道转发取得自己的文件编号。
	SourceChatID    string
	SourceMessageID int64
}

// Image 是帖子中的单张图片记录。
type Image struct {
	ID        int64
	PostID    int64
	SortOrder int
	// ItemKey 是稳定的条目身份，导入时生成，序号只做展示。
	ItemKey      string
	ShortCode    string
	MimeType     string
	FileSize     int64
	TempFilePath string
	RemoteFileID string
	Status       string
	ErrorMessage string
	// MediaVersion 是这段媒体的内容版本，每次覆盖上传都会换新值。
	MediaVersion string
	// ThumbPath 是逐图缩略图相对数据目录的路径，空表示还没有。
	ThumbPath  string
	ThumbBytes int64
	// ThumbAt 是缩略图写入时间，用于判断新鲜度。
	ThumbAt string
	// SourceBotID 是这张图存入频道时使用的 Bot 编号，0 表示旧记录尚未确认。
	SourceBotID int64
	// SourceChatID 是存入时的频道编号，跨 Bot 接管时与原消息编号一起定位消息。
	SourceChatID string
}

// ImageFileRef 是某个 Bot 为同一张图取得的可读文件引用。
type ImageFileRef struct {
	ImageID   int64
	BotID     int64
	FileID    string
	CreatedAt string
}

// Repository 负责帖子与图片记录的读写。
type Repository struct {
	handle *sql.DB
}

// NewRepository 基于现有数据库连接创建仓储。
func NewRepository(handle *sql.DB) *Repository {
	return &Repository{handle: handle}
}

// CreateImages 为一组稳定条目预建 pending 行：keys 的顺序即展示序号（1..N）。
// 每条分配短码与内容版本；之后上传按 item_key 更新对应行，序号由编辑事务维护。
// 新条目身份非空且在同一帖内唯一，配合唯一索引 (post_id, item_key) 保证稳定寻址。
func (r *Repository) CreateImages(ctx context.Context, postID int64, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("开启条目事务失败")
	}
	defer func() { _ = tx.Rollback() }()
	for index, key := range keys {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" {
			return errors.New("条目身份不能为空")
		}
		code, codeErr := newShortCode()
		if codeErr != nil {
			return codeErr
		}
		version, versionErr := newMediaVersion()
		if versionErr != nil {
			return versionErr
		}
		if _, execErr := tx.ExecContext(ctx,
			`INSERT INTO post_images (post_id, sort_order, item_key, short_code, mime_type, file_size, temp_file_path, status, media_version)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			postID, index+1, trimmed, code, "image/jpeg", 0, "", "pending", version,
		); execErr != nil {
			return errors.New("预建条目失败")
		}
	}
	if err := tx.Commit(); err != nil {
		return errors.New("提交条目事务失败")
	}
	return nil
}

// ReorderResult 返回重排后的图片数量、新一轮上传轮次与需要清理的旧文件。
type ReorderResult struct {
	ImageCount   int
	UploadRound  int
	RemovedTemp  []string
	RemovedThumb []string
}

// ReorderImages 按有序 key 清单重排条目：保留现有行、删除不在清单里的行、为新增 key 建 pending 行，
// 用临时负偏移避免唯一约束冲突后写回连续 1..N，并更新总数/封面序号/轮次。
// 仅在上传中（尚未入队）或已暂停时允许编辑；入队/发布中未暂停返回 ErrNotUploading。
func (r *Repository) ReorderImages(ctx context.Context, postID int64, keys []string, coverSortOrder int, expectedRound int) (ReorderResult, error) {
	if len(keys) == 0 {
		return ReorderResult{}, errors.New("条目不能为空")
	}
	if len(keys) > 500 {
		return ReorderResult{}, errors.New("条目数量超过上限")
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" || seen[trimmed] {
			return ReorderResult{}, errors.New("条目身份不能为空或重复")
		}
		seen[trimmed] = true
	}
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return ReorderResult{}, errors.New("开启编辑事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	var status, control string
	var currentRound, released int
	err = tx.QueryRowContext(ctx,
		`SELECT status, COALESCE(control_state, 'running'), COALESCE(upload_round, 0), COALESCE(worker_released, 0) FROM posts WHERE id = ?`,
		postID).Scan(&status, &control, &currentRound, &released)
	if errors.Is(err, sql.ErrNoRows) {
		return ReorderResult{}, ErrNotFound
	}
	if err != nil {
		return ReorderResult{}, errors.New("读取帖子状态失败")
	}
	// Worker 在途（正在发布）时禁止重排。
	if status == StatusPublishing {
		return ReorderResult{}, ErrNotUploading
	}
	// 已入队但未暂停：Worker 可能即将领取，拒绝；已暂停（无论是否已被领取）允许编辑——
	// 真正的「在途」由 status=publishing 单独挡住，避免把「从未领取的暂停任务」误拒。
	if status == StatusQueued && control != ControlPaused {
		return ReorderResult{}, ErrNotUploading
	}
	if !(status == StatusUploading || status == StatusQueued || control == ControlPaused) {
		return ReorderResult{}, ErrNotUploading
	}
	// 轮次复核：请求必须基于当前轮次，避免旧标签页在任务恢复后按过期清单重排。
	if expectedRound >= 0 && expectedRound != currentRound {
		return ReorderResult{}, ErrControlInvalid
	}

	rows, err := tx.QueryContext(ctx,
		`SELECT item_key, COALESCE(temp_file_path, ''), COALESCE(thumb_path, '') FROM post_images WHERE post_id = ?`, postID)
	if err != nil {
		return ReorderResult{}, errors.New("读取现有条目失败")
	}
	type rowInfo struct {
		temp, thumb string
		exists      bool
	}
	existing := make(map[string]rowInfo, len(keys))
	for rows.Next() {
		var key, temp, thumb string
		if scanErr := rows.Scan(&key, &temp, &thumb); scanErr != nil {
			rows.Close()
			return ReorderResult{}, errors.New("读取现有条目失败")
		}
		existing[key] = rowInfo{temp: temp, thumb: thumb, exists: true}
	}
	rows.Close()

	result := ReorderResult{}
	// 删除不在新清单里的条目，并收集其临时文件/缩略图待清理。
	for key, info := range existing {
		if seen[key] {
			continue
		}
		if _, delErr := tx.ExecContext(ctx, `DELETE FROM post_images WHERE post_id = ? AND item_key = ?`, postID, key); delErr != nil {
			return ReorderResult{}, errors.New("删除条目失败")
		}
		if info.temp != "" {
			result.RemovedTemp = append(result.RemovedTemp, info.temp)
		}
		if info.thumb != "" {
			result.RemovedThumb = append(result.RemovedThumb, info.thumb)
		}
	}
	// 先整体挪到负偏移，避免与目标序号撞唯一约束。
	if _, err := tx.ExecContext(ctx, `UPDATE post_images SET sort_order = -id WHERE post_id = ?`, postID); err != nil {
		return ReorderResult{}, errors.New("重排条目失败")
	}
	for index, key := range keys {
		trimmed := strings.TrimSpace(key)
		if _, ok := existing[trimmed]; ok {
			if _, err := tx.ExecContext(ctx, `UPDATE post_images SET sort_order = ? WHERE post_id = ? AND item_key = ?`, index+1, postID, trimmed); err != nil {
				return ReorderResult{}, errors.New("重排条目失败")
			}
			continue
		}
		code, codeErr := newShortCode()
		if codeErr != nil {
			return ReorderResult{}, codeErr
		}
		version, versionErr := newMediaVersion()
		if versionErr != nil {
			return ReorderResult{}, versionErr
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO post_images (post_id, sort_order, item_key, short_code, mime_type, file_size, temp_file_path, status, media_version)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			postID, index+1, trimmed, code, "image/jpeg", 0, "", "pending", version,
		); err != nil {
			return ReorderResult{}, errors.New("新增条目失败")
		}
	}
	cover := 0
	if coverSortOrder >= 1 && coverSortOrder <= len(keys) {
		cover = coverSortOrder
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE posts SET image_count = ?, cover_sort_order = ?, upload_round = upload_round + 1, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		len(keys), cover, postID); err != nil {
		return ReorderResult{}, errors.New("更新帖子清单失败")
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(upload_round, 0) FROM posts WHERE id = ?`, postID).Scan(&result.UploadRound); err != nil {
		return ReorderResult{}, errors.New("读取轮次失败")
	}
	if err := tx.Commit(); err != nil {
		return ReorderResult{}, errors.New("提交编辑事务失败")
	}
	result.ImageCount = len(keys)
	return result, nil
}

// EditDraft 是已发布图集的待提交版本：元信息 + 有序条目清单 + 封面。
// 编辑先保存到 post_edit_drafts，访客仍看公开版本；确认后才走发布修改。
type EditDraft struct {
	PostID         int64
	Title          string
	Description    string
	AuthorName     string
	DownloadURL    string
	ProcessMethod  string
	Tags           []string
	Keys           []string
	CoverSortOrder int
}

// SaveEditDraft 写入或更新待提交版本（不影响公开版本）。
func (r *Repository) SaveEditDraft(ctx context.Context, draft EditDraft) error {
	tagsJSON, err := json.Marshal(draft.Tags)
	if err != nil {
		return errors.New("编码标签失败")
	}
	keysJSON, err := json.Marshal(draft.Keys)
	if err != nil {
		return errors.New("编码条目清单失败")
	}
	_, err = r.handle.ExecContext(ctx,
		`INSERT INTO post_edit_drafts (post_id, title, description, author_name, download_url, process_method, tags_json, keys_json, cover_sort_order, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(post_id) DO UPDATE SET
			title = excluded.title, description = excluded.description, author_name = excluded.author_name,
			download_url = excluded.download_url, process_method = excluded.process_method,
			tags_json = excluded.tags_json, keys_json = excluded.keys_json, cover_sort_order = excluded.cover_sort_order,
			updated_at = CURRENT_TIMESTAMP`,
		draft.PostID, draft.Title, draft.Description, draft.AuthorName, draft.DownloadURL, draft.ProcessMethod,
		string(tagsJSON), string(keysJSON), draft.CoverSortOrder)
	if err != nil {
		return errors.New("保存待提交版本失败")
	}
	return nil
}

// GetEditDraft 读取待提交版本；不存在时 found=false。
func (r *Repository) GetEditDraft(ctx context.Context, postID int64) (EditDraft, bool, error) {
	var tagsJSON, keysJSON string
	draft := EditDraft{PostID: postID}
	err := r.handle.QueryRowContext(ctx,
		`SELECT title, description, author_name, download_url, process_method, tags_json, keys_json, cover_sort_order FROM post_edit_drafts WHERE post_id = ?`,
		postID).Scan(&draft.Title, &draft.Description, &draft.AuthorName, &draft.DownloadURL, &draft.ProcessMethod,
		&tagsJSON, &keysJSON, &draft.CoverSortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return EditDraft{}, false, nil
	}
	if err != nil {
		return EditDraft{}, false, errors.New("读取待提交版本失败")
	}
	_ = json.Unmarshal([]byte(tagsJSON), &draft.Tags)
	_ = json.Unmarshal([]byte(keysJSON), &draft.Keys)
	return draft, true, nil
}

// DeleteEditDraft 丢弃待提交版本（取消编辑或发布完成后）。
func (r *Repository) DeleteEditDraft(ctx context.Context, postID int64) error {
	if _, err := r.handle.ExecContext(ctx, `DELETE FROM post_edit_drafts WHERE post_id = ?`, postID); err != nil {
		return errors.New("删除待提交版本失败")
	}
	return nil
}

// StageEditDraft 在切换公开版本前，为待提交版本里「尚不存在」的条目预建 pending 行，
// 不改 public_version、不写成员行（移除触发器加上的版本 0 成员），使新增媒体可先补传完成。
// 返回递增后的 upload_round，供随后按 key 补传。
func (r *Repository) StageEditDraft(ctx context.Context, postID int64) (int, error) {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return 0, errors.New("开启暂存事务失败")
	}
	defer func() { _ = tx.Rollback() }()
	var keysJSON string
	err = tx.QueryRowContext(ctx, `SELECT keys_json FROM post_edit_drafts WHERE post_id = ?`, postID).Scan(&keysJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, errors.New("读取待提交版本失败")
	}
	var keys []string
	_ = json.Unmarshal([]byte(keysJSON), &keys)
	if len(keys) == 0 {
		return 0, errors.New("待提交版本没有媒体")
	}
	rows, err := tx.QueryContext(ctx, `SELECT item_key FROM post_images WHERE post_id = ?`, postID)
	if err != nil {
		return 0, errors.New("读取现有条目失败")
	}
	existing := make(map[string]bool)
	for rows.Next() {
		var key string
		if scanErr := rows.Scan(&key); scanErr != nil {
			rows.Close()
			return 0, errors.New("读取现有条目失败")
		}
		existing[key] = true
	}
	rows.Close()
	var maxSort int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), 0) FROM post_images WHERE post_id = ?`, postID).Scan(&maxSort); err != nil {
		return 0, errors.New("读取序号失败")
	}
	nextSort := maxSort
	for _, key := range keys {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" || existing[trimmed] {
			continue
		}
		code, codeErr := newShortCode()
		if codeErr != nil {
			return 0, codeErr
		}
		mediaVersion, versionErr := newMediaVersion()
		if versionErr != nil {
			return 0, versionErr
		}
		nextSort++
		inserted, execErr := tx.ExecContext(ctx,
			`INSERT INTO post_images (post_id, sort_order, item_key, short_code, mime_type, file_size, temp_file_path, status, media_version)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			postID, nextSort, trimmed, code, "image/jpeg", 0, "", ImageStatusPending, mediaVersion)
		if execErr != nil {
			return 0, errors.New("暂存新增条目失败")
		}
		imageID, idErr := inserted.LastInsertId()
		if idErr != nil {
			return 0, errors.New("暂存新增条目失败")
		}
		// 暂存行不得进入当前公开版本：移除触发器默认写入的版本 0 成员。
		if _, delErr := tx.ExecContext(ctx, `DELETE FROM post_version_images WHERE image_id = ? AND version = 0`, imageID); delErr != nil {
			return 0, errors.New("暂存新增条目失败")
		}
		existing[trimmed] = true
	}
	if _, err := tx.ExecContext(ctx, `UPDATE posts SET upload_round = upload_round + 1, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, postID); err != nil {
		return 0, errors.New("更新轮次失败")
	}
	var round int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(upload_round, 0) FROM posts WHERE id = ?`, postID).Scan(&round); err != nil {
		return 0, errors.New("读取轮次失败")
	}
	if err := tx.Commit(); err != nil {
		return 0, errors.New("提交暂存事务失败")
	}
	return round, nil
}

// ApplyEditDraft 把待提交版本应用为新公开版本：在同一事务里为「新版本」写成员行
// （未改动图复用原 image_id/短码、新图建 post_images 行、移除项不写新版本成员），
// 全部就绪后原子把 posts.public_version 切到新版本。旧版本成员行保留作回滚，不物理删。
// 公开查询按 public_version JOIN 成员表：切换前访客看旧版本，切换后看新版本。
func (r *Repository) ApplyEditDraft(ctx context.Context, postID int64) (ReorderResult, error) {
	var result ReorderResult
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return result, errors.New("开启版本切换事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	var title, description, author, downloadURL, processMethod, tagsJSON, keysJSON string
	var cover int
	err = tx.QueryRowContext(ctx,
		`SELECT title, description, author_name, download_url, process_method, tags_json, keys_json, cover_sort_order FROM post_edit_drafts WHERE post_id = ?`, postID).
		Scan(&title, &description, &author, &downloadURL, &processMethod, &tagsJSON, &keysJSON, &cover)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrNotFound
	}
	if err != nil {
		return result, errors.New("读取待提交版本失败")
	}
	var keys []string
	var tags []string
	_ = json.Unmarshal([]byte(keysJSON), &keys)
	_ = json.Unmarshal([]byte(tagsJSON), &tags)
	if len(keys) == 0 {
		return result, errors.New("待提交版本没有媒体")
	}
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" || seen[trimmed] {
			return result, errors.New("条目身份不能为空或重复")
		}
		seen[trimmed] = true
	}

	// 切换公开版本前确认每个条目都已存图（新增项须先暂存并补传完成，D 仍 pending 时拒绝切换）。
	for _, key := range keys {
		var rowStatus string
		scanErr := tx.QueryRowContext(ctx,
			`SELECT COALESCE(status, '') FROM post_images WHERE post_id = ? AND item_key = ?`, postID, strings.TrimSpace(key)).Scan(&rowStatus)
		if errors.Is(scanErr, sql.ErrNoRows) || (scanErr == nil && rowStatus != ImageStatusStored) {
			return result, errors.New("新增媒体尚未存图，无法切换公开版本")
		}
		if scanErr != nil && !errors.Is(scanErr, sql.ErrNoRows) {
			return result, errors.New("校验条目状态失败")
		}
	}

	var publicVersion, draftVersion int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(public_version, 0), COALESCE(draft_version, 0) FROM posts WHERE id = ?`, postID).
		Scan(&publicVersion, &draftVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return result, ErrNotFound
		}
		return result, errors.New("读取版本信息失败")
	}
	newVersion := publicVersion
	if draftVersion > newVersion {
		newVersion = draftVersion
	}
	newVersion++

	rows, err := tx.QueryContext(ctx, `SELECT id, item_key FROM post_images WHERE post_id = ?`, postID)
	if err != nil {
		return result, errors.New("读取现有条目失败")
	}
	existing := make(map[string]int64)
	for rows.Next() {
		var id int64
		var key string
		if scanErr := rows.Scan(&id, &key); scanErr != nil {
			rows.Close()
			return result, errors.New("读取现有条目失败")
		}
		existing[key] = id
	}
	rows.Close()

	// 物理 sort_order 需在帖内唯一（有唯一索引）；新版本新图用 MAX+1 递增占位，
	// 对外展示顺序统一由成员表 post_version_images.sort_order 决定。
	var maxSort int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), 0) FROM post_images WHERE post_id = ?`, postID).Scan(&maxSort); err != nil {
		return result, errors.New("读取序号失败")
	}
	nextSort := maxSort

	for order, key := range keys {
		trimmed := strings.TrimSpace(key)
		if id, ok := existing[trimmed]; ok {
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO post_version_images (post_id, version, image_id, sort_order) VALUES (?, ?, ?, ?)`,
				postID, newVersion, id, order+1); err != nil {
				return result, errors.New("写入版本成员失败")
			}
			continue
		}
		code, codeErr := newShortCode()
		if codeErr != nil {
			return result, codeErr
		}
		mediaVersion, versionErr := newMediaVersion()
		if versionErr != nil {
			return result, versionErr
		}
		nextSort++
		inserted, execErr := tx.ExecContext(ctx,
			`INSERT INTO post_images (post_id, sort_order, item_key, short_code, mime_type, file_size, temp_file_path, status, media_version)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			postID, nextSort, trimmed, code, "image/jpeg", 0, "", "pending", mediaVersion)
		if execErr != nil {
			return result, fmt.Errorf("新增条目失败: %w", execErr)
		}
		imageID, idErr := inserted.LastInsertId()
		if idErr != nil {
			return result, errors.New("新增条目失败")
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM post_version_images WHERE image_id = ? AND version = 0`, imageID); err != nil {
			return result, errors.New("写入版本成员失败")
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO post_version_images (post_id, version, image_id, sort_order) VALUES (?, ?, ?, ?)`,
			postID, newVersion, imageID, order+1); err != nil {
			return result, errors.New("写入版本成员失败")
		}
	}

	coverOrder := 0
	if cover >= 1 && cover <= len(keys) {
		coverOrder = cover
	}
	// 快照上一版元信息与版本：供「恢复上一版」切回旧版本时重编辑 Telegraph 页面。
	// image_count 也一并记下：追加/删图后恢复必须把公开版张数改回去，否则列表与进度分母会错。
	var prevTitle, prevDesc, prevAuthor, prevDownload, prevProcess, prevCoverThumb string
	var prevCover, prevVersion, prevCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT title, description, author_name, COALESCE(download_url, ''), COALESCE(process_method, ''),
		        COALESCE(cover_sort_order, 0), COALESCE(public_version, 0), COALESCE(image_count, 0), COALESCE(cover_thumb_path, '') FROM posts WHERE id = ?`, postID).
		Scan(&prevTitle, &prevDesc, &prevAuthor, &prevDownload, &prevProcess, &prevCover, &prevVersion, &prevCount, &prevCoverThumb); err != nil {
		return result, errors.New("读取上一版元信息失败")
	}
	prevTags := []string{}
	tagRows, tagErr := tx.QueryContext(ctx,
		`SELECT t.name FROM post_tags pt JOIN tags t ON t.id = pt.tag_id WHERE pt.post_id = ? ORDER BY t.name`, postID)
	if tagErr != nil {
		return result, errors.New("读取上一版标签失败")
	}
	for tagRows.Next() {
		var name string
		if scanErr := tagRows.Scan(&name); scanErr != nil {
			tagRows.Close()
			return result, errors.New("读取上一版标签失败")
		}
		prevTags = append(prevTags, name)
	}
	tagRows.Close()
	prevMeta, _ := json.Marshal(map[string]any{
		"title": prevTitle, "description": prevDesc, "author_name": prevAuthor,
		"download_url": prevDownload, "process_method": prevProcess,
		"cover_sort_order": prevCover, "tags": prevTags, "image_count": prevCount,
		"cover_thumb_path": prevCoverThumb,
	})
	if _, err := tx.ExecContext(ctx,
		`UPDATE posts SET title = ?, description = ?, author_name = ?, download_url = ?, process_method = ?,
			image_count = ?, cover_sort_order = ?,
			public_version = ?, draft_version = ?, upload_round = upload_round + 1,
			publish_snapshot_meta = ?, publish_snapshot_version = ?,
			updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		title, description, author, downloadURL, processMethod, len(keys), coverOrder, newVersion, newVersion,
		string(prevMeta), prevVersion, postID); err != nil {
		return result, errors.New("切换公开版本失败")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM post_tags WHERE post_id = ?`, postID); err != nil {
		return result, errors.New("更新标签失败")
	}
	for _, tag := range tags {
		if _, err := tx.ExecContext(ctx, `INSERT INTO tags (name) VALUES (?) ON CONFLICT(name) DO NOTHING`, tag); err != nil {
			return result, errors.New("更新标签失败")
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO post_tags (post_id, tag_id) SELECT ?, id FROM tags WHERE name = ?`, postID, tag); err != nil {
			return result, errors.New("更新标签失败")
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE id NOT IN (SELECT DISTINCT tag_id FROM post_tags)`); err != nil {
		return result, errors.New("清理标签失败")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM post_edit_drafts WHERE post_id = ?`, postID); err != nil {
		return result, errors.New("清除待提交版本失败")
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(upload_round, 0) FROM posts WHERE id = ?`, postID).Scan(&result.UploadRound); err != nil {
		return result, errors.New("读取轮次失败")
	}
	if err := tx.Commit(); err != nil {
		return result, errors.New("提交版本切换事务失败")
	}
	result.ImageCount = len(keys)
	return result, nil
}

// UpdateDraftMeta 在草稿（上传中）阶段写回元信息/画质/封面序号与标签，供「预建草稿后补全再提交」。
// 下载链接与处理方式缺省保留原值；接口层显式提交时使用 UpdateDraftMetaFields。
func (r *Repository) UpdateDraftMeta(ctx context.Context, postID int64, title, description, author, uploadMode string, tags []string, coverSortOrder int) error {
	return r.updateDraftMeta(ctx, postID, title, description, author, nil, nil, uploadMode, tags, coverSortOrder)
}

// UpdateDraftMetaFields 与 UpdateDraftMeta 相同，但同时写入下载链接与处理方式。
func (r *Repository) UpdateDraftMetaFields(ctx context.Context, postID int64, title, description, author, uploadMode, downloadURL, processMethod string, tags []string, coverSortOrder int) error {
	return r.updateDraftMeta(ctx, postID, title, description, author, &downloadURL, &processMethod, uploadMode, tags, coverSortOrder)
}

func (r *Repository) updateDraftMeta(ctx context.Context, postID int64, title, description, author string, downloadURL, processMethod *string, uploadMode string, tags []string, coverSortOrder int) error {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("开启草稿更新事务失败")
	}
	defer func() { _ = tx.Rollback() }()
	var status, control string
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(status,''), COALESCE(control_state, 'running') FROM posts WHERE id = ?`, postID).
		Scan(&status, &control); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return errors.New("读取帖子状态失败")
	}
	// 上传中可以直接改；已排队且已暂停（Worker 已交还或尚未领取）同样允许改，
	// 保存后仍保持暂停，用户在任务页恢复时只补缺项。
	if status != StatusUploading && !(status == StatusQueued && control == ControlPaused) {
		return ErrNotUploading
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE posts SET title = ?, description = ?, author_name = ?,
			download_url = COALESCE(?, download_url), process_method = COALESCE(?, process_method),
			upload_mode = ?, cover_sort_order = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		title, description, author, downloadURL, processMethod, uploadMode, coverSortOrder, postID); err != nil {
		return errors.New("更新草稿元信息失败")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM post_tags WHERE post_id = ?`, postID); err != nil {
		return errors.New("更新标签失败")
	}
	if err := attachTags(ctx, tx, postID, tags); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return errors.New("提交草稿更新失败")
	}
	return nil
}

// SetCompressedCount 记录浏览器已压缩的项数，供任务页在关页后显示真实压缩进度。
// 只在仍处于上传中的任务上写入；调用方负责校验取值范围与任务状态。
func (r *Repository) SetCompressedCount(ctx context.Context, postID int64, count int) error {
	_, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET compressed_count = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = ?`,
		count, postID, StatusUploading)
	return err
}

// SetPublishIntent 在帖子仍处于上传中时写入发布意图，供提交入队时决定是否自动发布。
// 草稿在详情页选择发布方式后、真正提交前调用；其它状态不覆盖，返回影响行数为 0 不视为错误。
func (r *Repository) SetPublishIntent(ctx context.Context, postID int64, intent string) error {
	_, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET publish_intent = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = ?`,
		intent, postID, StatusUploading)
	return err
}

// Create 保存帖子元数据，返回新记录编号。
func (r *Repository) Create(ctx context.Context, post Post) (int64, error) {
	if post.UploadMode == "" {
		post.UploadMode = "photo"
	}
	if post.Status == "" {
		post.Status = StatusUploading
	}
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return 0, errors.New("保存帖子失败")
	}
	defer func() { _ = tx.Rollback() }()

	// 发布意图与链接口径一次写入：建任务成功后不会再出现「有意图、无冻结口径」的中间态。
	result, err := tx.ExecContext(ctx,
		`INSERT INTO posts (title, description, author_name, download_url, process_method, cover_thumb_path, image_count, upload_mode, status,
		                    compressed_count, publish_intent, publish_path_mode, publish_slug)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		post.Title, post.Description, post.AuthorName, post.DownloadURL, post.ProcessMethod,
		post.CoverThumbPath, post.ImageCount, post.UploadMode, post.Status,
		post.CompressedCount, post.PublishIntent, post.PublishPathMode, post.PublishSlug,
	)
	if err != nil {
		return 0, errors.New("保存帖子失败")
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, errors.New("保存帖子失败")
	}
	if err := attachTags(ctx, tx, id, post.Tags); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, errors.New("保存帖子失败")
	}
	return id, nil
}

// CreateWithImages 与 Create 相同，但在同一事务内按有序 keys 预建 pending 条目行，
// 保证「建帖 + 条目清单」原子生效：要么都成功，要么都不写。
func (r *Repository) CreateWithImages(ctx context.Context, post Post, keys []string) (int64, error) {
	if post.UploadMode == "" {
		post.UploadMode = "photo"
	}
	if post.Status == "" {
		post.Status = StatusUploading
	}
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return 0, errors.New("保存帖子失败")
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx,
		`INSERT INTO posts (title, description, author_name, download_url, process_method, cover_thumb_path, image_count, upload_mode, status,
		                    compressed_count, publish_intent, publish_path_mode, publish_slug)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		post.Title, post.Description, post.AuthorName, post.DownloadURL, post.ProcessMethod,
		post.CoverThumbPath, post.ImageCount, post.UploadMode, post.Status,
		post.CompressedCount, post.PublishIntent, post.PublishPathMode, post.PublishSlug,
	)
	if err != nil {
		return 0, errors.New("保存帖子失败")
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, errors.New("保存帖子失败")
	}
	if err := attachTags(ctx, tx, id, post.Tags); err != nil {
		return 0, err
	}
	for index, key := range keys {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" {
			return 0, errors.New("条目身份不能为空")
		}
		code, codeErr := newShortCode()
		if codeErr != nil {
			return 0, codeErr
		}
		version, versionErr := newMediaVersion()
		if versionErr != nil {
			return 0, versionErr
		}
		if _, execErr := tx.ExecContext(ctx,
			`INSERT INTO post_images (post_id, sort_order, item_key, short_code, mime_type, file_size, temp_file_path, status, media_version)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, index+1, trimmed, code, "image/jpeg", 0, "", "pending", version,
		); execErr != nil {
			return 0, errors.New("预建条目失败")
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, errors.New("保存帖子失败")
	}
	return id, nil
}

// attachTags 写入标签关联，标签名重复时复用已有记录。
func attachTags(ctx context.Context, tx *sql.Tx, postID int64, tags []string) error {
	for _, tag := range tags {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tags (name) VALUES (?) ON CONFLICT(name) DO NOTHING`, tag); err != nil {
			return errors.New("保存标签失败")
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO post_tags (post_id, tag_id) SELECT ?, id FROM tags WHERE name = ?`,
			postID, tag); err != nil {
			return errors.New("保存标签失败")
		}
	}
	return nil
}

// ListTags 按名称顺序返回帖子的标签。
func (r *Repository) ListTags(ctx context.Context, postID int64) ([]string, error) {
	rows, err := r.handle.QueryContext(ctx,
		`SELECT t.name FROM post_tags pt JOIN tags t ON t.id = pt.tag_id
		 WHERE pt.post_id = ? ORDER BY t.name`, postID)
	if err != nil {
		return nil, errors.New("读取标签失败")
	}
	defer func() { _ = rows.Close() }()

	tags := make([]string, 0, 4)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, errors.New("读取标签失败")
		}
		tags = append(tags, name)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("读取标签失败")
	}
	return tags, nil
}

// SetDisabled 把单帖熔断状态写成目标值，返回写入后的禁用与公开标记。
// 显式目标值让重复提交保持同一结果：首次撤回成功但响应丢失时，重试不会把图片重新公开。
// 只改 is_disabled 与变化时的 updated_at，不动 is_public，恢复后沿用原有公开授权。
func (r *Repository) SetDisabled(ctx context.Context, postID int64, disabled bool) (bool, bool, error) {
	target := 0
	if disabled {
		target = 1
	}
	var gotDisabled, public int
	err := r.handle.QueryRowContext(ctx,
		`UPDATE posts SET is_disabled = ?,
		        updated_at = CASE WHEN is_disabled = ? THEN updated_at ELSE CURRENT_TIMESTAMP END
		 WHERE id = ? AND pending_delete = 0 RETURNING is_disabled, is_public`,
		target, target, postID).Scan(&gotDisabled, &public)
	if errors.Is(err, sql.ErrNoRows) {
		return false, false, r.missingOrPending(ctx, postID)
	}
	if err != nil {
		return false, false, errors.New("更新熔断状态失败")
	}
	return gotDisabled == 1, public == 1, nil
}

// ErrPendingDelete 表示帖子正处于删除流程中。
var ErrPendingDelete = errors.New("帖子正在删除")

// missingOrPending 在条件更新未命中时区分「不存在」与「正在删除」。
func (r *Repository) missingOrPending(ctx context.Context, postID int64) error {
	var pending int
	err := r.handle.QueryRowContext(ctx, `SELECT pending_delete FROM posts WHERE id = ?`, postID).Scan(&pending)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return errors.New("读取帖子状态失败")
	}
	if pending == 1 {
		return ErrPendingDelete
	}
	return ErrNotFound
}

// missingOrBusy 区分「不存在」「正在删除」与「发布状态已变化」。
func (r *Repository) missingOrBusy(ctx context.Context, postID int64) error {
	var pending int
	err := r.handle.QueryRowContext(ctx, `SELECT pending_delete FROM posts WHERE id = ?`, postID).Scan(&pending)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return errors.New("读取帖子状态失败")
	}
	if pending == 1 {
		return ErrPendingDelete
	}
	return ErrPublishBusy
}

// MarkPendingDelete 在短事务里标记待删除并立即停用短码，返回待清空的远端页面路径。
// 已经处于待删除状态时直接复用现有标记，供失败后重试。
func (r *Repository) MarkPendingDelete(ctx context.Context, postID int64) ([]string, error) {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return nil, errors.New("标记删除失败")
	}
	defer func() { _ = tx.Rollback() }()

	var (
		status       string
		publishState string
		urls         string
		pending      int
	)
	err = tx.QueryRowContext(ctx,
		`SELECT status, publish_state, telegraph_paths, pending_delete FROM posts WHERE id = ?`, postID).
		Scan(&status, &publishState, &urls, &pending)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, errors.New("标记删除失败")
	}

	if pending == 0 {
		switch status {
		case StatusUploading, StatusQueued, StatusPublishing:
			return nil, ErrTaskRunning
		}
		switch publishState {
		case PublishPending, PublishPublishing:
			return nil, ErrTaskRunning
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE posts SET pending_delete = 1, is_disabled = 1, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
			postID); err != nil {
			return nil, errors.New("标记删除失败")
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("标记删除失败")
	}
	return parseStringList(urls), nil
}

// PendingDelete 报告帖子是否处于删除流程中。
func (r *Repository) PendingDelete(ctx context.Context, postID int64) (bool, error) {
	var pending int
	err := r.handle.QueryRowContext(ctx, `SELECT pending_delete FROM posts WHERE id = ?`, postID).Scan(&pending)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, errors.New("读取删除状态失败")
	}
	return pending == 1, nil
}

// Delete 删除帖子及其图片、标签关联。上传或发布进行中时拒绝删除。
func (r *Repository) Delete(ctx context.Context, postID int64) error {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("删除帖子失败")
	}
	defer func() { _ = tx.Rollback() }()

	var status, publishState string
	err = tx.QueryRowContext(ctx, `SELECT status, publish_state FROM posts WHERE id = ?`, postID).
		Scan(&status, &publishState)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return errors.New("删除帖子失败")
	}
	switch status {
	case StatusUploading, StatusQueued, StatusPublishing:
		return ErrTaskRunning
	}
	// 存图完成但 Telegraph 待发布或发布中时同样拒绝，避免发布队列拿着已删记录。
	switch publishState {
	case PublishPending, PublishPublishing:
		return ErrTaskRunning
	}

	// 图片与标签关联显式删除，不依赖外键级联的具体实现。
	if _, err := tx.ExecContext(ctx, `DELETE FROM post_images WHERE post_id = ?`, postID); err != nil {
		return errors.New("删除帖子失败")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM post_tags WHERE post_id = ?`, postID); err != nil {
		return errors.New("删除帖子失败")
	}
	if err := removeOrphanTags(ctx, tx); err != nil {
		return errors.New("删除帖子失败")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM posts WHERE id = ?`, postID); err != nil {
		return errors.New("删除帖子失败")
	}
	if err := tx.Commit(); err != nil {
		return errors.New("删除帖子失败")
	}
	return nil
}

// CountStoredImages 统计已存入图床的图片数量，用于判断换 Bot 是否会破坏已有图片。
func (r *Repository) CountStoredImages(ctx context.Context) (int64, error) {
	var count int64
	err := r.handle.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM post_images WHERE status = ? AND remote_file_id <> ''`,
		ImageStatusStored).Scan(&count)
	if err != nil {
		return 0, errors.New("统计已存图片失败")
	}
	return count, nil
}

// SampleStoredFileIDs 返回若干已存图片的远端文件标识，用于确认旧库图片是否属于同一个 Bot。
// 远端文件被删除时这些标识可能失效，因此取多条并允许调用方逐条尝试。
func (r *Repository) SampleStoredFileIDs(ctx context.Context, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 1
	}
	rows, err := r.handle.QueryContext(ctx,
		`SELECT remote_file_id FROM post_images
		 WHERE status = ? AND remote_file_id <> ''
		 ORDER BY id DESC LIMIT ?`,
		ImageStatusStored, limit)
	if err != nil {
		return nil, errors.New("读取已存图片失败")
	}
	defer func() { _ = rows.Close() }()

	fileIDs := make([]string, 0, limit)
	for rows.Next() {
		var fileID string
		if err := rows.Scan(&fileID); err != nil {
			return nil, errors.New("读取已存图片失败")
		}
		fileIDs = append(fileIDs, fileID)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("读取已存图片失败")
	}
	return fileIDs, nil
}

// Get 读取帖子元数据。
func (r *Repository) Get(ctx context.Context, id int64) (*Post, error) {
	post := &Post{ID: id}
	var compressed sql.NullInt64
	err := r.handle.QueryRowContext(ctx,
		`SELECT title, description, author_name, COALESCE(download_url, ''), COALESCE(process_method, ''),
		        cover_thumb_path, image_count, upload_mode, status,
		        COALESCE(control_state, 'running'), COALESCE(upload_round, 0), compressed_count,
		        COALESCE(publish_intent, ''), COALESCE(error_message, ''), COALESCE(publish_error, '')
		 FROM posts WHERE id = ?`, id,
	).Scan(&post.Title, &post.Description, &post.AuthorName, &post.DownloadURL, &post.ProcessMethod,
		&post.CoverThumbPath, &post.ImageCount, &post.UploadMode, &post.Status, &post.ControlState, &post.UploadRound, &compressed,
		&post.PublishIntent, &post.ErrorMessage, &post.PublishError)
	if compressed.Valid {
		count := int(compressed.Int64)
		post.CompressedCount = &count
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, errors.New("读取帖子失败")
	}
	return post, nil
}

// PublicImage 按短码查询公开图片：帖子被显式标记为公开且未禁用，图片已存图并有远端标识。
// 公开标记默认关闭，旧版本已存图的任务不会自动对外，必须经管理员确认后开启。
// 任一条件不满足都返回 ErrNotFound，让网关在请求上游前就返回 404。
func (r *Repository) PublicImage(ctx context.Context, shortCode string) (*PublicImage, error) {
	if shortCode == "" {
		return nil, ErrNotFound
	}
	image := &PublicImage{}
	err := r.handle.QueryRowContext(ctx,
		`SELECT i.id, i.post_id, i.remote_file_id, i.mime_type, p.upload_mode,
		        i.source_bot_id, i.source_chat_id, i.remote_message_id
		 FROM post_images i
		 JOIN posts p ON p.id = i.post_id
		 JOIN post_version_images m ON m.post_id = i.post_id AND m.image_id = i.id AND m.version = p.public_version
		 WHERE i.short_code = ? AND i.status = ? AND i.remote_file_id <> ''
		   AND p.is_public = 1 AND p.is_disabled = 0 AND p.pending_delete = 0`,
		shortCode, ImageStatusStored,
	).Scan(&image.ImageID, &image.PostID, &image.RemoteFileID, &image.MIMEType, &image.UploadMode,
		&image.SourceBotID, &image.SourceChatID, &image.SourceMessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, errors.New("读取图片记录失败")
	}
	return image, nil
}

// PublicImageByOrder 按帖子与序号读出读图网关需要的来源信息，供管理员读源复用逐图选源。
// 不做公开条件过滤：管理员在未公开或已撤回的帖子上也要能读到自己的媒体。
func (r *Repository) PublicImageByOrder(ctx context.Context, postID int64, sortOrder int) (*PublicImage, error) {
	image := &PublicImage{}
	err := r.handle.QueryRowContext(ctx,
		`SELECT i.id, i.post_id, i.remote_file_id, i.mime_type, p.upload_mode,
		        i.source_bot_id, i.source_chat_id, i.remote_message_id
		 FROM post_images i JOIN posts p ON p.id = i.post_id
		 WHERE i.post_id = ? AND i.sort_order = ? AND i.status = ? AND i.remote_file_id <> ''`,
		postID, sortOrder, ImageStatusStored,
	).Scan(&image.ImageID, &image.PostID, &image.RemoteFileID, &image.MIMEType, &image.UploadMode,
		&image.SourceBotID, &image.SourceChatID, &image.SourceMessageID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, errors.New("读取图片记录失败")
	}
	return image, nil
}

// RequestPublish 由管理员确认发布：标记公开并把发布任务置为待处理。
// 只有图片全部存图的帖子才能发布，旧版存图任务必须显式调用。
func (r *Repository) RequestPublish(ctx context.Context, postID int64) error {
	return r.RequestPublishWithPath(ctx, postID, "", "")
}

// RequestPublishWithPath 在首次进入发布队列的同一条语句里冻结链接生成方式与短码。
// 已有冻结值（重试或历史任务）保持不变；mode 为空表示沿用按标题生成。
func (r *Repository) RequestPublishWithPath(ctx context.Context, postID int64, mode, slug string) error {
	if mode == "" {
		mode = "title"
	}
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET is_public = 1, publish_state = ?, publish_error = '',
		        publish_path_mode = CASE WHEN COALESCE(publish_path_mode, '') = '' THEN ? ELSE publish_path_mode END,
		        publish_slug = CASE WHEN COALESCE(publish_slug, '') = '' THEN ? ELSE publish_slug END,
		        updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND pending_delete = 0 AND status = ? AND publish_state IN (?, ?)
		   AND COALESCE(control_state, 'running') = ?`,
		PublishPending, mode, slug, postID, StatusCompleted, PublishIdle, PublishFailed, ControlRunning)
	if err != nil {
		return errors.New("更新发布状态失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return r.missingOrPending(ctx, postID)
	}
	return nil
}

// FinishSync 收尾同步任务：标记完成与按提交时的发布意图入队放在同一条事务里，
// 中途重启不会停在「已同步、未发布」的中间态。
// publishReady 由调用方按与手动发布相同的条件判定：不满足时只保留已存图结果，
// 公开标记与短码链接保持关闭，并把原因写进发布错误供设置页修正后手动发布。
func (r *Repository) FinishSync(ctx context.Context, postID int64, publishReady bool, notReadyNote string) (bool, error) {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return false, errors.New("更新帖子状态失败")
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx,
		`UPDATE posts SET status = ?, error_message = '', updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND COALESCE(control_state, 'running') = ?`,
		StatusCompleted, postID, ControlRunning)
	if err != nil {
		return false, errors.New("更新帖子状态失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return false, ErrControlInvalid
	}

	intent, err := r.publishIntentTx(ctx, tx, postID)
	if err != nil {
		return false, err
	}
	enqueued := false
	if intent == PublishIntentAuto {
		if publishReady {
			result, err := tx.ExecContext(ctx,
				`UPDATE posts SET is_public = 1, publish_state = ?, publish_error = '', updated_at = CURRENT_TIMESTAMP
				 WHERE id = ? AND status = ? AND publish_state = ?
				   AND COALESCE(control_state, 'running') = ? AND pending_delete = 0`,
				PublishPending, postID, StatusCompleted, PublishIdle, ControlRunning)
			if err != nil {
				return false, errors.New("自动入发布队列失败")
			}
			affected, _ := result.RowsAffected()
			enqueued = affected > 0
		} else if notReadyNote != "" {
			if _, err := tx.ExecContext(ctx,
				`UPDATE posts SET publish_error = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
				notReadyNote, postID); err != nil {
				return false, errors.New("记录发布条件失败")
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return false, errors.New("更新帖子状态失败")
	}
	return enqueued, nil
}

// publishIntentTx 读取提交时冻结的发布意图，缺失时按仅存图处理。
func (r *Repository) publishIntentTx(ctx context.Context, tx *sql.Tx, postID int64) (string, error) {
	var intent string
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(publish_intent, '') FROM posts WHERE id = ?`, postID).Scan(&intent); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", errors.New("读取发布意图失败")
	}
	return intent, nil
}

// RecoverAutoPublish 在启动时补做自动发布入队：只处理提交时选了自动发布、
// 已同步完成、仍待发布且未被暂停或停止的任务。条件不满足时保持未公开，
// 等配置补齐后由管理员手动发布，不会自行对外。
func (r *Repository) RecoverAutoPublish(ctx context.Context, publishReady bool, notReadyNote string) (int64, error) {
	if !publishReady {
		_, err := r.handle.ExecContext(ctx,
			`UPDATE posts SET publish_error = ?, updated_at = CURRENT_TIMESTAMP
			 WHERE COALESCE(publish_intent, '') = ? AND status = ? AND publish_state = ?
			   AND COALESCE(control_state, 'running') = ? AND is_public = 0 AND pending_delete = 0
			   AND ? <> '' AND COALESCE(publish_error, '') <> ?`,
			notReadyNote, PublishIntentAuto, StatusCompleted, PublishIdle, ControlRunning, notReadyNote, notReadyNote)
		if err != nil {
			return 0, errors.New("记录发布条件失败")
		}
		return 0, nil
	}
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET is_public = 1, publish_state = ?, publish_error = '', updated_at = CURRENT_TIMESTAMP
		 WHERE COALESCE(publish_intent, '') = ? AND status = ? AND publish_state = ?
		   AND COALESCE(control_state, 'running') = ? AND pending_delete = 0`,
		PublishPending, PublishIntentAuto, StatusCompleted, PublishIdle, ControlRunning)
	if err != nil {
		return 0, errors.New("自动入发布队列失败")
	}
	affected, _ := result.RowsAffected()
	return affected, nil
}

// ReleasePublish 原子交还发布领取：暂停与"暂停后立刻恢复"都回到待发布，
// 停止则记为失败；只处理仍处于 publishing 的记录，已完成结果不会被覆盖。
func (r *Repository) ReleasePublish(ctx context.Context, postID int64) error {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET publish_state = CASE WHEN COALESCE(control_state, 'running') = ? THEN ? ELSE ? END,
		        publish_error = CASE WHEN COALESCE(control_state, 'running') = ? THEN '' ELSE ? END,
		        updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND publish_state = ? AND pending_delete = 0`,
		ControlStopped, PublishFailed, PublishPending,
		ControlStopped, "任务已停止",
		postID, PublishPublishing)
	if err != nil {
		return errors.New("交还发布任务失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil
	}
	return nil
}

// ClaimPublishable 领取一条待发布任务，串行发布由调用方保证。
func (r *Repository) ClaimPublishable(ctx context.Context) (int64, bool, error) {
	var id int64
	err := r.handle.QueryRowContext(ctx,
		`UPDATE posts SET publish_state = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = (SELECT id FROM posts
		              WHERE publish_state = ? AND COALESCE(control_state, 'running') = ?
		              ORDER BY updated_at LIMIT 1)
		   AND publish_state = ?
		 RETURNING id`,
		PublishPublishing, PublishPending, ControlRunning, PublishPending).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, errors.New("领取发布任务失败")
	}
	return id, true, nil
}

// RecoverPublish 把中断的发布任务放回待处理，进程启动时调用。
func (r *Repository) RecoverPublish(ctx context.Context) (int64, error) {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET publish_state = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE publish_state = ? AND COALESCE(control_state, 'running') <> ?`,
		PublishPending, PublishPublishing, ControlStopped)
	if err != nil {
		return 0, errors.New("恢复发布任务失败")
	}
	affected, _ := result.RowsAffected()
	return affected, nil
}

// MarkPublishFailed 记录发布失败，保留已创建的页面路径供重试复用。
func (r *Repository) MarkPublishFailed(ctx context.Context, postID int64, message string) error {
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET publish_state = ?, publish_error = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND publish_state = ? AND COALESCE(control_state, 'running') <> ?`,
		PublishFailed, message, postID, PublishPublishing, ControlStopped); err != nil {
		return errors.New("更新发布状态失败")
	}
	return nil
}

// PublishStatus 返回发布状态、公开标记与对外链接。
func (r *Repository) PublishStatus(ctx context.Context, postID int64) (string, []string, bool, error) {
	var (
		state  string
		urls   string
		public int
	)
	err := r.handle.QueryRowContext(ctx,
		`SELECT publish_state, telegraph_urls, is_public FROM posts WHERE id = ?`, postID,
	).Scan(&state, &urls, &public)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil, false, ErrNotFound
	}
	if err != nil {
		return "", nil, false, errors.New("读取发布状态失败")
	}
	parsed := []string{}
	if urls != "" {
		if err := json.Unmarshal([]byte(urls), &parsed); err != nil {
			parsed = []string{}
		}
	}
	return state, parsed, public == 1, nil
}

// MaintenanceActive 判断帖子是否处于发布修改维护窗口（公开媒体应短暂 503）。
func (r *Repository) MaintenanceActive(ctx context.Context, postID int64) (bool, error) {
	var flag int
	err := r.handle.QueryRowContext(ctx, `SELECT COALESCE(maintenance, 0) FROM posts WHERE id = ?`, postID).Scan(&flag)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, errors.New("读取维护状态失败")
	}
	return flag == 1, nil
}

// BeginRepublish 进入发布修改维护窗口：短暂锁定公开媒体，并快照上一版路径/地址用于失败恢复。
// 重复进入时保留第一次快照，避免把已修改的一半当成「上一版」。
func (r *Repository) BeginRepublish(ctx context.Context, postID int64, prevPaths, prevUrls []string) error {
	pathsJSON, err := json.Marshal(prevPaths)
	if err != nil {
		return errors.New("编码快照路径失败")
	}
	urlsJSON, err := json.Marshal(prevUrls)
	if err != nil {
		return errors.New("编码快照地址失败")
	}
	_, err = r.handle.ExecContext(ctx,
		`UPDATE posts SET maintenance = 1,
			publish_snapshot_paths = CASE WHEN COALESCE(publish_snapshot_paths, '') = '' THEN ? ELSE publish_snapshot_paths END,
			publish_snapshot_urls = CASE WHEN COALESCE(publish_snapshot_urls, '') = '' THEN ? ELSE publish_snapshot_urls END,
			updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		string(pathsJSON), string(urlsJSON), postID)
	if err != nil {
		return errors.New("进入维护窗口失败")
	}
	return nil
}

// FinishRepublish 结束维护窗口：成功时清空快照与锁，失败时仅解锁（保留快照供恢复）。
func (r *Repository) FinishRepublish(ctx context.Context, postID int64, success bool) error {
	if success {
		_, err := r.handle.ExecContext(ctx,
			`UPDATE posts SET maintenance = 0, publish_snapshot_paths = '', publish_snapshot_urls = '', publish_error = '', updated_at = CURRENT_TIMESTAMP WHERE id = ?`, postID)
		if err != nil {
			return errors.New("结束维护窗口失败")
		}
		return nil
	}
	if _, err := r.handle.ExecContext(ctx, `UPDATE posts SET maintenance = 0, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, postID); err != nil {
		return errors.New("结束维护窗口失败")
	}
	return nil
}

// MarkRepublishFailed 记录「发布修改失败」：publish_state 保持 published（公开页仍是上一版），
// 只写 publish_error 供页面展示「继续更新 / 恢复上一版」。没有可用快照时不写，避免给出无法执行的恢复入口。
func (r *Repository) MarkRepublishFailed(ctx context.Context, postID int64, message string) error {
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET publish_error = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND COALESCE(publish_snapshot_paths, '') <> ''`,
		message, postID); err != nil {
		return errors.New("记录发布修改失败状态失败")
	}
	return nil
}

// PublishSnapshotCoverPath 读取上一版快照里记录的封面缩略图路径；没有快照或字段时为空。
func (r *Repository) PublishSnapshotCoverPath(ctx context.Context, postID int64) (string, error) {
	var metaJSON string
	if err := r.handle.QueryRowContext(ctx,
		`SELECT COALESCE(publish_snapshot_meta, '') FROM posts WHERE id = ?`, postID).Scan(&metaJSON); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", errors.New("读取发布快照失败")
	}
	if metaJSON == "" {
		return "", nil
	}
	var meta struct {
		CoverThumbPath string `json:"cover_thumb_path"`
	}
	if err := json.Unmarshal([]byte(metaJSON), &meta); err != nil {
		return "", nil
	}
	return meta.CoverThumbPath, nil
}

// RestorePublishSnapshot 用上一版快照恢复公开路径/地址，并结束维护窗口；无快照返回 found=false。
func (r *Repository) RestorePublishSnapshot(ctx context.Context, postID int64) (bool, error) {
	var pathsJSON, urlsJSON string
	err := r.handle.QueryRowContext(ctx,
		`SELECT COALESCE(publish_snapshot_paths, ''), COALESCE(publish_snapshot_urls, '') FROM posts WHERE id = ?`, postID).
		Scan(&pathsJSON, &urlsJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, errors.New("读取发布快照失败")
	}
	if pathsJSON == "" && urlsJSON == "" {
		return false, nil
	}
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET telegraph_paths = ?, telegraph_urls = ?, publish_snapshot_paths = '', publish_snapshot_urls = '', maintenance = 0, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		pathsJSON, urlsJSON, postID); err != nil {
		return false, errors.New("恢复发布快照失败")
	}
	return true, nil
}

// RestorePublishVersion 用上一版快照切回 public_version 并还原元信息/标签/路径/地址，
// 结束维护窗口。旧版本成员行天然仍在，媒体无需重建；返回 found=false 表示没有可恢复快照。
func (r *Repository) RestorePublishVersion(ctx context.Context, postID int64) (bool, error) {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return false, errors.New("开启恢复事务失败")
	}
	defer func() { _ = tx.Rollback() }()
	var metaJSON, snapPaths, snapUrls string
	var snapVer int
	err = tx.QueryRowContext(ctx,
		`SELECT COALESCE(publish_snapshot_meta, ''), COALESCE(publish_snapshot_version, 0),
		        COALESCE(publish_snapshot_paths, ''), COALESCE(publish_snapshot_urls, '')
		 FROM posts WHERE id = ?`, postID).Scan(&metaJSON, &snapVer, &snapPaths, &snapUrls)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	if err != nil {
		return false, errors.New("读取恢复快照失败")
	}
	if snapVer == 0 && metaJSON == "" {
		return false, nil
	}
	var meta struct {
		Title          string   `json:"title"`
		Description    string   `json:"description"`
		AuthorName     string   `json:"author_name"`
		DownloadURL    string   `json:"download_url"`
		ProcessMethod  string   `json:"process_method"`
		CoverSortOrder int      `json:"cover_sort_order"`
		Tags           []string `json:"tags"`
		ImageCount     int      `json:"image_count"`
		CoverThumbPath string   `json:"cover_thumb_path"`
	}
	_ = json.Unmarshal([]byte(metaJSON), &meta)
	if _, err := tx.ExecContext(ctx,
		`UPDATE posts SET public_version = ?, title = ?, description = ?, author_name = ?,
			download_url = ?, process_method = ?, cover_sort_order = ?,
			image_count = CASE WHEN ? > 0 THEN ? ELSE image_count END,
			cover_thumb_path = CASE WHEN ? <> '' THEN ? ELSE cover_thumb_path END,
			telegraph_paths = CASE WHEN ? <> '' THEN ? ELSE telegraph_paths END,
			telegraph_urls = CASE WHEN ? <> '' THEN ? ELSE telegraph_urls END,
			updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		snapVer, meta.Title, meta.Description, meta.AuthorName,
		meta.DownloadURL, meta.ProcessMethod, meta.CoverSortOrder,
		meta.ImageCount, meta.ImageCount,
		meta.CoverThumbPath, meta.CoverThumbPath,
		snapPaths, snapPaths, snapUrls, snapUrls, postID); err != nil {
		return false, errors.New("切回上一版失败")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM post_tags WHERE post_id = ?`, postID); err != nil {
		return false, errors.New("恢复标签失败")
	}
	for _, tag := range meta.Tags {
		if _, err := tx.ExecContext(ctx, `INSERT INTO tags (name) VALUES (?) ON CONFLICT(name) DO NOTHING`, tag); err != nil {
			return false, errors.New("恢复标签失败")
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO post_tags (post_id, tag_id) SELECT ?, id FROM tags WHERE name = ?`, postID, tag); err != nil {
			return false, errors.New("恢复标签失败")
		}
	}
	if err := tx.Commit(); err != nil {
		return false, errors.New("提交恢复事务失败")
	}
	return true, nil
}

// ClearRestoreSnapshot 在「恢复上一版」的远端页面全部成功后清空快照并结束维护窗口；
// 中途失败时保留快照，允许再次重试恢复，不会返回 404。
func (r *Repository) ClearRestoreSnapshot(ctx context.Context, postID int64) error {
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET publish_snapshot_meta = '', publish_snapshot_version = 0,
			publish_snapshot_paths = '', publish_snapshot_urls = '', publish_error = '', maintenance = 0,
			updated_at = CURRENT_TIMESTAMP WHERE id = ?`, postID); err != nil {
		return errors.New("结束恢复维护窗口失败")
	}
	return nil
}

// SavePublishURLs 覆写公开页面 URL 列表（发布修改后用于重置分享/撤回目标）。
func (r *Repository) SavePublishURLs(ctx context.Context, postID int64, urls []string) error {
	encoded, err := json.Marshal(urls)
	if err != nil {
		return errors.New("编码发布地址失败")
	}
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET telegraph_urls = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, string(encoded), postID); err != nil {
		return errors.New("保存发布地址失败")
	}
	return nil
}

// SavePublishPaths 增量保存已创建的页面路径，进程中断后重试可复用。
func (r *Repository) SavePublishPaths(ctx context.Context, postID int64, paths []string) error {
	encoded, err := json.Marshal(paths)
	if err != nil {
		return errors.New("保存页面路径失败")
	}
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET telegraph_paths = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		string(encoded), postID); err != nil {
		return errors.New("保存页面路径失败")
	}
	return nil
}

// MarkPublished 记录发布完成，写入全部路径与对外链接。
func (r *Repository) MarkPublished(ctx context.Context, postID int64, paths, urls []string) error {
	encodedPaths, err := json.Marshal(paths)
	if err != nil {
		return errors.New("保存发布结果失败")
	}
	encodedURLs, err := json.Marshal(urls)
	if err != nil {
		return errors.New("保存发布结果失败")
	}
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET publish_state = ?, publish_error = '', telegraph_paths = ?, telegraph_urls = ?,
		 is_public = 1, published_at = COALESCE(NULLIF(published_at, ''), CURRENT_TIMESTAMP),
		 updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND publish_state IN (?, ?, ?, ?) AND pending_delete = 0
		   AND COALESCE(control_state, 'running') = ?`,
		PublishPublished, string(encodedPaths), string(encodedURLs),
		postID, PublishIdle, PublishPending, PublishPublishing, PublishPublished, ControlRunning)
	if err != nil {
		return errors.New("保存发布结果失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrPublishStateChanged
	}
	return nil
}

// UpdateMetadata 更新标题、说明与作者名，不改动发布状态、发布时间与页面路径。
func (r *Repository) UpdateMetadata(ctx context.Context, postID int64, expectedState, title, description, authorName string) error {
	return r.UpdateMetadataAndTags(ctx, postID, expectedState, title, description, authorName, nil)
}

// UpdateMetadataAndTags 在同一个短事务里更新元数据与标签。
// tags 为空指针表示保留原标签，空切片表示清空；下载链接与处理方式保持原值。
// 远端写入由调用方先完成。
func (r *Repository) UpdateMetadataAndTags(ctx context.Context, postID int64, expectedState, title, description, authorName string, tags *[]string) error {
	return r.UpdateMetadataAndTagsFields(ctx, postID, expectedState, title, description, authorName, tags, nil, nil)
}

// UpdateMetadataAndTagsFields 更新元数据与标签，并把下载链接和处理方式一起写入。
// downloadURL 与 processMethod 为空指针表示保留原值；空串才是显式清空。
func (r *Repository) UpdateMetadataAndTagsFields(ctx context.Context, postID int64, expectedState, title, description, authorName string, tags *[]string, downloadURL, processMethod *string) error {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("开启更新事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	// 写入时按读取到的状态再校验一次：读取后整次发布已完成或已入队都会失败，
	// 避免远端与本地分别落到不同版本。失败帖还要求没有可复用的页面路径。
	result, err := tx.ExecContext(ctx,
		`UPDATE posts SET title = ?, description = ?, author_name = ?,
			download_url = COALESCE(?, download_url), process_method = COALESCE(?, process_method),
			updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND pending_delete = 0 AND publish_state = ?
		   AND (publish_state IN (?, ?)
		        OR (publish_state = ? AND telegraph_paths IN ('[]', '')))`,
		title, description, authorName, downloadURL, processMethod, postID, expectedState,
		PublishIdle, PublishPublished, PublishFailed)
	if err != nil {
		return errors.New("更新帖子失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		// 先释放事务占用的唯一连接，再读取具体的失败原因。
		_ = tx.Rollback()
		return r.missingOrBusy(ctx, postID)
	}

	if tags != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM post_tags WHERE post_id = ?`, postID); err != nil {
			return errors.New("更新标签失败")
		}
		if err := attachTags(ctx, tx, postID, *tags); err != nil {
			return err
		}
		if err := removeOrphanTags(ctx, tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := tx.Commit(); err != nil {
		return errors.New("提交更新事务失败")
	}
	return nil
}

// removeOrphanTags 删除不再关联任何帖子的标签，共享标签保留。
func removeOrphanTags(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx,
		`DELETE FROM tags WHERE id NOT IN (SELECT DISTINCT tag_id FROM post_tags)`)
	if err != nil {
		return errors.New("清理孤立标签失败")
	}
	return nil
}

// PublishInfo 读取发布所需的元数据、存图列表与已保存的页面路径。
func (r *Repository) PublishInfo(ctx context.Context, postID int64) (*PublishInfo, error) {
	info := &PublishInfo{PostID: postID}
	var pathsJSON string
	err := r.handle.QueryRowContext(ctx,
		`SELECT title, description, author_name, COALESCE(download_url, ''), COALESCE(process_method, ''),
		        publish_state, telegraph_paths, COALESCE(cover_sort_order, 0), publish_path_mode, publish_slug
		 FROM posts WHERE id = ?`, postID,
	).Scan(&info.Title, &info.Description, &info.AuthorName, &info.DownloadURL, &info.ProcessMethod,
		&info.State, &pathsJSON, &info.CoverSortOrder, &info.PathMode, &info.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, errors.New("读取发布信息失败")
	}
	if pathsJSON != "" {
		if err := json.Unmarshal([]byte(pathsJSON), &info.Paths); err != nil {
			info.Paths = nil
		}
	}
	rows, err := r.handle.QueryContext(ctx,
		`SELECT i.id, m.sort_order, i.item_key, i.short_code, i.mime_type, i.file_size, i.temp_file_path, i.status, i.error_message
		 FROM post_images i
		 JOIN posts p ON p.id = i.post_id
		 JOIN post_version_images m ON m.post_id = i.post_id AND m.image_id = i.id AND m.version = p.public_version
		 WHERE i.post_id = ? AND i.status = ? ORDER BY m.sort_order`,
		postID, ImageStatusStored)
	if err != nil {
		return nil, errors.New("读取图片列表失败")
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		image := Image{PostID: postID}
		if err := rows.Scan(&image.ID, &image.SortOrder, &image.ItemKey, &image.ShortCode, &image.MimeType,
			&image.FileSize, &image.TempFilePath, &image.Status, &image.ErrorMessage); err != nil {
			return nil, errors.New("读取图片列表失败")
		}
		info.Images = append(info.Images, image)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("读取图片列表失败")
	}
	return info, nil
}

// SetPublic 设置帖子是否对外公开，由发布流程在管理员确认后调用。
func (r *Repository) SetPublic(ctx context.Context, postID int64, public bool) error {
	value := 0
	if public {
		value = 1
	}
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET is_public = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, value, postID)
	if err != nil {
		return errors.New("更新公开标记失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// SetCoverSelection 更新封面来源序号与缩略图路径；缩略图为空时只改序号。
func (r *Repository) SetCoverSelection(ctx context.Context, id int64, sortOrder int, thumbPath string) error {
	var (
		result sql.Result
		err    error
	)
	if thumbPath == "" {
		result, err = r.handle.ExecContext(ctx,
			`UPDATE posts SET cover_sort_order = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
			sortOrder, id)
	} else {
		result, err = r.handle.ExecContext(ctx,
			`UPDATE posts SET cover_sort_order = ?, cover_thumb_path = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
			sortOrder, thumbPath, id)
	}
	if err != nil {
		return errors.New("更新封面失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrCoverConflict 表示封面提交时任务状态已变化，本次写入被拒绝。
var ErrCoverConflict = errors.New("任务状态已变化")

// SetCoverSelectionGuarded 在任务仍可编辑时更新封面序号与缩略图。
// 与发布领取、删除流程共用状态条件，避免远端与本地落到不同版本。
func (r *Repository) SetCoverSelectionGuarded(ctx context.Context, id int64, sortOrder int, thumbPath, expectedState string) error {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET cover_sort_order = ?, cover_thumb_path = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND pending_delete = 0 AND publish_state = ? AND status <> ?`,
		sortOrder, thumbPath, id, expectedState, StatusPublishing)
	if err != nil {
		return errors.New("更新封面失败")
	}
	if affected, _ := result.RowsAffected(); affected > 0 {
		return nil
	}
	var exists int
	if err := r.handle.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE id = ?`, id).Scan(&exists); err != nil {
		return errors.New("读取帖子失败")
	}
	if exists == 0 {
		return ErrNotFound
	}
	return ErrCoverConflict
}

// ImageByOrder 读取指定序号的图片记录，供管理员受控预览使用。
func (r *Repository) ImageByOrder(ctx context.Context, postID int64, sortOrder int) (*Image, error) {
	image := &Image{PostID: postID}
	var thumbAt sql.NullString
	err := r.handle.QueryRowContext(ctx,
		`SELECT id, sort_order, short_code, mime_type, file_size, temp_file_path, remote_file_id, status,
		        COALESCE(media_version, ''), COALESCE(thumb_path, ''), COALESCE(thumb_bytes, 0),
		        thumb_at
		 FROM post_images WHERE post_id = ? AND sort_order = ?`, postID, sortOrder).
		Scan(&image.ID, &image.SortOrder, &image.ShortCode, &image.MimeType, &image.FileSize,
			&image.TempFilePath, &image.RemoteFileID, &image.Status,
			&image.MediaVersion, &image.ThumbPath, &image.ThumbBytes, &thumbAt)
	if thumbAt.Valid {
		image.ThumbAt = thumbAt.String
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, errors.New("读取图片失败")
	}
	return image, nil
}

// CoverSort 读取封面来源序号，0 表示未选择封面。
func (r *Repository) CoverSort(ctx context.Context, postID int64) (int, error) {
	var sortOrder int
	err := r.handle.QueryRowContext(ctx,
		`SELECT COALESCE(cover_sort_order, 0) FROM posts WHERE id = ?`, postID).Scan(&sortOrder)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, errors.New("读取封面序号失败")
	}
	return sortOrder, nil
}

// SetCover 更新帖子封面路径。
func (r *Repository) SetCover(ctx context.Context, id int64, path string) error {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET cover_thumb_path = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, path, id)
	if err != nil {
		return errors.New("保存封面失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateStatus 更新帖子状态。
func (r *Repository) UpdateStatus(ctx context.Context, id int64, status string) error {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, status, id)
	if err != nil {
		return errors.New("更新帖子状态失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// AttachResult 汇总一次写图记录的结果：新内容版本、被替换的临时文件与缩略图。
type AttachResult struct {
	// MediaVersion 是这次上传新分配的内容版本，客户端生成缩略图时带上它。
	MediaVersion string
	// ShortCode 是这一项的短码，未生成时为本次新分配的取值。
	ShortCode string
	// PreviousTemp 是被替换掉的原媒体临时文件，调用方负责删除。
	PreviousTemp string
	// PreviousThumb 是被替换掉的缩略图路径，调用方负责删除。
	PreviousThumb string
}

// AttachImage 在短事务内复核帖子状态并写入唯一的 (post_id, sort_order) 记录。
// 返回被替换掉的旧文件与缩略图，由调用方负责删除。
func (r *Repository) AttachImage(ctx context.Context, image Image) (AttachResult, error) {
	return r.attachImage(ctx, image, -1)
}

// AttachImageWithRound 在写图记录前复核任务仍运行且上传轮次一致。
// 暂停后迅速恢复会递增轮次，暂停前发出的迟到请求因此被拒绝。
func (r *Repository) AttachImageWithRound(ctx context.Context, image Image, round int) (AttachResult, error) {
	return r.attachImage(ctx, image, round)
}

func (r *Repository) attachImage(ctx context.Context, image Image, round int) (AttachResult, error) {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return AttachResult{}, errors.New("开启图片事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	var status, control string
	var currentRound int
	err = tx.QueryRowContext(ctx,
		`SELECT status, COALESCE(control_state, 'running'), COALESCE(upload_round, 0)
		 FROM posts WHERE id = ?`, image.PostID).Scan(&status, &control, &currentRound)
	if errors.Is(err, sql.ErrNoRows) {
		return AttachResult{}, ErrNotFound
	}
	if err != nil {
		return AttachResult{}, errors.New("读取帖子状态失败")
	}
	// 已暂停且仍在排队的任务允许补传新增条目：Worker 不在运行，用户恢复后继续处理。
	pausedQueued := status == StatusQueued && control == ControlPaused
	if control != ControlRunning && !pausedQueued {
		return AttachResult{}, ErrControlInvalid
	}
	if round >= 0 && round != currentRound {
		return AttachResult{}, ErrControlInvalid
	}
	// 完成态的已发布图集允许把「暂存的新媒体 pending 行」补传（发布修改前的存齐阶段），
	// 但只能写 pending 行，不能覆盖已存图的公开媒体。
	if status != StatusUploading && status != StatusCompleted && !pausedQueued {
		return AttachResult{}, ErrNotUploading
	}

	var previous, previousThumb, rowStatus string
	// useKey 决定按稳定条目身份还是按序号寻址。老帖没有 item_key 占位行时回落到序号，
	// 保证旧任务仍能续传；只有声明过的 key 才按 key 精确更新。
	// 新式 keyed 行数量（排除 legacy-<id> 旧任务）：新式任务必须按 key 精确寻址，旧任务允许按序号续传。
	var modernKeyed int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM post_images WHERE post_id = ? AND COALESCE(item_key, '') <> '' AND item_key NOT LIKE 'legacy-%'`,
		image.PostID).Scan(&modernKeyed); err != nil {
		return AttachResult{}, errors.New("读取图片记录失败")
	}
	useKey := image.ItemKey != ""
	if useKey {
		err = tx.QueryRowContext(ctx,
			`SELECT temp_file_path, COALESCE(thumb_path, ''), COALESCE(status, '') FROM post_images WHERE post_id = ? AND item_key = ?`,
			image.PostID, image.ItemKey).Scan(&previous, &previousThumb, &rowStatus)
		if errors.Is(err, sql.ErrNoRows) {
			// key 不存在：仅旧版任务（无新式 key 行）允许回退按序号补缺；新式任务拒绝，防错写。
			if modernKeyed > 0 {
				return AttachResult{}, ErrItemUnknown
			}
			useKey = false
		} else if err != nil {
			return AttachResult{}, errors.New("读取图片记录失败")
		} else if status == StatusCompleted && rowStatus != ImageStatusPending {
			return AttachResult{}, ErrNotUploading
		}
	}
	if !useKey {
		// 缺 key 或旧版回退按序号：新式 keyed 任务拒绝；旧版/纯旧帖按序号补缺（缺行则新插）。
		if modernKeyed > 0 {
			return AttachResult{}, ErrItemUnknown
		}
		err = tx.QueryRowContext(ctx,
			`SELECT temp_file_path, COALESCE(thumb_path, ''), COALESCE(status, '') FROM post_images WHERE post_id = ? AND sort_order = ?`,
			image.PostID, image.SortOrder).Scan(&previous, &previousThumb, &rowStatus)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return AttachResult{}, errors.New("读取图片记录失败")
		}
		if err == nil && status == StatusCompleted && rowStatus != ImageStatusPending {
			return AttachResult{}, ErrNotUploading
		}
	}

	if image.ShortCode == "" {
		code, codeErr := newShortCode()
		if codeErr != nil {
			return AttachResult{}, codeErr
		}
		image.ShortCode = code
	}

	// 每次覆盖上传都换一个内容版本，并用它作废旧缩略图记录。
	version, versionErr := newMediaVersion()
	if versionErr != nil {
		return AttachResult{}, versionErr
	}

	if useKey {
		// 按 key 只更新已声明的行，序号由编辑事务维护，上传本身不改 sort_order。
		res, updateErr := tx.ExecContext(ctx,
			`UPDATE post_images SET
				mime_type = ?, file_size = ?, temp_file_path = ?, status = ?,
				error_message = '', media_version = ?, thumb_path = '', thumb_bytes = 0, thumb_at = NULL
			 WHERE post_id = ? AND item_key = ?`,
			image.MimeType, image.FileSize, image.TempFilePath, image.Status, version, image.PostID, image.ItemKey)
		if updateErr != nil {
			return AttachResult{}, errors.New("保存图片记录失败")
		}
		if affected, _ := res.RowsAffected(); affected == 0 {
			return AttachResult{}, ErrItemUnknown
		}
	} else if _, err := tx.ExecContext(ctx,
		`INSERT INTO post_images (post_id, sort_order, short_code, mime_type, file_size, temp_file_path, status, media_version)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(post_id, sort_order) DO UPDATE SET
			mime_type = excluded.mime_type,
			file_size = excluded.file_size,
			temp_file_path = excluded.temp_file_path,
			status = excluded.status,
			error_message = '',
			media_version = excluded.media_version,
			thumb_path = '',
			thumb_bytes = 0,
			thumb_at = NULL`,
		image.PostID, image.SortOrder, image.ShortCode, image.MimeType, image.FileSize, image.TempFilePath,
		image.Status, version,
	); err != nil {
		return AttachResult{}, errors.New("保存图片记录失败")
	}

	if err := tx.Commit(); err != nil {
		return AttachResult{}, errors.New("提交图片事务失败")
	}
	if previous == image.TempFilePath {
		previous = ""
	}
	if previousThumb == "" {
		return AttachResult{MediaVersion: version, ShortCode: image.ShortCode, PreviousTemp: previous}, nil
	}
	return AttachResult{
		MediaVersion:  version,
		ShortCode:     image.ShortCode,
		PreviousTemp:  previous,
		PreviousThumb: previousThumb,
	}, nil
}

// ErrStaleMedia 表示缩略图对应的媒体内容已被替换，写入被拒绝。
var ErrStaleMedia = errors.New("媒体内容已更新")

// ErrThumbMismatch 表示缩略图请求与当前记录不匹配。
var ErrThumbMismatch = errors.New("缩略图与媒体不匹配")

// SetThumb 记录缩略图落盘结果，只接受与当前内容版本一致的写入。
// 迟到的请求不会覆盖替换后媒体的缩略图，也不会把旧版本的文件记到新记录上。
func (r *Repository) SetThumb(ctx context.Context, postID int64, sortOrder int, version, relPath string, size int64) error {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE post_images
		    SET thumb_path = ?, thumb_bytes = ?, thumb_at = CURRENT_TIMESTAMP
		  WHERE post_id = ? AND sort_order = ? AND COALESCE(media_version, '') = ?`,
		relPath, size, postID, sortOrder, version)
	if err != nil {
		return errors.New("保存缩略图记录失败")
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return ErrStaleMedia
	}
	return nil
}

// ClearThumb 清掉某一项的缩略图记录，用于淘汰或重建。
func (r *Repository) ClearThumb(ctx context.Context, postID int64, sortOrder int) error {
	_, err := r.handle.ExecContext(ctx,
		`UPDATE post_images SET thumb_path = '', thumb_bytes = 0, thumb_at = NULL
		  WHERE post_id = ? AND sort_order = ?`, postID, sortOrder)
	if err != nil {
		return errors.New("清除缩略图记录失败")
	}
	return nil
}

// ClearAllThumbRecords 清掉全部缩略图记录并换新内容版本，
// 用于设置页的整体清理：在途回存会因版本不符被拒，不会把文件重新写回来。
func (r *Repository) ClearAllThumbRecords(ctx context.Context) error {
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE post_images SET thumb_path = '', thumb_bytes = 0, thumb_at = NULL,
		        media_version = lower(substr(hex(randomblob(6)), 1, 12))`); err != nil {
		return errors.New("清理缩略图记录失败")
	}
	return nil
}

// MediaVersions 返回某帖当前的内容版本集合，清理时据此保留刚落盘的新文件。
func (r *Repository) MediaVersions(ctx context.Context, postID int64) (map[string]bool, error) {
	rows, err := r.handle.QueryContext(ctx,
		`SELECT COALESCE(media_version, '') FROM post_images WHERE post_id = ?`, postID)
	if err != nil {
		return nil, errors.New("读取媒体版本失败")
	}
	defer func() { _ = rows.Close() }()
	versions := map[string]bool{}
	for rows.Next() {
		var version string
		if err := rows.Scan(&version); err != nil {
			return nil, errors.New("读取媒体版本失败")
		}
		if version != "" {
			versions[version] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("读取媒体版本失败")
	}
	return versions, nil
}

// ResetPostThumbs 清掉某帖全部缩略图记录并换新内容版本，
// 用于按图集重建：在途的迟到写入会因版本不符被拒，不会把旧任务的文件写回来。
func (r *Repository) ResetPostThumbs(ctx context.Context, postID int64) error {
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE post_images
		    SET thumb_path = '', thumb_bytes = 0, thumb_at = NULL,
		        media_version = lower(substr(hex(randomblob(6)), 1, 12))
		  WHERE post_id = ?`, postID); err != nil {
		return errors.New("重置缩略图记录失败")
	}
	return nil
}

// ListMissingThumbs 返回某帖中还没有缩略图的静态媒体序号，供有界回填使用。
func (r *Repository) ListMissingThumbs(ctx context.Context, postID int64) ([]Image, error) {
	rows, err := r.handle.QueryContext(ctx,
		`SELECT sort_order, mime_type, file_size, COALESCE(media_version, '')
		   FROM post_images
		  WHERE post_id = ? AND status = ? AND COALESCE(thumb_path, '') = ''
		    AND mime_type NOT LIKE 'video/%'
		  ORDER BY sort_order`, postID, ImageStatusStored)
	if err != nil {
		return nil, errors.New("读取待补缩略图失败")
	}
	defer func() { _ = rows.Close() }()

	items := make([]Image, 0, 16)
	for rows.Next() {
		var item Image
		item.PostID = postID
		if err := rows.Scan(&item.SortOrder, &item.MimeType, &item.FileSize, &item.MediaVersion); err != nil {
			return nil, errors.New("读取待补缩略图失败")
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("读取待补缩略图失败")
	}
	return items, nil
}

// newMediaVersion 生成 12 位十六进制内容版本，用作缩略图文件名与写入校验。
func newMediaVersion() (string, error) {
	buffer := make([]byte, 6)
	if _, err := rand.Read(buffer); err != nil {
		return "", errors.New("生成媒体版本失败")
	}
	return hex.EncodeToString(buffer), nil
}

// FreezePublishPath 在首次入队时写入链接生成方式与随机短码，已有取值时不覆盖。
// 冻结后即使设置页改了口径，这次发布仍按入队时的选择执行。
func (r *Repository) FreezePublishPath(ctx context.Context, postID int64, mode, slug string) error {
	if mode == "" {
		return nil
	}
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET publish_path_mode = ?, publish_slug = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ?`,
		mode, slug, postID)
	if err != nil {
		return errors.New("保存链接生成方式失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return nil
	}
	return nil
}

// NewPublishSlug 生成用于 Telegraph 路径的随机短码，只含小写字母与数字。
func NewPublishSlug() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	const length = 10
	buffer := make([]byte, length)
	for index := range buffer {
		value, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", errors.New("生成短码失败")
		}
		buffer[index] = alphabet[value.Int64()]
	}
	return string(buffer), nil
}

// Enqueue 在事务内统计缺图并完成 uploading → queued 的状态转换。
// 缺图时返回缺失序号且不改动状态。
func (r *Repository) Enqueue(ctx context.Context, postID int64) ([]int, error) {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return nil, errors.New("开启入队事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	var (
		imageCount int
		status     string
		control    string
	)
	err = tx.QueryRowContext(ctx,
		`SELECT image_count, status, COALESCE(control_state, 'running') FROM posts WHERE id = ?`,
		postID).Scan(&imageCount, &status, &control)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, errors.New("读取帖子状态失败")
	}
	if status == StatusQueued {
		return nil, ErrAlreadyQueued
	}
	if control != ControlRunning {
		return nil, ErrControlInvalid
	}
	if status != StatusUploading {
		return nil, ErrNotUploading
	}

	rows, err := tx.QueryContext(ctx,
		`SELECT sort_order FROM post_images WHERE post_id = ? AND status = ?`, postID, ImageStatusUploaded)
	if err != nil {
		return nil, errors.New("统计已上传图片失败")
	}
	uploaded := make(map[int]struct{}, imageCount)
	for rows.Next() {
		var order int
		if err := rows.Scan(&order); err != nil {
			rows.Close()
			return nil, errors.New("统计已上传图片失败")
		}
		uploaded[order] = struct{}{}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, errors.New("统计已上传图片失败")
	}

	var missing []int
	for order := 1; order <= imageCount; order++ {
		if _, ok := uploaded[order]; !ok {
			missing = append(missing, order)
		}
	}
	if len(missing) > 0 {
		return missing, nil
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE posts SET status = ?, worker_released = 0, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND COALESCE(control_state, 'running') = ?`,
		StatusQueued, postID, ControlRunning); err != nil {
		return nil, errors.New("更新帖子状态失败")
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("提交入队事务失败")
	}
	return nil, nil
}

// EnqueueWithIntent 与 Enqueue 相同，但在同一事务内校验 upload_round 并写入发布意图：
// 过期轮次直接拒绝（不再 200 queued），意图与入队原子生效。
func (r *Repository) EnqueueWithIntent(ctx context.Context, postID int64, expectedRound int, intent *string) ([]int, error) {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return nil, errors.New("开启入队事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	var (
		imageCount   int
		status       string
		control      string
		currentRound int
	)
	err = tx.QueryRowContext(ctx,
		`SELECT image_count, status, COALESCE(control_state, 'running'), COALESCE(upload_round, 0) FROM posts WHERE id = ?`,
		postID).Scan(&imageCount, &status, &control, &currentRound)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, errors.New("读取帖子状态失败")
	}
	if expectedRound >= 0 && expectedRound != currentRound {
		return nil, ErrControlInvalid
	}
	if status == StatusQueued {
		return nil, ErrAlreadyQueued
	}
	if control != ControlRunning {
		return nil, ErrControlInvalid
	}
	if status != StatusUploading {
		return nil, ErrNotUploading
	}
	if intent != nil {
		if _, err := tx.ExecContext(ctx, `UPDATE posts SET publish_intent = ?, worker_released = 0 WHERE id = ?`, *intent, postID); err != nil {
			return nil, errors.New("设置发布意图失败")
		}
	}

	rows, err := tx.QueryContext(ctx,
		`SELECT sort_order FROM post_images WHERE post_id = ? AND status = ?`, postID, ImageStatusUploaded)
	if err != nil {
		return nil, errors.New("统计已上传图片失败")
	}
	uploaded := make(map[int]struct{}, imageCount)
	for rows.Next() {
		var order int
		if err := rows.Scan(&order); err != nil {
			rows.Close()
			return nil, errors.New("统计已上传图片失败")
		}
		uploaded[order] = struct{}{}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, errors.New("统计已上传图片失败")
	}
	var missing []int
	for order := 1; order <= imageCount; order++ {
		if _, ok := uploaded[order]; !ok {
			missing = append(missing, order)
		}
	}
	if len(missing) > 0 {
		return missing, nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE posts SET status = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND COALESCE(control_state, 'running') = ?`,
		StatusQueued, postID, ControlRunning); err != nil {
		return nil, errors.New("更新帖子状态失败")
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("提交入队事务失败")
	}
	return nil, nil
}

// ListImages 返回帖子的全部图片记录，按序号升序。
func (r *Repository) ListImages(ctx context.Context, postID int64) ([]Image, error) {
	rows, err := r.handle.QueryContext(ctx,
		`SELECT id, sort_order, item_key, short_code, mime_type, file_size, temp_file_path, status, error_message
		 FROM post_images WHERE post_id = ? ORDER BY sort_order`, postID)
	if err != nil {
		return nil, fmt.Errorf("读取图片列表失败: %w", err)
	}
	defer rows.Close()

	var images []Image
	for rows.Next() {
		image := Image{PostID: postID}
		if err := rows.Scan(&image.ID, &image.SortOrder, &image.ItemKey, &image.ShortCode, &image.MimeType,
			&image.FileSize, &image.TempFilePath, &image.Status, &image.ErrorMessage); err != nil {
			return nil, errors.New("读取图片列表失败")
		}
		images = append(images, image)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("读取图片列表失败")
	}
	return images, nil
}

// MissingOrders 返回 1 到 imageCount 之间尚未上传完成的序号。
func (r *Repository) MissingOrders(ctx context.Context, postID int64, imageCount int) ([]int, error) {
	rows, err := r.handle.QueryContext(ctx,
		`SELECT sort_order FROM post_images WHERE post_id = ? AND status = ?`,
		postID, ImageStatusUploaded)
	if err != nil {
		return nil, errors.New("统计已上传图片失败")
	}
	defer rows.Close()

	uploaded := make(map[int]struct{}, imageCount)
	for rows.Next() {
		var order int
		if err := rows.Scan(&order); err != nil {
			return nil, errors.New("统计已上传图片失败")
		}
		uploaded[order] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("统计已上传图片失败")
	}

	var missing []int
	for order := 1; order <= imageCount; order++ {
		if _, ok := uploaded[order]; !ok {
			missing = append(missing, order)
		}
	}
	return missing, nil
}

// newShortCode 生成 12 位高熵短码，用于隔离远端文件标识。
func newShortCode() (string, error) {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	const length = 12
	buf := make([]byte, length)
	max := big.NewInt(int64(len(alphabet)))
	for i := 0; i < length; i++ {
		index, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", errors.New("生成短码失败")
		}
		buf[i] = alphabet[index.Int64()]
	}
	return string(buf), nil
}

// RecoverPublishing 把中断在上传中的帖子重置为待处理，返回受影响条数。
func (r *Repository) RecoverPublishing(ctx context.Context) (int64, error) {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET status = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE status = ? AND COALESCE(control_state, 'running') = ?`,
		StatusQueued, StatusPublishing, ControlRunning)
	if err != nil {
		return 0, errors.New("恢复中断任务失败")
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, errors.New("恢复中断任务失败")
	}
	return affected, nil
}

// ClaimNext 领取最早的一条待处理帖子并标记为上传中。
func (r *Repository) ClaimNext(ctx context.Context) (int64, bool, error) {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, errors.New("开启领取事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	var id int64
	err = tx.QueryRowContext(ctx,
		`SELECT id FROM posts WHERE status = ? AND COALESCE(control_state, 'running') = ?
		 ORDER BY id LIMIT 1`, StatusQueued, ControlRunning).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, errors.New("读取待处理帖子失败")
	}

	result, err := tx.ExecContext(ctx,
		`UPDATE posts SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = ?`,
		StatusPublishing, id, StatusQueued)
	if err != nil {
		return 0, false, errors.New("领取任务失败")
	}
	affected, err := result.RowsAffected()
	if err != nil || affected == 0 {
		return 0, false, nil
	}
	if err := tx.Commit(); err != nil {
		return 0, false, errors.New("领取任务失败")
	}
	return id, true, nil
}

// CleanupOrphans 删除临时目录中超过保留期且不再被数据库引用的文件。
// 数据库仍引用的文件即使很旧也保留，避免误删待上传内容。
func (r *Repository) CleanupOrphans(ctx context.Context, dataDir string, retention time.Duration, now time.Time) (int, error) {
	rows, err := r.handle.QueryContext(ctx,
		`SELECT temp_file_path FROM post_images WHERE temp_file_path <> ''`)
	if err != nil {
		return 0, errors.New("读取临时文件记录失败")
	}
	referenced := make(map[string]struct{})
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			rows.Close()
			return 0, errors.New("读取临时文件记录失败")
		}
		referenced[filepath.ToSlash(path)] = struct{}{}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, errors.New("读取临时文件记录失败")
	}

	root := filepath.Join(dataDir, TempDir)
	cutoff := now.Add(-retention)
	removed := 0
	walkErr := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if entry.IsDir() {
			return nil
		}
		relative, relErr := filepath.Rel(dataDir, path)
		if relErr != nil {
			return nil
		}
		relative = filepath.ToSlash(relative)
		if _, ok := referenced[relative]; ok {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil
		}
		if info.ModTime().After(cutoff) {
			return nil
		}
		if removeErr := os.Remove(path); removeErr == nil {
			removed++
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, os.ErrNotExist) {
		return removed, errors.New("清理临时文件失败")
	}
	return removed, nil
}

// PendingImages 返回尚未上传到图床的图片，按序号升序。
func (r *Repository) PendingImages(ctx context.Context, postID int64) ([]Image, error) {
	rows, err := r.handle.QueryContext(ctx,
		`SELECT id, sort_order, mime_type, file_size, temp_file_path, status
		 FROM post_images
		 WHERE post_id = ? AND status = ? AND remote_file_id = ''
		 ORDER BY sort_order`, postID, ImageStatusUploaded)
	if err != nil {
		return nil, errors.New("读取待上传图片失败")
	}
	defer rows.Close()

	var images []Image
	for rows.Next() {
		image := Image{PostID: postID}
		if err := rows.Scan(&image.ID, &image.SortOrder, &image.MimeType,
			&image.FileSize, &image.TempFilePath, &image.Status); err != nil {
			return nil, errors.New("读取待上传图片失败")
		}
		images = append(images, image)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("读取待上传图片失败")
	}
	return images, nil
}

// MarkImageStored 记录远端标识并清空本地临时路径。
func (r *Repository) MarkImageStored(ctx context.Context, imageID int64, fileID string, messageID int64, provider string) error {
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE post_images
		 SET remote_file_id = ?, remote_message_id = ?, storage_provider = ?, status = ?,
		     temp_file_path = '', error_message = ''
		 WHERE id = ?`,
		fileID, messageID, provider, ImageStatusStored, imageID,
	); err != nil {
		return errors.New("记录远端标识失败")
	}
	return nil
}

// MarkImageStoredWithOrigin 记录存图结果，并保存来源 Bot 与原频道，
// 同时把这次取得的文件引用登记到该 Bot 名下，供封禁后由池内其他 Bot 接管。
func (r *Repository) MarkImageStoredWithOrigin(ctx context.Context, imageID int64, fileID string, messageID int64, provider string, botID int64, chatID string) error {
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE post_images
		 SET remote_file_id = ?, remote_message_id = ?, storage_provider = ?, status = ?,
		     temp_file_path = '', error_message = '',
		     source_bot_id = CASE WHEN ? > 0 THEN ? ELSE source_bot_id END,
		     source_chat_id = CASE WHEN ? <> '' THEN ? ELSE source_chat_id END
		 WHERE id = ?`,
		fileID, messageID, provider, ImageStatusStored,
		botID, botID, chatID, chatID, imageID,
	); err != nil {
		return errors.New("记录远端标识失败")
	}
	if botID > 0 && fileID != "" {
		if err := r.SetImageFileRef(ctx, imageID, botID, fileID); err != nil {
			return err
		}
	}
	return nil
}

// SetImageFileRef 登记某个 Bot 对这张图取得的文件引用；同一 Bot 重复登记时更新为新值。
func (r *Repository) SetImageFileRef(ctx context.Context, imageID, botID int64, fileID string) error {
	if imageID <= 0 || botID <= 0 || fileID == "" {
		return errors.New("文件引用参数不完整")
	}
	if _, err := r.handle.ExecContext(ctx,
		`INSERT INTO image_file_refs (image_id, bot_id, file_id) VALUES (?, ?, ?)
		 ON CONFLICT(image_id, bot_id) DO UPDATE SET file_id = excluded.file_id`,
		imageID, botID, fileID,
	); err != nil {
		return errors.New("登记文件引用失败")
	}
	return nil
}

// ImageFileRefs 读取这张图已有的全部 Bot 文件引用，按 Bot 编号排序。
func (r *Repository) ImageFileRefs(ctx context.Context, imageID int64) ([]ImageFileRef, error) {
	rows, err := r.handle.QueryContext(ctx,
		`SELECT image_id, bot_id, file_id, COALESCE(created_at, '')
		 FROM image_file_refs WHERE image_id = ? ORDER BY bot_id`, imageID)
	if err != nil {
		return nil, errors.New("读取文件引用失败")
	}
	defer func() { _ = rows.Close() }()

	refs := make([]ImageFileRef, 0, 1)
	for rows.Next() {
		var ref ImageFileRef
		if err := rows.Scan(&ref.ImageID, &ref.BotID, &ref.FileID, &ref.CreatedAt); err != nil {
			return nil, errors.New("读取文件引用失败")
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("读取文件引用失败")
	}
	return refs, nil
}

// CountImagesExclusiveToBot 统计只靠该 Bot 的引用才能读取的已存图片。
// 这类图片在接管补齐之前不能删除对应 Bot，否则原图会彻底失联。
func (r *Repository) CountImagesExclusiveToBot(ctx context.Context, botID int64) (int64, error) {
	return r.CountImagesExclusiveToRemoval(ctx, botID, nil)
}

// CountImagesExclusiveToRemoval 按整份保存后的保留列表判断：只有当已存图片的来源是被移除的 Bot，
// 且它在保留下来的 Bot 名下都没有可用引用时才算依赖。keep 为空表示没有其他 Bot 可接管。
func (r *Repository) CountImagesExclusiveToRemoval(ctx context.Context, botID int64, keep []int64) (int64, error) {
	if botID <= 0 {
		return 0, nil
	}
	query := `SELECT COUNT(*) FROM post_images i
		 WHERE i.status = ? AND i.remote_file_id <> ''
		   AND i.source_bot_id = ?
		   AND NOT EXISTS (
		     SELECT 1 FROM image_file_refs f WHERE f.image_id = i.id AND f.bot_id IN (%s)
		   )`
	args := []any{ImageStatusStored, botID}
	placeholders := "0"
	if len(keep) > 0 {
		parts := make([]string, 0, len(keep))
		for _, id := range keep {
			parts = append(parts, "?")
			args = append(args, id)
		}
		placeholders = strings.Join(parts, ",")
	}
	var count int64
	err := r.handle.QueryRowContext(ctx, fmt.Sprintf(query, placeholders), args...).Scan(&count)
	if err != nil {
		return 0, errors.New("统计独占媒体失败")
	}
	return count, nil
}

// MarkImageFailed 记录单张图片的失败原因。
func (r *Repository) MarkImageFailed(ctx context.Context, imageID int64, message string) error {
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE post_images SET status = ?, error_message = ? WHERE id = ?`,
		ImageStatusFailed, message, imageID,
	); err != nil {
		return errors.New("记录图片失败状态失败")
	}
	return nil
}

// MarkTaskFailed 把处理中的任务标记为失败：不受控制状态限制，
// 暂停或停止时在途失败也能把原因落库，避免任务停在处理中无从解释。
func (r *Repository) MarkTaskFailed(ctx context.Context, postID int64, message string) error {
	if _, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET status = ?, error_message = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND status IN (?, ?, ?)`,
		StatusFailed, message, postID, StatusUploading, StatusQueued, StatusPublishing,
	); err != nil {
		return errors.New("更新任务失败状态失败")
	}
	return nil
}

// RequeueFinish 只重跑收尾：图片都已存好、仅收尾写库失败的任务回到队列，
// 由 Worker 直接走 FinishSync，不会再次调用图床。
func (r *Repository) RequeueFinish(ctx context.Context, postID int64) (bool, error) {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET status = ?, error_message = '', updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND status = ? AND COALESCE(control_state, 'running') = ?
		   AND (SELECT COUNT(*) FROM post_images
		        WHERE post_id = posts.id AND status = ?) >= image_count`,
		StatusQueued, postID, StatusFailed, ControlRunning, ImageStatusStored,
	)
	if err != nil {
		return false, errors.New("重新排队失败")
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, errors.New("重新排队失败")
	}
	return affected > 0, nil
}

// CountStored 统计已存入图床的图片数量。
func (r *Repository) CountStored(ctx context.Context, postID int64) (int, error) {
	var total int
	if err := r.handle.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM post_images WHERE post_id = ? AND status = ?`,
		postID, ImageStatusStored).Scan(&total); err != nil {
		return 0, errors.New("统计已存图片失败")
	}
	return total, nil
}

// MarkPostFinished 结束帖子的上传流程，写入最终状态与失败原因。
func (r *Repository) MarkPostFinished(ctx context.Context, postID int64, status, message string) error {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET status = ?, error_message = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND COALESCE(control_state, 'running') = ?`,
		status, message, postID, ControlRunning)
	if err != nil {
		return errors.New("更新帖子状态失败")
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrControlInvalid
	}
	return nil
}

// ResetFailedImages 把失败的图片恢复为待上传，并把帖子重新排入队列。
func (r *Repository) ResetFailedImages(ctx context.Context, postID int64) (int64, error) {
	tx, err := r.handle.BeginTx(ctx, nil)
	if err != nil {
		return 0, errors.New("开启重试事务失败")
	}
	defer func() { _ = tx.Rollback() }()

	var (
		status  string
		control string
		pending int
	)
	err = tx.QueryRowContext(ctx,
		`SELECT status, COALESCE(control_state, ?), pending_delete FROM posts WHERE id = ?`,
		ControlRunning, postID).Scan(&status, &control, &pending)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, errors.New("读取帖子状态失败")
	}
	if pending == 1 {
		return 0, ErrPendingDelete
	}
	if status == StatusQueued || status == StatusPublishing {
		return 0, nil
	}
	// 暂停或停止的任务不能重排：Worker 也领不到，避免排出一个永远不跑的队列项。
	if control != ControlRunning {
		return 0, nil
	}

	result, err := tx.ExecContext(ctx,
		`UPDATE post_images SET status = ?, error_message = '' WHERE post_id = ? AND status = ?`,
		ImageStatusUploaded, postID, ImageStatusFailed)
	if err != nil {
		return 0, errors.New("重置失败图片失败")
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, errors.New("重置失败图片失败")
	}
	if affected == 0 {
		return 0, nil
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE posts SET status = ?, error_message = '', updated_at = CURRENT_TIMESTAMP WHERE id = ?`,
		StatusQueued, postID); err != nil {
		return 0, errors.New("重新排队失败")
	}
	if err := tx.Commit(); err != nil {
		return 0, errors.New("提交重试事务失败")
	}
	return affected, nil
}

// ErrControlInvalid 表示任务当前状态不允许这次控制操作。
var ErrControlInvalid = errors.New("任务当前状态不允许该操作")

// ErrPublishStateChanged 表示发布收尾时状态已被控制操作或删除改写。
var ErrPublishStateChanged = errors.New("发布状态已变化")

// Control 读取任务控制状态与上传轮次，供进度接口与写入点复核。
func (r *Repository) Control(ctx context.Context, postID int64) (string, int, error) {
	var state string
	var round int
	err := r.handle.QueryRowContext(ctx,
		`SELECT COALESCE(control_state, 'running'), COALESCE(upload_round, 0) FROM posts WHERE id = ?`,
		postID).Scan(&state, &round)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, ErrNotFound
	}
	if err != nil {
		return "", 0, errors.New("读取任务控制状态失败")
	}
	return state, round, nil
}

// Pause 把运行中的任务置为暂停；停止或已完成的任务不允许暂停。
func (r *Repository) Pause(ctx context.Context, postID int64) error {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET control_state = ?, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND COALESCE(control_state, 'running') = ?
		   AND (status IN (?, ?, ?) OR publish_state IN (?, ?))`,
		ControlPaused, postID, ControlRunning, StatusUploading, StatusQueued, StatusPublishing,
		PublishPending, PublishPublishing)
	if err != nil {
		return errors.New("暂停任务失败")
	}
	return r.controlResult(ctx, postID, result)
}

// Resume 恢复暂停中的任务：轮次加一，让暂停前发出的迟到请求失效。
// 正在上传中的任务回到排队，上传队列重新领取。
func (r *Repository) Resume(ctx context.Context, postID int64) error {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET control_state = ?, worker_released = 0, upload_round = upload_round + 1,
		        status = CASE
		            WHEN status = ? THEN ?
		            WHEN status IN (?, ?) THEN
		                CASE WHEN (SELECT COUNT(*) FROM post_images
		                           WHERE post_id = posts.id AND status IN (?, ?)) >= image_count
		                     THEN ? ELSE ? END
		            ELSE status END,
		        error_message = CASE WHEN status = ? THEN error_message ELSE '' END,
		        updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND control_state = ?`,
		ControlRunning, StatusPublishing, StatusQueued,
		StatusUploading, StatusQueued,
		ImageStatusUploaded, ImageStatusStored, StatusQueued, StatusUploading,
		StatusFailed, postID, ControlPaused)
	if err != nil {
		return errors.New("恢复任务失败")
	}
	return r.controlResult(ctx, postID, result)
}

// Stop 停止任务：终态，短码立即关闭，未完成的公开发布标记为失败。
func (r *Repository) Stop(ctx context.Context, postID int64) error {
	result, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET control_state = ?,
		        is_public = CASE WHEN publish_state = ? THEN is_public ELSE 0 END,
		        status = CASE WHEN status IN (?, ?, ?) THEN ? ELSE status END,
		        publish_state = CASE WHEN publish_state = ? THEN ? ELSE publish_state END,
		        publish_error = CASE WHEN publish_state = ? THEN ? ELSE publish_error END,
		        updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND COALESCE(control_state, 'running') <> ?`,
		ControlStopped, PublishPublished, StatusUploading, StatusQueued, StatusPublishing, StatusStopped,
		PublishPending, PublishFailed, PublishPending, "任务已停止，未完成发布", postID, ControlStopped)
	if err != nil {
		return errors.New("停止任务失败")
	}
	return r.controlResult(ctx, postID, result)
}

// ReleaseToQueue 把上传中途暂停的任务放回队列，等恢复后重新领取。
func (r *Repository) ReleaseToQueue(ctx context.Context, postID int64) error {
	_, err := r.handle.ExecContext(ctx,
		`UPDATE posts SET status = ?, worker_released = 1, updated_at = CURRENT_TIMESTAMP
		 WHERE id = ? AND status = ? AND control_state = ?`,
		StatusQueued, postID, StatusPublishing, ControlPaused)
	if err != nil {
		return errors.New("释放任务失败")
	}
	return nil
}

// controlResult 把未命中行区分成「帖子不存在」与「状态不允许」。
func (r *Repository) controlResult(ctx context.Context, postID int64, result sql.Result) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return errors.New("读取控制结果失败")
	}
	if affected > 0 {
		return nil
	}
	var exists int
	if err := r.handle.QueryRowContext(ctx, `SELECT COUNT(*) FROM posts WHERE id = ?`, postID).Scan(&exists); err != nil {
		return errors.New("读取帖子失败")
	}
	if exists == 0 {
		return ErrNotFound
	}
	return ErrControlInvalid
}
