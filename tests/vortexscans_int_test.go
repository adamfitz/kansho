//go:build integration

package integration

import (
	"context"
	"log"
	"strings"
	"testing"
	"time"

	"kansho/downloader"
	"kansho/sites"
)

func Test_VortexScans_Chapters_And_Images(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	site := &sites.VortexscansSite{}
	const mangaURL = "https://vortexscans.org/series/the-back-alley-mages-return"

	chapterMap, err := downloader.FetchChapterURLs(ctx, mangaURL, site)
	if err != nil {
		t.Fatalf("Failed to extract chapter list: %v", err)
	}
	if len(chapterMap) == 0 {
		t.Fatalf("Chapter list is empty")
	}
	log.Printf("[TEST] Found %d chapters", len(chapterMap))

	chapterKeys := MapKeys(chapterMap)
	randomChapterFilename := PickRandom(chapterKeys)
	randomChapterURL := chapterMap[randomChapterFilename]
	log.Printf("[TEST] Selected random chapter: %s -> %s", randomChapterFilename, randomChapterURL)

	images, err := downloader.FetchChapterImages(ctx, randomChapterURL, site)
	if err != nil {
		t.Fatalf("Failed to extract chapter images: %v", err)
	}
	if len(images) == 0 {
		t.Fatalf("No images found")
	}
	for _, img := range images {
		if !strings.Contains(img, "storage.vortexscans.org") {
			t.Fatalf("Invalid image URL: %s", img)
		}
	}
	log.Printf("[TEST] SUCCESS — VortexScans scraper is working")
}
