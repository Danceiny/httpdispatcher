package apimeta

import (
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"
)

// SourceError says why the comments of a method could not be taken from its source
// file: the file cannot be read (Err is the read error), or the recorded line is
// past the end of the file (Total is the number of lines it has), which is what a
// binary built from one version of the source and run beside another looks like.
type SourceError struct {
	File  string
	Line  int
	Total int
	Err   error
}

func (e *SourceError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("source file unreadable, file=%s, line=%d: %v", e.File, e.Line, e.Err)
	}
	return fmt.Sprintf("line out of range (likely source/binary drift), file=%s, line=%d, total=%d", e.File, e.Line, e.Total)
}

func (e *SourceError) Unwrap() error { return e.Err }

// ExtractMethodComments is ExtractMethodCommentsByFineAndLine for a caller that
// must know when it found nothing because it could not look: it returns a
// *SourceError instead of warning and answering nil. A method with no comments is
// an empty list and no error.
func ExtractMethodComments(file string, line int) ([]string, error) {
	srcBytes, err := os.ReadFile(file)
	if err != nil {
		return nil, &SourceError{File: file, Line: line, Err: err}
	}
	lines := strings.Split(string(srcBytes), "\n")
	if line > len(lines) || line < 1 {
		return nil, &SourceError{File: file, Line: line, Total: len(lines)}
	}
	return commentsAbove(lines, line), nil
}

// ExtractMethodCommentsByFineAndLine 从源文件提取方法前的注释
//
// 注意：行号来自 runtime.FuncForPC().FileLine()，是编译期嵌入到二进制中的。
// 当部署环境的源文件与编译时不同（例如源码更新但二进制未重新构建），
// 或二进制部署时未携带源码时，文件读取或行号检查会失败。
// 这些情况下函数会返回 nil，调用方会回退到默认元数据，不会影响服务功能。
// 因此这里使用 Warn 级别，避免误报为系统错误并触发 Sentry 告警。
func ExtractMethodCommentsByFineAndLine(file string, line int) []string {
	// 1. 读取源文件
	srcBytes, err := os.ReadFile(file)
	if err != nil {
		warnf("ExtractMethodCommentsByFineAndLine: source file unreadable, file=%s, line=%d, err=%v", file, line, err)
		return nil
	}

	// 2. 按行分割源码
	lines := strings.Split(string(srcBytes), "\n")
	if line > len(lines) || line < 1 {
		warnf("ExtractMethodCommentsByFineAndLine: line out of range (likely source/binary drift), file=%s, line=%d, total=%d", file, line, len(lines))
		return nil
	}

	// 临时调试：打印方法行内容（已禁用）
	//log.Info("ExtractMethodCommentsByFineAndLine: file=%s, line=%d, content=%s", file, line, strings.TrimSpace(lines[line-1]))

	return commentsAbove(lines, line)
}

// commentsAbove collects the comment block that documents the function at line
// (1-based) of lines.
func commentsAbove(lines []string, line int) []string {
	// 3. 向上查找注释块（支持单行注释和多行注释）
	// 两种情况（修复首方法注释错关联 bug，2026-08-31）：
	//   情况 A：line-2 已经是注释行 —— 函数声明的 godoc 块紧邻，直接进入
	//           收集模式，遇空行/非注释即停（godoc 块内无真空行，防止跨越
	//           空行串到上一个方法的注释块）。
	//   情况 B：line-2 是代码（runtime.FuncForPC 返回了函数体首行而非声明
	//           行）—— 向上找最近的 func 定义行，再从其上一行开始收集。
	// 旧实现的缺陷：Case A 时不加区分地继续向上找 func，穿过空行后把上
	// 一个方法（如 Service.Name()）的声明行当作当前方法的定义，导致当前
	// 方法的 @path/@permission 等标签全部丢失、被错关联到上一个方法。
	var comments []string
	startLine := line - 2 // line是行号（从1开始），lines是索引（从0开始），所以line-2对应上一行

	if startLine >= 0 {
		first := strings.TrimSpace(lines[startLine])
		isComment := strings.HasPrefix(first, "//") || strings.HasPrefix(first, "/*")
		if !isComment {
			// 情况 B：向上找函数定义行
			for i := startLine; i >= 0; i-- {
				trimmed := strings.TrimSpace(lines[i])
				if strings.HasPrefix(trimmed, "func ") {
					startLine = i - 1 // 从函数定义的上一行开始找注释
					break
				}
				// 遇到空行或其他非注释行，说明已越过函数区域
				if trimmed != "" && !strings.HasPrefix(trimmed, "//") && !strings.HasPrefix(trimmed, "/*") {
					break
				}
			}
		}
	}

	// 从函数定义前一行开始向上收集注释
	for i := startLine; i >= 0; i-- {
		currentLine := strings.TrimSpace(lines[i])

		// 遇到非注释行则终止
		if !strings.HasPrefix(currentLine, "//") && !strings.HasPrefix(currentLine, "/*") {
			break
		}

		// 清理注释标记
		currentLine = strings.TrimPrefix(currentLine, "//")
		currentLine = strings.TrimPrefix(currentLine, "/*")
		currentLine = strings.TrimSuffix(currentLine, "*/")
		comments = append([]string{strings.TrimSpace(currentLine)}, comments...)
	}

	//log.Info("ExtractMethodCommentsByFineAndLine: extracted comments=%v", comments)

	return comments
}

// GetMethodSourceLocation 获取方法在源码中的位置
func GetMethodSourceLocation(method reflect.Method) (file string, line int) {
	pc := method.Func.Pointer()
	if pc == 0 {
		return "", 0
	}

	f := runtime.FuncForPC(pc)
	if f == nil {
		return "", 0
	}

	file, line = f.FileLine(pc)
	return file, line
}
