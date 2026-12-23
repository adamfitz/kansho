package sites

import (
	"os"
	"testing"
)

func TestParseManhwaReadChapters(t *testing.T) {
	html, err := os.ReadFile("../context/manhwaread.com_chapter_example.html")
	if err != nil {
		t.Fatal(err)
	}

	chapters, err := parseManhwaReadChapters(string(html))
	if err != nil {
		t.Fatal(err)
	}
	if chapters["ch001.cbz"] != "https://manhwaread.com/manhwa/childhood-friend-complex/chapter-01/" {
		t.Fatalf("unexpected chapter 1 URL: %q", chapters["ch001.cbz"])
	}
	if chapters["ch041x5.cbz"] != "https://manhwaread.com/manhwa/childhood-friend-complex/chapter-41x5-testimonials/" {
		t.Fatalf("unexpected x chapter URL: %q", chapters["ch041x5.cbz"])
	}
}

func TestParseManhwaReadImages(t *testing.T) {
	html, err := os.ReadFile("../context/manhwaread.com_chapter_images_example.html")
	if err != nil {
		t.Fatal(err)
	}

	images, err := parseManhwaReadImages(string(html))
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 39 {
		t.Fatalf("expected 39 images, got %d", len(images))
	}
	if images[0] != "https://manread.xyz/1776/72190/mr_001.jpg" {
		t.Fatalf("unexpected first image URL: %q", images[0])
	}
}
