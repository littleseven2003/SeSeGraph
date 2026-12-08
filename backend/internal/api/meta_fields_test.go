package api

import (
	"strings"
	"testing"
)

// TestNormalizeDownloadURLAcceptsSafeLinks 覆盖普通网盘、磁力与自定义 scheme，
// 同时确认两端空白会被去掉。
func TestNormalizeDownloadURLAcceptsSafeLinks(t *testing.T) {
	cases := []string{
		"https://pan.baidu.com/s/1abcDEF",
		"http://example.com/file.zip?token=abc",
		"magnet:?xt=urn:btih:0123456789abcdef",
		"pikpak://drive/share/abc",
		"  https://www.aliyundrive.com/s/xyz  ",
	}
	for _, raw := range cases {
		value, problem := normalizeDownloadURL(raw)
		if problem != "" {
			t.Errorf("%q 应通过校验，实际 %q", raw, problem)
			continue
		}
		if value != strings.TrimSpace(raw) {
			t.Errorf("%q 规范化结果 = %q", raw, value)
		}
	}
	// 空值表示不填写，不是错误。
	if value, problem := normalizeDownloadURL("   "); value != "" || problem != "" {
		t.Errorf("空链接应返回空串且无错误，实际 %q/%q", value, problem)
	}
}

// TestNormalizeDownloadURLRejectsUnsafeLinks 覆盖脚本、内联数据、本地文件、空域名与超长链接。
func TestNormalizeDownloadURLRejectsUnsafeLinks(t *testing.T) {
	cases := map[string]string{
		"脚本协议":  "javascript:alert(1)",
		"内联数据":  "data:text/html;base64,PHNjcmlwdD4=",
		"本地文件":  "file:///etc/passwd",
		"缺少域名":  "https:///path",
		"缺少协议":  "pan.baidu.com/s/1abc",
		"控制字符":  "https://example.com/a\nb",
		"链接含空格": "https://example.com/a b",
		"过长链接":  "https://example.com/" + strings.Repeat("a", 2048),
	}
	for name, raw := range cases {
		if _, problem := normalizeDownloadURL(raw); problem == "" {
			t.Errorf("%s 应被拒绝：%q", name, raw)
		}
	}
}

// TestNormalizeProcessMethodTrimsAndLimits 验证单行与 100 字上限。
func TestNormalizeProcessMethodTrimsAndLimits(t *testing.T) {
	if value, problem := normalizeProcessMethod("  原图直出  "); value != "原图直出" || problem != "" {
		t.Errorf("处理方式 = %q/%q，期望去空白后通过", value, problem)
	}
	if value, problem := normalizeProcessMethod(""); value != "" || problem != "" {
		t.Errorf("空处理方式应通过，实际 %q/%q", value, problem)
	}
	if _, problem := normalizeProcessMethod("第一行\n第二行"); problem == "" {
		t.Error("多行处理方式应被拒绝")
	}
	if _, problem := normalizeProcessMethod(strings.Repeat("字", 101)); problem == "" {
		t.Error("超过 100 字的处理方式应被拒绝")
	}
}

// TestResolveMetaPatchKeepsOldValueWhenOmitted 验证 PATCH 语义：缺字段沿用旧值。
func TestResolveMetaPatchKeepsOldValueWhenOmitted(t *testing.T) {
	download, process, problem := resolveMetaPatch(nil, nil, "https://old.example.com/1", "旧处理")
	if problem != "" || download != "https://old.example.com/1" || process != "旧处理" {
		t.Fatalf("省略字段应保留旧值，实际 %q/%q/%q", download, process, problem)
	}
	empty := ""
	download, process, problem = resolveMetaPatch(&empty, &empty, "https://old.example.com/1", "旧处理")
	if problem != "" || download != "" || process != "" {
		t.Fatalf("显式空串应清空，实际 %q/%q/%q", download, process, problem)
	}
}
