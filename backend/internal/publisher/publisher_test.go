package publisher

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/littleseven2003/SeSeGraph/backend/internal/db"
	"github.com/littleseven2003/SeSeGraph/backend/internal/posts"
	"github.com/littleseven2003/SeSeGraph/backend/internal/telegraph"
)

// fakePages 记录页面调用并支持按次数注入失败。
type fakePages struct {
	mu           sync.Mutex
	createCalls  int
	editCalls    int
	failCreateAt int
	failEditAt   int
	onCreate     func()
	created      []telegraph.PageRequest
	edited       []telegraph.PageRequest
	editedPaths  []string
}

func (f *fakePages) CreatePage(_ context.Context, request telegraph.PageRequest) (telegraph.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls++
	if f.failCreateAt > 0 && f.createCalls == f.failCreateAt {
		return telegraph.Page{}, telegraph.ErrUpstream
	}
	f.created = append(f.created, request)
	if f.onCreate != nil {
		hook := f.onCreate
		f.onCreate = nil
		f.mu.Unlock()
		hook()
		f.mu.Lock()
	}
	path := fmt.Sprintf("Page-%d", f.createCalls)
	return telegraph.Page{Path: path, URL: "https://telegra.ph/" + path}, nil
}

func (f *fakePages) EditPage(_ context.Context, path string, request telegraph.PageRequest) (telegraph.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.editCalls++
	if f.failEditAt > 0 && f.editCalls == f.failEditAt {
		return telegraph.Page{}, telegraph.ErrUpstream
	}
	f.edited = append(f.edited, request)
	f.editedPaths = append(f.editedPaths, path)
	return telegraph.Page{Path: path, URL: "https://telegra.ph/" + path}, nil
}

func (f *fakePages) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.createCalls, f.editCalls
}

// resetCounts 清空调用记录，便于在发布完成后单独统计编辑。
func (f *fakePages) resetCounts() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createCalls = 0
	f.editCalls = 0
	f.edited = nil
	f.editedPaths = nil
}

func (f *fakePages) clearFailure() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failCreateAt = 0
}

// publishEnv 准备数据库、仓储与已完成的帖子。
type publishEnv struct {
	repo   *posts.Repository
	handle *sql.DB
	pub    *Publisher
	pages  *fakePages
	postID int64
}

func newPublishEnv(t *testing.T, images int, description string) *publishEnv {
	t.Helper()
	handle, err := db.Open(filepath.Join(t.TempDir(), "publish.db"))
	if err != nil {
		t.Fatalf("打开数据库失败: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	if err := db.Migrate(context.Background(), handle); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	repo := posts.NewRepository(handle)
	ctx := context.Background()
	keys := make([]string, images)
	for index := range keys {
		keys[index] = fmt.Sprintf("img-%d", index+1)
	}
	postID, err := repo.CreateWithImages(ctx, posts.Post{
		Title: "发布测试", Description: description, ImageCount: images, UploadMode: "photo",
	}, keys)
	if err != nil {
		t.Fatalf("创建帖子失败: %v", err)
	}
	for order := 1; order <= images; order++ {
		if _, err := repo.AttachImage(ctx, posts.Image{
			PostID: postID, SortOrder: order, ItemKey: fmt.Sprintf("img-%d", order), Status: posts.ImageStatusUploaded,
			MimeType: "image/jpeg", FileSize: 100, TempFilePath: "tmp/x.part",
		}); err != nil {
			t.Fatalf("保存图片失败: %v", err)
		}
	}
	list, err := repo.ListImages(ctx, postID)
	if err != nil {
		t.Fatalf("读取图片失败: %v", err)
	}
	for _, image := range list {
		if err := repo.MarkImageStored(ctx, image.ID, fmt.Sprintf("remote-%d", image.SortOrder), 1, "telegram"); err != nil {
			t.Fatalf("标记存图失败: %v", err)
		}
	}
	if err := repo.MarkPostFinished(ctx, postID, posts.StatusCompleted, ""); err != nil {
		t.Fatalf("标记完成失败: %v", err)
	}
	if err := repo.RequestPublish(ctx, postID); err != nil {
		t.Fatalf("请求发布失败: %v", err)
	}

	pages := &fakePages{}
	pub, err := New(Options{
		Repository: repo,
		Pages: func(context.Context) (PageAPI, error) {
			return pages, nil
		},
		PublicURL: "https://images.example.com",
		Logger:    log.New(io.Discard, "", 0),
		Sleep:     func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatalf("创建发布器失败: %v", err)
	}
	return &publishEnv{repo: repo, handle: handle, pub: pub, pages: pages, postID: postID}
}

func (e *publishEnv) publishedInfo(t *testing.T, postID int64) *posts.PublishInfo {
	t.Helper()
	info, err := e.repo.PublishInfo(context.Background(), postID)
	if err != nil {
		t.Fatalf("读取发布信息失败: %v", err)
	}
	return info
}

func TestPublisherSinglePage(t *testing.T) {
	env := newPublishEnv(t, 2, "第一段说明\n第二段说明")
	processed, err := env.pub.ProcessOnce(context.Background())
	if err != nil || !processed {
		t.Fatalf("处理结果 processed=%v err=%v", processed, err)
	}

	creates, edits := env.pages.counts()
	if creates != 1 || edits != 0 {
		t.Fatalf("创建 %d 次、编辑 %d 次，单页期望 1/0", creates, edits)
	}

	info := env.publishedInfo(t, 1)
	if info.State != posts.PublishPublished {
		t.Errorf("状态 = %q，期望 published", info.State)
	}
	if len(info.Paths) != 1 || len(info.Paths[0]) == 0 {
		t.Errorf("路径 = %v", info.Paths)
	}

	// 正文中的图片链接指向公开网关。
	content, err := telegraph.MarshalContent(env.pages.created[0].Content)
	if err != nil {
		t.Fatalf("序列化内容失败: %v", err)
	}
	if !strings.Contains(string(content), "https://images.example.com/i/") {
		t.Errorf("正文缺少图片网关链接: %s", content)
	}
}

func TestPublisherMultiPageMutualLinks(t *testing.T) {
	env := newPublishEnv(t, 400, "多页测试")
	processed, err := env.pub.ProcessOnce(context.Background())
	if err != nil || !processed {
		t.Fatalf("处理结果 processed=%v err=%v", processed, err)
	}

	creates, edits := env.pages.counts()
	if creates < 2 {
		t.Fatalf("创建页数 = %d，期望多页", creates)
	}
	if edits != creates {
		t.Errorf("编辑次数 = %d，期望与页数 %d 一致", edits, creates)
	}

	for index, content := range env.pages.edited {
		encoded, err := telegraph.MarshalContent(content.Content)
		if err != nil {
			t.Fatalf("序列化失败: %v", err)
		}
		if len(encoded) > telegraph.MaxPageContentBytes {
			t.Errorf("第 %d 页含导航共 %d 字节，超过上限", index+1, len(encoded))
		}
		if content.Title == "多页测试" && creates > 1 {
			t.Errorf("第 %d 页标题缺少分页标记: %q", index+1, content.Title)
		}
	}

	first, _ := telegraph.MarshalContent(env.pages.edited[0].Content)
	last, _ := telegraph.MarshalContent(env.pages.edited[len(env.pages.edited)-1].Content)
	if !strings.Contains(string(first), "下一页") || strings.Contains(string(first), "上一页") {
		t.Errorf("首页导航不符: %s", first)
	}
	if !strings.Contains(string(last), "上一页") || strings.Contains(string(last), "下一页") {
		t.Errorf("末页导航不符: %s", last)
	}
	if len(env.pages.edited) > 2 {
		middle, _ := telegraph.MarshalContent(env.pages.edited[1].Content)
		if !strings.Contains(string(middle), "上一页") || !strings.Contains(string(middle), "下一页") {
			t.Errorf("中间页应双向互链: %s", middle)
		}
	}
}

func TestPublisherRetriesReuseCreatedPages(t *testing.T) {
	env := newPublishEnv(t, 400, "重试测试")
	// 第 2 页创建失败，第一页路径应保留。
	env.pages.mu.Lock()
	env.pages.failCreateAt = 2
	env.pages.mu.Unlock()

	processed, err := env.pub.ProcessOnce(context.Background())
	if err == nil || !processed {
		t.Fatalf("首次发布应失败: processed=%v err=%v", processed, err)
	}
	info := env.publishedInfo(t, 1)
	if info.State != posts.PublishFailed {
		t.Errorf("状态 = %q，期望 failed", info.State)
	}
	if len(info.Paths) != 1 {
		t.Fatalf("失败后应保留 1 条路径，实际 %v", info.Paths)
	}
	firstPath := info.Paths[0]

	// 管理员重新确认发布，任务从 failed 回到队列。
	if err := env.repo.RequestPublish(context.Background(), 1); err != nil {
		t.Fatalf("重新请求发布失败: %v", err)
	}
	env.pages.clearFailure()
	if _, err := env.pub.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("重试发布失败: %v", err)
	}

	info = env.publishedInfo(t, 1)
	if info.State != posts.PublishPublished {
		t.Errorf("重试后状态 = %q，期望 published", info.State)
	}
	if info.Paths[0] != firstPath {
		t.Errorf("重试应复用首条路径: %s -> %s", firstPath, info.Paths[0])
	}

	// 首次 1 成功 + 1 失败 + 重试补齐其余页面；首条路径没有再次创建。
	creates, _ := env.pages.counts()
	if creates != len(info.Paths)+1 {
		t.Errorf("创建调用 %d 次，页数 %d，期望复用 1 条路径", creates, len(info.Paths))
	}
}

func TestPublisherSkipsWhenQueueEmpty(t *testing.T) {
	env := newPublishEnv(t, 1, "")
	if _, err := env.pub.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("首次处理失败: %v", err)
	}
	if err := env.repo.MarkPublished(context.Background(), 1, []string{"x"}, []string{"https://telegra.ph/x"}); err != nil {
		t.Fatalf("标记发布失败: %v", err)
	}
	processed, err := env.pub.ProcessOnce(context.Background())
	if err != nil || processed {
		t.Fatalf("空队列 processed=%v err=%v", processed, err)
	}
}

func TestBuildBodyUsesVideoNodeForMP4(t *testing.T) {
	nodes := buildBody("https://gallery.example.com", "", []posts.Image{
		{SortOrder: 1, ShortCode: "img12345", MimeType: "image/jpeg"},
		{SortOrder: 2, ShortCode: "vid12345", MimeType: posts.MimeVideoMP4},
	})
	if len(nodes) != 2 {
		t.Fatalf("节点数 = %d，期望 2", len(nodes))
	}
	if nodes[0].Children[0].(telegraph.Node).Tag != "img" {
		t.Errorf("静态图节点 = %+v", nodes[0].Children[0])
	}
	figure := nodes[1]
	if figure.Tag != "figure" {
		t.Fatalf("视频外层标签 = %q", figure.Tag)
	}
	video, ok := figure.Children[0].(telegraph.Node)
	if !ok || video.Tag != "video" {
		t.Fatalf("视频节点 = %+v", figure.Children[0])
	}
	if want := "https://gallery.example.com/i/vid12345"; video.Attrs["src"] != want {
		t.Errorf("视频 src = %q，期望 %q", video.Attrs["src"], want)
	}
	link, ok := figure.Children[2].(telegraph.Node)
	if !ok || link.Tag != "a" || link.Attrs["href"] != "https://gallery.example.com/i/vid12345" {
		t.Errorf("备用链接 = %+v", figure.Children[2])
	}
}

// TestPublisherSlugModeRestoresTitle 验证无中文模式下先用短码建页，随后改回真实标题。
func TestPublisherSlugModeRestoresTitle(t *testing.T) {
	env := newPublishEnv(t, 2, "说明")
	if err := env.repo.FreezePublishPath(context.Background(), 1, "slug", "abcd123456"); err != nil {
		t.Fatalf("冻结链接方式失败: %v", err)
	}

	processed, err := env.pub.ProcessOnce(context.Background())
	if err != nil || !processed {
		t.Fatalf("处理结果 processed=%v err=%v", processed, err)
	}

	creates, edits := env.pages.counts()
	if creates != 1 || edits != 1 {
		t.Fatalf("创建 %d 次、编辑 %d 次，单页无中文模式期望 1/1", creates, edits)
	}
	if got := env.pages.created[0].Title; got != "abcd123456" {
		t.Errorf("建页标题 = %q，期望短码", got)
	}
	if got := env.pages.edited[0].Title; got != "发布测试" {
		t.Errorf("还原标题 = %q，期望真实标题", got)
	}
	if path := env.pages.editedPaths[0]; !strings.HasPrefix(path, "Page-") {
		t.Errorf("编辑路径 = %q，应沿用建页返回的路径", path)
	}
}

// TestPublisherSlugModeMultiPageSuffix 验证多页短码带页序，还原后标题带分页标记。
func TestPublisherSlugModeMultiPageSuffix(t *testing.T) {
	env := newPublishEnv(t, 400, "多页说明")
	if err := env.repo.FreezePublishPath(context.Background(), 1, "slug", "page123456"); err != nil {
		t.Fatalf("冻结链接方式失败: %v", err)
	}
	if _, err := env.pub.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("发布失败: %v", err)
	}

	if len(env.pages.created) < 2 {
		t.Fatalf("创建页数 = %d，期望多页", len(env.pages.created))
	}
	if got := env.pages.created[0].Title; got != "page123456" {
		t.Errorf("首页建页标题 = %q", got)
	}
	if got := env.pages.created[1].Title; got != "page123456-2" {
		t.Errorf("第二页建页标题 = %q", got)
	}
	if got := env.pages.edited[0].Title; !strings.HasPrefix(got, "发布测试") {
		t.Errorf("还原标题 = %q，期望真实标题", got)
	}
}

// TestPublisherCoverLeadsFirstImage 验证封面媒体被提到正文第一项，编号按展示顺序。
func TestPublisherCoverLeadsFirstImage(t *testing.T) {
	env := newPublishEnv(t, 3, "封面顺序")
	if err := env.repo.SetCoverSelection(context.Background(), 1, 3, ""); err != nil {
		t.Fatalf("设置封面失败: %v", err)
	}
	if _, err := env.pub.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("发布失败: %v", err)
	}

	images, err := env.repo.ListImages(context.Background(), 1)
	if err != nil {
		t.Fatalf("读取图片失败: %v", err)
	}
	coverCode := ""
	for _, image := range images {
		if image.SortOrder == 3 {
			coverCode = image.ShortCode
		}
	}
	content, err := telegraph.MarshalContent(env.pages.created[0].Content)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	text := string(content)
	firstImage := strings.Index(text, "/i/")
	coverAt := strings.Index(text, "/i/"+coverCode)
	if coverAt < 0 || firstImage != coverAt {
		t.Errorf("封面未排在第一张: first=%d cover=%d", firstImage, coverAt)
	}
	if !strings.Contains(text, "第 1 张") {
		t.Errorf("封面编号应按展示顺序从 1 开始: %s", text)
	}
}

// TestPublisherPausesBetweenPages 验证发布中途暂停后放回待发布，恢复后复用已建页面。
func TestPublisherPausesBetweenPages(t *testing.T) {
	env := newPublishEnv(t, 400, "暂停发布")
	env.pages.mu.Lock()
	env.pages.onCreate = func() {
		if err := env.repo.Pause(context.Background(), 1); err != nil {
			t.Errorf("暂停失败: %v", err)
		}
	}
	env.pages.mu.Unlock()

	processed, err := env.pub.ProcessOnce(context.Background())
	if err != nil || !processed {
		t.Fatalf("暂停发布返回 processed=%v err=%v", processed, err)
	}
	info := env.publishedInfo(t, 1)
	if info.State != posts.PublishPending {
		t.Fatalf("暂停后发布状态 = %q，期望 pending", info.State)
	}
	if len(info.Paths) != 1 {
		t.Fatalf("暂停后已建页面 = %d，期望保留 1 条", len(info.Paths))
	}
	firstPath := info.Paths[0]

	if err := env.repo.Resume(context.Background(), 1); err != nil {
		t.Fatalf("恢复失败: %v", err)
	}
	if _, err := env.pub.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("恢复后发布失败: %v", err)
	}
	info = env.publishedInfo(t, 1)
	if info.State != posts.PublishPublished {
		t.Errorf("恢复后状态 = %q，期望 published", info.State)
	}
	if info.Paths[0] != firstPath {
		t.Errorf("恢复后首条路径变化: %s -> %s", firstPath, info.Paths[0])
	}
}

// TestBuildBodyWithMetaAddsMetaArea 验证非空处理方式与下载链接进入正文元信息区域。
func TestBuildBodyWithMetaAddsMetaArea(t *testing.T) {
	nodes := buildBodyWithMeta("https://images.example.com", "说明", "https://pan.example.com/s/abc", "原图直出",
		[]posts.Image{{SortOrder: 1, ShortCode: "img12345", MimeType: "image/jpeg"}})
	if len(nodes) != 4 {
		t.Fatalf("节点数 = %d，期望 4", len(nodes))
	}
	if !containsText(nodes, "处理方式：原图直出") {
		t.Error("缺少处理方式段落")
	}
	href := findHrefIn(nodes)
	if href != "https://pan.example.com/s/abc" {
		t.Errorf("下载链接 href = %q", href)
	}
}

// TestBuildBodyWithMetaHidesUnsafeHref 验证脚本协议不会变成可点击链接。
func TestBuildBodyWithMetaHidesUnsafeHref(t *testing.T) {
	nodes := buildBodyWithMeta("https://images.example.com", "", "javascript:alert(1)", "",
		[]posts.Image{{SortOrder: 1, ShortCode: "img12345", MimeType: "image/jpeg"}})
	if href := findHrefIn(nodes); href != "" {
		t.Errorf("不安全 scheme 不应生成链接，实际 href = %q", href)
	}
	if !containsText(nodes, "javascript:alert(1)") {
		t.Error("不安全链接应以纯文本保留说明")
	}
}

// findHrefIn 递归查找正文里的第一个链接地址。
func findHrefIn(nodes []telegraph.Node) string {
	for _, node := range nodes {
		if node.Tag == "a" && node.Attrs != nil && node.Attrs["href"] != "" {
			return node.Attrs["href"]
		}
		for _, child := range node.Children {
			if nested, ok := child.(telegraph.Node); ok {
				if href := findHrefIn([]telegraph.Node{nested}); href != "" {
					return href
				}
			}
		}
	}
	return ""
}

// TestPublisherWritesMetaFieldsToBody 验证发布时从库里读到字段并写入首屏正文。
func TestPublisherWritesMetaFieldsToBody(t *testing.T) {
	env := newPublishEnv(t, 1, "说明")
	if _, err := env.handle.ExecContext(context.Background(),
		`UPDATE posts SET download_url = ?, process_method = ? WHERE id = ?`,
		"https://pan.example.com/s/abc", "原图直出", env.postID); err != nil {
		t.Fatalf("写入元信息失败: %v", err)
	}
	if _, err := env.pub.ProcessOnce(context.Background()); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if len(env.pages.created) != 1 {
		t.Fatalf("创建页数 = %d，期望 1", len(env.pages.created))
	}
	content := env.pages.created[0].Content
	if !containsText(content, "处理方式：原图直出") {
		t.Error("正文缺少处理方式")
	}
	if href := findHrefIn(content); href != "https://pan.example.com/s/abc" {
		t.Errorf("正文下载链接 href = %q", href)
	}
}
