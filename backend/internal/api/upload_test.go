package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/littleseven2003/SeSeGraph/backend/internal/posts"
)

// jpegHeader 是能被识别为 image/jpeg 的最小头部。
var jpegHeader = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func (e *testEnv) doRaw(t *testing.T, method, path, contentType string, body []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:54321"
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	e.router.ServeHTTP(rec, req)
	return rec
}

func (e *testEnv) createPost(t *testing.T, cookie *http.Cookie, imageCount int, mode string) int64 {
	t.Helper()
	body := `{"title":"上传测试","image_count":` + strconv.Itoa(imageCount) + `,"upload_mode":"` + mode + `"}`
	rec := e.do(t, http.MethodPost, "/api/posts", body, cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("创建帖子失败: %d %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		ID int64 `json:"id"`
	}
	if err := decodeJSON(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	return payload.ID
}

func TestUploadImageRequiresSession(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	rec := env.doRaw(t, http.MethodPost, "/api/posts/1/images?sort=1", "image/jpeg", jpegHeader, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("状态码 = %d，期望 401", rec.Code)
	}
}

func TestUploadImageStoresFile(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 2, "photo")

	content := append(append([]byte{}, jpegHeader...), []byte("image-body")...)
	rec := env.doRaw(t, http.MethodPost, "/api/posts/"+strconv.Itoa(int(postID))+"/images?sort=1", "image/jpeg", content, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200，响应: %s", rec.Code, rec.Body.String())
	}

	var payload struct {
		SortOrder int    `json:"sort_order"`
		FileSize  int64  `json:"file_size"`
		MimeType  string `json:"mime_type"`
		Status    string `json:"status"`
	}
	if err := decodeJSON(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if payload.FileSize != int64(len(content)) || payload.MimeType != "image/jpeg" || payload.Status != posts.ImageStatusUploaded {
		t.Errorf("响应字段不符: %+v", payload)
	}

	images, err := env.posts.ListImages(context.Background(), postID)
	if err != nil {
		t.Fatalf("读取图片记录失败: %v", err)
	}
	if len(images) != 1 || images[0].FileSize != int64(len(content)) {
		t.Fatalf("图片记录不符: %+v", images)
	}

	stored := filepath.Join(env.dataDir, filepath.FromSlash(images[0].TempFilePath))
	written, err := os.ReadFile(stored)
	if err != nil {
		t.Fatalf("落盘文件不存在: %v", err)
	}
	if len(written) != len(content) {
		t.Errorf("落盘大小 = %d，期望 %d", len(written), len(content))
	}
}

func TestUploadImageRejectsOversize(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 1, "photo")

	body := io.MultiReader(
		bytes.NewReader(jpegHeader),
		io.LimitReader(zeroReader{}, posts.MaxPhotoBytes+1-int64(len(jpegHeader))),
	)
	req := httptest.NewRequest(http.MethodPost, "/api/posts/"+strconv.Itoa(int(postID))+"/images?sort=1", body)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Content-Type", "image/jpeg")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	env.router.ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("状态码 = %d，期望 413", rec.Code)
	}
	images, _ := env.posts.ListImages(context.Background(), postID)
	if len(images) != 0 {
		t.Errorf("超限请求不应留下记录: %+v", images)
	}
	entries, err := os.ReadDir(filepath.Join(env.dataDir, "tmp", strconv.Itoa(int(postID))))
	if err == nil && len(entries) != 0 {
		t.Errorf("超限请求不应留下临时文件，实际 %d 个", len(entries))
	}
}

func TestUploadImageRejectsUnknownType(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 1, "photo")

	rec := env.doRaw(t, http.MethodPost, "/api/posts/"+strconv.Itoa(int(postID))+"/images?sort=1", "text/plain", []byte("not an image"), cookie)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("状态码 = %d，期望 415", rec.Code)
	}
}

func TestUploadImageRejectsInvalidSort(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 2, "photo")

	for _, sort := range []string{"0", "3"} {
		rec := env.doRaw(t, http.MethodPost, "/api/posts/"+strconv.Itoa(int(postID))+"/images?sort="+sort, "image/jpeg", jpegHeader, cookie)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("sort=%s 状态码 = %d，期望 400", sort, rec.Code)
		}
	}
}

func TestUploadImageMissingPost(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)

	rec := env.doRaw(t, http.MethodPost, "/api/posts/999/images?sort=1", "image/jpeg", jpegHeader, cookie)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("状态码 = %d，期望 404", rec.Code)
	}
}

func TestUploadImageReplaceKeepsSingleRecord(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 1, "photo")
	path := "/api/posts/" + strconv.Itoa(int(postID)) + "/images?sort=1"

	first := append(append([]byte{}, jpegHeader...), []byte("first")...)
	if rec := env.doRaw(t, http.MethodPost, path, "image/jpeg", first, cookie); rec.Code != http.StatusOK {
		t.Fatalf("首次上传状态码 = %d", rec.Code)
	}

	second := append(append([]byte{}, jpegHeader...), []byte("second-attempt-body")...)
	if rec := env.doRaw(t, http.MethodPost, path, "image/jpeg", second, cookie); rec.Code != http.StatusOK {
		t.Fatalf("重传状态码 = %d", rec.Code)
	}

	images, err := env.posts.ListImages(context.Background(), postID)
	if err != nil {
		t.Fatalf("读取图片记录失败: %v", err)
	}
	if len(images) != 1 {
		t.Fatalf("图片记录数 = %d，期望 1", len(images))
	}
	if images[0].FileSize != int64(len(second)) {
		t.Errorf("重传后大小 = %d，期望 %d", images[0].FileSize, len(second))
	}
}

func TestConcurrentSameSortUploadKeepsOneRecord(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 1, "photo")
	path := "/api/posts/" + strconv.Itoa(int(postID)) + "/images?sort=1"

	const workers = 8
	var wg sync.WaitGroup
	codes := make(chan int, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			payload := append(append([]byte{}, jpegHeader...), []byte(strconv.Itoa(n))...)
			req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(payload))
			req.RemoteAddr = "127.0.0.1:54321"
			req.Header.Set("Content-Type", "image/jpeg")
			req.AddCookie(cookie)
			rec := httptest.NewRecorder()
			env.router.ServeHTTP(rec, req)
			codes <- rec.Code
		}(i)
	}
	wg.Wait()
	close(codes)

	for code := range codes {
		if code != http.StatusOK {
			t.Errorf("并发上传状态码 = %d，期望 200", code)
		}
	}

	images, err := env.posts.ListImages(context.Background(), postID)
	if err != nil {
		t.Fatalf("读取图片记录失败: %v", err)
	}
	if len(images) != 1 {
		t.Fatalf("图片记录数 = %d，期望 1（唯一约束生效）", len(images))
	}

	entries, err := os.ReadDir(filepath.Join(env.dataDir, "tmp", strconv.Itoa(int(postID))))
	if err != nil {
		t.Fatalf("读取临时目录失败: %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("并发覆盖后应只剩 1 个文件，实际 %d 个", len(entries))
	}
	if !strings.HasSuffix(images[0].TempFilePath, entries[0].Name()) {
		t.Errorf("记录应指向保留的文件，记录=%q 文件=%q", images[0].TempFilePath, entries[0].Name())
	}
}

func TestUploadAfterCommitLeavesNoFile(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 1, "photo")
	path := "/api/posts/" + strconv.Itoa(int(postID)) + "/images?sort=1"

	if rec := env.doRaw(t, http.MethodPost, path, "image/jpeg", jpegHeader, cookie); rec.Code != http.StatusOK {
		t.Fatalf("上传状态码 = %d", rec.Code)
	}
	if rec := env.do(t, http.MethodPost, "/api/posts/"+strconv.Itoa(int(postID))+"/commit", "", cookie); rec.Code != http.StatusOK {
		t.Fatalf("提交状态码 = %d", rec.Code)
	}

	rec := env.doRaw(t, http.MethodPost, path, "image/jpeg", append(append([]byte{}, jpegHeader...), 'x'), cookie)
	if rec.Code != http.StatusConflict {
		t.Fatalf("入队后上传状态码 = %d，期望 409", rec.Code)
	}

	entries, err := os.ReadDir(filepath.Join(env.dataDir, "tmp", strconv.Itoa(int(postID))))
	if err != nil {
		t.Fatalf("读取临时目录失败: %v", err)
	}
	if len(entries) != 1 {
		t.Errorf("被拒绝的上传不应留下文件，实际 %d 个", len(entries))
	}
}

// mp4Header 是能被识别为 video/mp4 的最小头部（ftyp 盒子）。
var mp4Header = []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2', 0x00, 0x00, 0x00, 0x00}

func TestUploadVideoAcceptsTwentyMegabyteBoundary(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	// photo 模式同样放行 MP4，长度上限按 20,000,000 字节计算。
	postID := env.createPost(t, cookie, 1, "photo")

	content := append(append([]byte{}, mp4Header...), make([]byte, posts.MaxVideoBytes-int64(len(mp4Header)))...)
	rec := env.doRaw(t, http.MethodPost, "/api/posts/"+strconv.Itoa(int(postID))+"/images?sort=1", "video/mp4", content, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200，响应头: %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		FileSize int64  `json:"file_size"`
		MimeType string `json:"mime_type"`
	}
	if err := decodeJSON(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if payload.MimeType != posts.MimeVideoMP4 || payload.FileSize != posts.MaxVideoBytes {
		t.Errorf("响应字段不符: %+v", payload)
	}
}

func TestUploadVideoRejectsOverTwentyMegabytes(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 1, "photo")

	content := append(append([]byte{}, mp4Header...), make([]byte, posts.MaxVideoBytes+1-int64(len(mp4Header)))...)
	rec := env.doRaw(t, http.MethodPost, "/api/posts/"+strconv.Itoa(int(postID))+"/images?sort=1", "video/mp4", content, cookie)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("状态码 = %d，期望 413", rec.Code)
	}
	images, err := env.posts.ListImages(context.Background(), postID)
	if err != nil {
		t.Fatalf("读取图片记录失败: %v", err)
	}
	if len(images) != 0 {
		t.Errorf("超限时不应留下记录: %+v", images)
	}
}

func TestUploadVideoRejectsDisguisedContent(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 1, "photo")

	rec := env.doRaw(t, http.MethodPost, "/api/posts/"+strconv.Itoa(int(postID))+"/images?sort=1",
		"video/mp4", []byte("这不是视频内容"), cookie)
	if rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("伪装内容状态码 = %d，期望 415", rec.Code)
	}
}

// TestUploadLimiterBoundsConcurrency 验证上传名额有上限，超时返回失败，归还后可继续。
func TestUploadLimiterBoundsConcurrency(t *testing.T) {
	limiter := newUploadLimiter(2, 80*time.Millisecond)
	ctx := context.Background()

	if !limiter.acquire(ctx) || !limiter.acquire(ctx) {
		t.Fatal("前两个请求应拿到名额")
	}
	started := time.Now()
	if limiter.acquire(ctx) {
		t.Fatal("满额时不应拿到第三个名额")
	}
	if elapsed := time.Since(started); elapsed < 60*time.Millisecond {
		t.Errorf("等待耗时 %v，应接近设定的 80ms", elapsed)
	}

	limiter.release()
	if !limiter.acquire(ctx) {
		t.Fatal("归还后应能再次拿到名额")
	}
	limiter.release()
	limiter.release()
}

// TestUploadLimiterCancelWhileWaiting 验证排队期间取消立即返回。
func TestUploadLimiterCancelWhileWaiting(t *testing.T) {
	limiter := newUploadLimiter(1, 2*time.Second)
	limiter.acquire(context.Background())

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- limiter.acquire(ctx) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case acquired := <-done:
		if acquired {
			t.Error("取消后不应获得名额")
		}
	case <-time.After(time.Second):
		t.Fatal("取消后排队未退出")
	}
	limiter.release()
}

// TestUploadStagedAppendBeyondPublicCount 覆盖已发布图集末尾追加：
// 暂存行的序号可以大于公开版张数，按 key 上传必须放行，且旧图记录不被改写。
func TestUploadStagedAppendBeyondPublicCount(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	ctx := context.Background()
	id, err := env.posts.CreateWithImages(ctx, posts.Post{
		Title: "已发布图集", ImageCount: 2, UploadMode: "photo", Status: posts.StatusCompleted,
	}, []string{"k1", "k2"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	if _, err := env.handle.ExecContext(ctx,
		`UPDATE post_images SET status = ?, remote_file_id = 'f', file_size = 100 WHERE post_id = ?`,
		posts.ImageStatusStored, id); err != nil {
		t.Fatalf("标记旧图失败: %v", err)
	}
	if _, err := env.handle.ExecContext(ctx,
		`UPDATE posts SET is_public = 1, telegraph_paths = '["/a"]', telegraph_urls = '["https://t/a"]' WHERE id = ?`, id); err != nil {
		t.Fatalf("标记已发布失败: %v", err)
	}
	if err := env.posts.SaveEditDraft(ctx, posts.EditDraft{PostID: id, Title: "已发布图集", Keys: []string{"k1", "k2", "k3"}}); err != nil {
		t.Fatalf("保存待提交版本失败: %v", err)
	}
	round, err := env.posts.StageEditDraft(ctx, id)
	if err != nil {
		t.Fatalf("暂存失败: %v", err)
	}

	content := append(append([]byte{}, jpegHeader...), []byte("third-image")...)
	path := "/api/posts/" + strconv.Itoa(int(id)) + "/images?sort=3&key=k3&round=" + strconv.Itoa(round)
	rec := env.doRaw(t, http.MethodPost, path, "image/jpeg", content, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("追加上传状态码 = %d，期望 200，响应: %s", rec.Code, rec.Body.String())
	}
	var newSize int64
	var newStatus string
	if err := env.handle.QueryRowContext(ctx,
		`SELECT file_size, status FROM post_images WHERE post_id = ? AND item_key = 'k3'`, id).Scan(&newSize, &newStatus); err != nil {
		t.Fatalf("读取新增条目失败: %v", err)
	}
	if newSize != int64(len(content)) || newStatus != posts.ImageStatusUploaded {
		t.Fatalf("新增条目 size=%d status=%s，期望 %d/uploaded", newSize, newStatus, len(content))
	}
	var oldSize int64
	var oldRemote string
	if err := env.handle.QueryRowContext(ctx,
		`SELECT file_size, COALESCE(remote_file_id,'') FROM post_images WHERE post_id = ? AND item_key = 'k1'`, id).Scan(&oldSize, &oldRemote); err != nil {
		t.Fatalf("读取旧条目失败: %v", err)
	}
	if oldSize != 100 || oldRemote != "f" {
		t.Fatalf("旧条目被改写：size=%d remote=%s", oldSize, oldRemote)
	}
}

// TestUploadRejectsUnknownKey 确认按 key 寻址时未知条目仍然被拒绝，追加放宽不影响条目校验。
func TestUploadRejectsUnknownKey(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	ctx := context.Background()
	id, err := env.posts.CreateWithImages(ctx, posts.Post{
		Title: "已发布图集", ImageCount: 2, UploadMode: "photo", Status: posts.StatusCompleted,
	}, []string{"k1", "k2"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	if _, err := env.handle.ExecContext(ctx,
		`UPDATE posts SET is_public = 1 WHERE id = ?`, id); err != nil {
		t.Fatalf("标记已发布失败: %v", err)
	}
	rec := env.doRaw(t, http.MethodPost, "/api/posts/"+strconv.Itoa(int(id))+"/images?sort=3&key=missing", "image/jpeg", jpegHeader, cookie)
	if rec.Code != http.StatusConflict {
		t.Fatalf("未知条目状态码 = %d，期望 409，响应: %s", rec.Code, rec.Body.String())
	}
}

// TestUploadLegacyOrderStillBounded 确认不带 key 的旧流程仍按声明张数拦截越界序号。
func TestUploadLegacyOrderStillBounded(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	postID := env.createPost(t, cookie, 1, "photo")
	rec := env.doRaw(t, http.MethodPost, "/api/posts/"+strconv.Itoa(int(postID))+"/images?sort=2", "image/jpeg", jpegHeader, cookie)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("越界序号状态码 = %d，期望 400，响应: %s", rec.Code, rec.Body.String())
	}
}

// TestUploadPausedQueuedAppends 覆盖 Worker 已交还的暂停任务：新增条目可按 key 补传，
// 不要求任务先恢复运行；未暂停的排队状态仍由列表接口拦截。
func TestUploadPausedQueuedAppends(t *testing.T) {
	env := newTestEnv(t, testSetupToken)
	cookie := env.setup(t)
	ctx := context.Background()
	id, err := env.posts.CreateWithImages(ctx, posts.Post{Title: "暂停任务", ImageCount: 1, UploadMode: "photo"}, []string{"k1"})
	if err != nil {
		t.Fatalf("建帖失败: %v", err)
	}
	if _, err := env.handle.ExecContext(ctx,
		`UPDATE posts SET status = ?, control_state = ? WHERE id = ?`, posts.StatusQueued, posts.ControlPaused, id); err != nil {
		t.Fatalf("设置暂停失败: %v", err)
	}
	reordered, err := env.posts.ReorderImages(ctx, id, []string{"k1", "k2"}, 1, 0)
	if err != nil {
		t.Fatalf("暂停任务应允许重排/新增条目: %v", err)
	}
	content := append(append([]byte{}, jpegHeader...), []byte("paused-append")...)
	path := "/api/posts/" + strconv.Itoa(int(id)) + "/images?sort=2&key=k2&round=" + strconv.Itoa(reordered.UploadRound)
	rec := env.doRaw(t, http.MethodPost, path, "image/jpeg", content, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("暂停任务补传状态码 = %d，期望 200，响应: %s", rec.Code, rec.Body.String())
	}
	var size int64
	var status string
	if err := env.handle.QueryRowContext(ctx,
		`SELECT file_size, status FROM post_images WHERE post_id = ? AND item_key = 'k2'`, id).Scan(&size, &status); err != nil {
		t.Fatalf("读取新增条目失败: %v", err)
	}
	if size != int64(len(content)) || status != posts.ImageStatusUploaded {
		t.Fatalf("新增条目 size=%d status=%s", size, status)
	}
}
