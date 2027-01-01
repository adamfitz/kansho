package mangadex

import (
	"testing"
	"time"
)

func TestChapterDownloadHistoryFiltersAndDeduplicates(t *testing.T) {
	store := tempStore(t)
	if err := store.RecordChapterDownload("One Piece", "10"); err != nil {
		t.Fatalf("record first download: %v", err)
	}
	if err := store.RecordChapterDownload("one   piece", "10"); err != nil {
		t.Fatalf("record duplicate download: %v", err)
	}
	if err := store.RecordChapterDownload("One Piece", "9"); err != nil {
		t.Fatalf("record older chapter: %v", err)
	}

	now := time.Now().UTC().Unix()
	if _, err := store.conn.Exec(
		`UPDATE chapter_downloads SET downloaded_at = ? WHERE title_key = ? AND chapter_number = ?`,
		now-8*24*60*60, downloadTitleKey("One Piece"), "9",
	); err != nil {
		t.Fatalf("set older download time: %v", err)
	}

	titles, err := store.ListDownloadTitles()
	if err != nil {
		t.Fatalf("ListDownloadTitles: %v", err)
	}
	if len(titles) != 1 {
		t.Fatalf("download titles = %v, want one normalized title", titles)
	}

	recent, err := store.ListChapterDownloads(now-7*24*60*60, " ONE PIECE ")
	if err != nil {
		t.Fatalf("ListChapterDownloads for recent title: %v", err)
	}
	if len(recent) != 1 || recent[0].ChapterNumber != "10" {
		t.Fatalf("recent downloads = %+v, want chapter 10 only", recent)
	}

	all, err := store.ListChapterDownloads(0, "")
	if err != nil {
		t.Fatalf("ListChapterDownloads for all history: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("all downloads = %+v, want two unique chapters", all)
	}
	if all[0].DownloadedAt.Before(all[1].DownloadedAt) {
		t.Fatalf("downloads are not newest first: %+v", all)
	}
}

func TestRecordChapterDownloadRejectsEmptyFields(t *testing.T) {
	store := tempStore(t)
	for _, test := range []struct {
		title   string
		chapter string
	}{
		{title: "One Piece"},
		{chapter: "10"},
	} {
		if err := store.RecordChapterDownload(test.title, test.chapter); err == nil {
			t.Errorf("RecordChapterDownload(%q, %q) succeeded with an empty field", test.title, test.chapter)
		}
	}
}
