package docexamples

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExtractReadsFencedBlocksWithContext(t *testing.T) {
	root := t.TempDir()
	first := "# 📚 Title\r\n\r\n## 🛠️ Build\r\n\r\n```dockerfile\r\nFROM freebsd:14.5-RELEASE\r\n```\r\n\r\n" +
		"```sh\r\nhp build -t demo:latest .\r\n```\r\n"
	if err := os.WriteFile(filepath.Join(root, "one.md"), []byte(first), 0o644); err != nil {
		t.Fatal(err)
	}
	second := "## Other\n\n```text\nplain\n```\n"
	if err := os.WriteFile(filepath.Join(root, "two.md"), []byte(second), 0o644); err != nil {
		t.Fatal(err)
	}

	blocks, err := Extract(root, "one.md", "two.md")
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(blocks) != 3 {
		t.Fatalf("blocks = %+v", blocks)
	}
	if blocks[0].File != "one.md" || blocks[0].Line != 5 || blocks[0].Language != "dockerfile" ||
		blocks[0].Heading != "🛠️ Build" || blocks[0].Content != "FROM freebsd:14.5-RELEASE\n" {
		t.Errorf("first block = %+v", blocks[0])
	}
	if blocks[1].Line != 9 || blocks[1].Language != "sh" || blocks[1].Heading != "🛠️ Build" ||
		blocks[1].Content != "hp build -t demo:latest .\n" {
		t.Errorf("second block = %+v", blocks[1])
	}
	if blocks[2].File != "two.md" || blocks[2].Line != 3 || blocks[2].Language != "text" ||
		blocks[2].Heading != "Other" || blocks[2].Content != "plain\n" {
		t.Errorf("third block = %+v", blocks[2])
	}
}

func TestExtractReportsReadAndFenceErrors(t *testing.T) {
	root := t.TempDir()
	if _, err := Extract(root, "missing.md"); err == nil || !strings.Contains(err.Error(), "reading missing.md") {
		t.Fatalf("missing file error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "open.md"), []byte("```sh\nhp ps\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Extract(root, "open.md"); err == nil ||
		!strings.Contains(err.Error(), "open.md:1: unclosed code block") {
		t.Fatalf("unclosed fence error = %v", err)
	}
}
