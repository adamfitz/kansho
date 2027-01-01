package ui

import (
	"bytes"
	"encoding/csv"
	"testing"
	"time"

	"kansho/mangadex"
)

func TestWriteDownloadHistoryCSV(t *testing.T) {
	var output bytes.Buffer
	rows := []mangadex.ChapterDownload{{
		Title:         "One Piece, Part 2",
		ChapterNumber: "10.5",
		DownloadedAt:  time.Date(2027, time.January, 2, 1, 2, 3, 0, time.UTC),
	}}
	if err := writeDownloadHistoryCSV(&output, rows); err != nil {
		t.Fatalf("writeDownloadHistoryCSV: %v", err)
	}

	records, err := csv.NewReader(&output).ReadAll()
	if err != nil {
		t.Fatalf("read exported CSV: %v", err)
	}
	want := [][]string{
		{"title", "chapter_number", "downloaded_at"},
		{"One Piece, Part 2", "10.5", "2027-01-02T01:02:03Z"},
	}
	if len(records) != len(want) {
		t.Fatalf("CSV records = %v, want %v", records, want)
	}
	for i := range want {
		if len(records[i]) != len(want[i]) {
			t.Fatalf("CSV record %d = %v, want %v", i, records[i], want[i])
		}
		for j := range want[i] {
			if records[i][j] != want[i][j] {
				t.Fatalf("CSV record %d field %d = %q, want %q", i, j, records[i][j], want[i][j])
			}
		}
	}
}

func TestDownloadPeriodSince(t *testing.T) {
	for _, test := range []struct {
		period string
		days   int64
	}{
		{period: historyPeriodDay, days: 1},
		{period: historyPeriod7Days, days: 7},
		{period: historyPeriod30Days, days: 30},
	} {
		before := time.Now().UTC().Unix()
		got := downloadPeriodSince(test.period)
		after := time.Now().UTC().Unix()
		min := before - test.days*24*60*60
		max := after - test.days*24*60*60
		if got < min || got > max {
			t.Errorf("downloadPeriodSince(%q) = %d, want between %d and %d", test.period, got, min, max)
		}
	}
	if got := downloadPeriodSince(historyPeriodAll); got != 0 {
		t.Errorf("downloadPeriodSince(%q) = %d, want 0", historyPeriodAll, got)
	}
}
