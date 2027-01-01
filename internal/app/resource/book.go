package resource

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/voocel/ainovel-cli/internal/domain/model"
)

const DefaultSegmentRunes = 12000

var bookHeading = regexp.MustCompile(`(?i)^(?:#{1,6}\s*)?(?:第[ \t　]*[0-9０-９〇零一二三四五六七八九十百千万两]+[ \t　]*[章回节集]|chapter\s+(?:[0-9]+|[ivxlcdm]+)\b|(?:序章|楔子|尾声|终章)(?:[ \t　:：]|$))`)

func readMaterial(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读取拆书材料: %w", err)
	}
	content, err := model.NormalizePackText(string(data))
	if err != nil || strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("材料 %q 需要非空的 UTF-8 文本: %w", path, model.ErrInvalid)
	}
	return content, nil
}

// ScanBook 仅在本地分章。标题前的书名、题记等和首章一起送审，保留原始行号。
func ScanBook(path string, segmentRunes int) (model.PackBook, error) {
	var book model.PackBook
	if segmentRunes < 0 {
		return book, fmt.Errorf("分段字数不能为负数: %w", model.ErrInvalid)
	}
	content, err := readMaterial(path)
	if err != nil {
		return book, err
	}
	start, line, first := 0, 1, 1
	heading := ""
	add := func(end int) {
		chapter := max(1, book.Headings)
		book.Sections = append(book.Sections, splitChapter(content[start:end], heading, chapter, first, segmentRunes)...)
	}
	offset := 0
	for row := range strings.Lines(content) {
		title := strings.TrimSpace(row)
		if bookHeading.MatchString(title) {
			if book.Headings > 0 {
				add(offset)
				start, first = offset, line
			}
			book.Headings++
			heading = title
		}
		offset += len(row)
		line++
	}
	add(len(content))
	return book, nil
}

func splitChapter(text, heading string, chapter, line, size int) []model.PackSection {
	var sections []model.PackSection
	rest := []rune(text)
	column := 1
	for len(rest) > 0 {
		end := len(rest)
		if size > 0 && end > size {
			end = size
			// 优先在后半段的段落或句末断开，极长单行也按字符完整保留。
			for i := size - 1; i >= size/2; i-- {
				if strings.ContainsRune("\n。！？!?", rest[i]) {
					end = i + 1
					break
				}
			}
		}
		body := string(rest[:end])
		if strings.TrimSpace(body) != "" {
			sections = append(sections, model.PackSection{Chapter: chapter, Heading: heading, Part: len(sections) + 1,
				Line: line, Column: column, Runes: end, Text: body})
		}
		for _, r := range rest[:end] {
			if r == '\n' {
				line++
				column = 1
			} else {
				column++
			}
		}
		rest = rest[end:]
	}
	return sections
}
