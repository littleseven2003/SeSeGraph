package api

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// maxProcessMethodRunes 与作者名一致，处理方式只做单行短文本。
	maxProcessMethodRunes = 100
	// maxDownloadURLRunes 是下载链接的单行长度上限，网盘分享链接通常远小于此值。
	maxDownloadURLRunes = 2048
)

// uriSchemePattern 是 RFC 3986 的 scheme 语法：字母开头，后续可带数字与 + - .。
var uriSchemePattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*$`)

// unsafeSchemes 是明确不允许写入下载链接的 scheme：脚本、内联数据、本地文件等。
var unsafeSchemes = map[string]bool{
	"javascript":       true,
	"data":             true,
	"file":             true,
	"vbscript":         true,
	"about":            true,
	"blob":             true,
	"chrome":           true,
	"chrome-extension": true,
	"jar":              true,
}

// normalizeProcessMethod 去掉两端空白并校验单行与长度。
// 返回规范化后的值与中文错误文本；错误文本为空表示通过。
func normalizeProcessMethod(raw string) (string, string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", ""
	}
	if containsLineBreakOrControl(value) {
		return "", "处理方式只能是单行文本"
	}
	if utf8.RuneCountInString(value) > maxProcessMethodRunes {
		return "", "处理方式不超过 100 字"
	}
	return value, ""
}

// normalizeDownloadURL 去掉两端空白并校验长度、控制字符与 URI scheme。
// 支持 http、https、magnet 与常见网盘自定义 scheme；拒绝脚本、内联数据与本地文件协议。
func normalizeDownloadURL(raw string) (string, string) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", ""
	}
	if utf8.RuneCountInString(value) > maxDownloadURLRunes {
		return "", "下载链接不超过 2048 字"
	}
	if containsLineBreakOrControl(value) {
		return "", "下载链接只能是单行文本"
	}
	// 链接里出现空白通常意味着粘贴了多段内容或说明文字，直接拒绝比猜测更安全。
	if strings.IndexFunc(value, unicode.IsSpace) >= 0 {
		return "", "下载链接不能包含空白字符"
	}

	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" {
		return "", "下载链接需要以 http、https 或 magnet 等协议开头"
	}
	scheme := strings.ToLower(parsed.Scheme)
	if !uriSchemePattern.MatchString(parsed.Scheme) || unsafeSchemes[scheme] {
		return "", "下载链接的协议不受支持"
	}
	if scheme == "http" || scheme == "https" {
		if parsed.Host == "" {
			return "", "下载链接缺少有效域名"
		}
		return value, ""
	}
	// 自定义 scheme 至少要带一段内容，避免只剩「pikpak:」这类空链接。
	if parsed.Opaque == "" && parsed.Host == "" && parsed.Path == "" && parsed.RawQuery == "" {
		return "", "下载链接缺少内容"
	}
	return value, ""
}

// containsLineBreakOrControl 判断文本里是否有换行或其它控制字符。
func containsLineBreakOrControl(value string) bool {
	for _, char := range value {
		if char == '\n' || char == '\r' || char == '\t' {
			return true
		}
		if unicode.IsControl(char) {
			return true
		}
	}
	return false
}

// resolveMetaPatch 处理 PATCH 语义：指针为 nil 表示沿用原值，非 nil 才做规范化。
// 返回解析后的两个值与中文错误文本；错误文本为空表示通过。
func resolveMetaPatch(downloadURL, processMethod *string, currentDownload, currentProcess string) (string, string, string) {
	download, process := currentDownload, currentProcess
	if downloadURL != nil {
		value, problem := normalizeDownloadURL(*downloadURL)
		if problem != "" {
			return "", "", problem
		}
		download = value
	}
	if processMethod != nil {
		value, problem := normalizeProcessMethod(*processMethod)
		if problem != "" {
			return "", "", problem
		}
		process = value
	}
	return download, process, ""
}
