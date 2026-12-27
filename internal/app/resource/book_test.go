package resource

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "book.txt")
	if err := os.WriteFile(path, []byte("\ufeff题记\r\n# Chapter II\r\n风起。\r\n第三章 云\r\n雨落。"), 0o600); err != nil {
		t.Fatal(err)
	}
	book, err := ScanBook(path, 0)
	if err != nil || book.Headings != 2 || len(book.Sections) != 2 || book.Sections[1].Line != 4 ||
		book.Sections[0].Text != "题记\n# Chapter II\n风起。\n" {
		t.Fatalf("chapters: %+v, %v", book, err)
	}
	if err := os.WriteFile(path, []byte("甲🌙乙。丙丁戊己庚辛壬\n癸"), 0o600); err != nil {
		t.Fatal(err)
	}
	book, err = ScanBook(path, 5)
	if err != nil || book.Headings != 0 || len(book.Sections) != 3 {
		t.Fatalf("no headings: %+v, %v", book, err)
	}
	parts := book.Sections
	if parts[0].Text != "甲🌙乙。" || parts[1].Text != "丙丁戊己庚" || parts[1].Column != 5 ||
		parts[2].Text != "辛壬\n癸" || parts[2].Column != 10 {
		t.Fatalf("segments: %+v", parts)
	}
}
