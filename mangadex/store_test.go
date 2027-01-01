package mangadex

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kansho/models"
	"kansho/preferences"
)

func tempStore(t *testing.T) *Store {
	t.Helper()
	store, err := OpenPath(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open temp store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

func sampleInfo() *MangaInfo {
	year := 1997
	return &MangaInfo{
		ID:                     "a96676e5-8ae2-425e-b549-7f15dd34a6d8",
		Title:                  map[string]string{"en": "One Piece", "ja": "ワンピース"},
		AltTitles:              []map[string]string{{"ja": "ワンピース"}, {"en": "Wan Pīsu"}},
		OriginalLanguage:       "ja",
		Description:            map[string]string{"en": "Pirate adventure.", "fr": "Aventure de pirates."},
		Status:                 "ongoing",
		PublicationDemographic: "shounen",
		Year:                   &year,
		ContentRating:          "safe",
		Tags:                   []TagInfo{{ID: "t1", Name: map[string]string{"en": "Action"}}},
		Author:                 "Eiichiro Oda",
		Artist:                 "Eiichiro Oda",
		CoverURL:               "https://uploads.mangadex.org/covers/a96676e5/cover.512.jpg",
		URL:                    "https://mangadex.org/title/a96676e5-8ae2-425e-b549-7f15dd34a6d8",
	}
}

func TestUpsertAndLookupByID(t *testing.T) {
	store := tempStore(t)

	if err := store.Upsert(sampleInfo()); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	got, err := store.LookupByID(sampleInfo().ID)
	if err != nil {
		t.Fatalf("LookupByID: %v", err)
	}
	if got == nil {
		t.Fatal("expected record, got nil")
	}
	if got.Title["en"] != "One Piece" {
		t.Errorf("title en = %q, want %q", got.Title["en"], "One Piece")
	}
	if got.Description["fr"] != "Aventure de pirates." {
		t.Errorf("description fr = %q, want %q", got.Description["fr"], "Aventure de pirates.")
	}
	if got.Author != "Eiichiro Oda" {
		t.Errorf("author = %q, want %q", got.Author, "Eiichiro Oda")
	}
	if got.Year == nil || *got.Year != 1997 {
		t.Errorf("year = %v, want 1997", got.Year)
	}
	if got.EnglishTitle() != "One Piece" {
		t.Errorf("EnglishTitle() = %q", got.EnglishTitle())
	}
}

func TestManualMetadataDoesNotChangeMangaDexRecords(t *testing.T) {
	store := tempStore(t)
	mangaDexInfo := sampleInfo()
	if err := store.Upsert(mangaDexInfo); err != nil {
		t.Fatalf("Upsert MangaDex metadata: %v", err)
	}

	manualInfo := &MangaInfo{
		ID:          mangaDexInfo.ID,
		Title:       map[string]string{"en": "Manual title"},
		Description: map[string]string{"en": "Manual synopsis"},
	}
	if err := store.UpsertManualMetadata("bookmark-key", manualInfo); err != nil {
		t.Fatalf("UpsertManualMetadata: %v", err)
	}
	gotManual, err := store.LookupManualMetadata("bookmark-key")
	if err != nil {
		t.Fatalf("LookupManualMetadata: %v", err)
	}
	if gotManual == nil || gotManual.ID != "" || gotManual.Title["en"] != "Manual title" ||
		gotManual.Description["en"] != "Manual synopsis" {
		t.Fatalf("manual metadata = %+v, want saved metadata without a MangaDex ID", gotManual)
	}

	gotMangaDex, err := store.LookupByID(mangaDexInfo.ID)
	if err != nil {
		t.Fatalf("LookupByID: %v", err)
	}
	if gotMangaDex == nil || gotMangaDex.Title["en"] != "One Piece" {
		t.Fatalf("MangaDex record changed: %+v", gotMangaDex)
	}

	if err := store.DeleteManualMetadata("bookmark-key"); err != nil {
		t.Fatalf("DeleteManualMetadata: %v", err)
	}
	gotManual, err = store.LookupManualMetadata("bookmark-key")
	if err != nil || gotManual != nil {
		t.Fatalf("manual metadata after delete = %+v, err=%v; want nil", gotManual, err)
	}
}

func TestListCoverCache(t *testing.T) {
	store := tempStore(t)
	info := sampleInfo()
	if err := store.Upsert(info); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	uncachedInfo := &MangaInfo{ID: "uncached-cover", Title: map[string]string{"en": "Uncached Manga"}, CoverURL: "https://example.com/uncached.jpg"}
	if err := store.Upsert(uncachedInfo); err != nil {
		t.Fatalf("Upsert uncached title: %v", err)
	}
	missingURLInfo := &MangaInfo{ID: "missing-cover-url", Title: map[string]string{"ja": "題名のないカバー"}}
	if err := store.Upsert(missingURLInfo); err != nil {
		t.Fatalf("Upsert title without cover URL: %v", err)
	}
	coverBytes := []byte("jpeg data")
	if err := store.SetCoverCache(info.ID, coverBytes, info.CoverURL); err != nil {
		t.Fatalf("SetCoverCache: %v", err)
	}

	covers, err := store.ListCoverCache()
	if err != nil {
		t.Fatalf("ListCoverCache: %v", err)
	}
	if len(covers) != 3 {
		t.Fatalf("ListCoverCache returned %d covers, want 3", len(covers))
	}
	var cached, uncached *CachedCover
	var missingURL *CachedCover
	for i := range covers {
		switch covers[i].MangaID {
		case info.ID:
			cached = &covers[i]
		case uncachedInfo.ID:
			uncached = &covers[i]
		case missingURLInfo.ID:
			missingURL = &covers[i]
		}
	}
	if cached == nil || cached.Title != "One Piece" || string(cached.JPEG) != string(coverBytes) {
		t.Errorf("ListCoverCache cached cover = %+v, want the cached One Piece JPEG", cached)
	}
	if uncached == nil || uncached.Title != "Uncached Manga" || uncached.CoverURL != uncachedInfo.CoverURL || len(uncached.JPEG) != 0 {
		t.Errorf("ListCoverCache uncached cover = %+v, want metadata with no JPEG", uncached)
	}
	if missingURL == nil || missingURL.Title != "題名のないカバー" || missingURL.CoverURL != "" || len(missingURL.JPEG) != 0 {
		t.Errorf("ListCoverCache missing-URL title = %+v, want metadata with no URL or JPEG", missingURL)
	}
}

func TestStoredCoverTitlePrefersEnglishOverPrimary(t *testing.T) {
	got := storedCoverTitle("Selected English title", `{"ja":"日本語タイトル","en":"English title"}`, `[{"en":"Alternate English title"}]`)
	if got != "English title" {
		t.Fatalf("storedCoverTitle() = %q, want English title", got)
	}

	got = storedCoverTitle("Selected primary title", `{"ja":"日本語タイトル"}`, `[]`)
	if got != "Selected primary title" {
		t.Fatalf("storedCoverTitle() fallback = %q, want primary title", got)
	}
}

func TestEnglishTitleCandidatesIncludeAlternates(t *testing.T) {
	info := &MangaInfo{
		Title: map[string]string{"ko": "Jeoldae Gunrim"},
		AltTitles: []map[string]string{
			{"en": "Absolute Dominion"},
			{"en": "Absolute Rule"},
			{"en": "Absolute Dominion"},
		},
	}

	want := []string{"Absolute Dominion", "Absolute Rule"}
	got := info.EnglishTitleCandidates()
	if len(got) != len(want) {
		t.Fatalf("EnglishTitleCandidates() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("EnglishTitleCandidates() = %v, want %v", got, want)
		}
	}
	if got := info.PrimaryEnglishTitle(); got != "" {
		t.Fatalf("unresolved PrimaryEnglishTitle() = %q, want empty", got)
	}
}

func TestSelectedEnglishTitlePersistsAcrossUpsert(t *testing.T) {
	store := tempStore(t)
	info := &MangaInfo{
		ID:        "english-title-selection",
		Title:     map[string]string{"ko": "Jeoldae Gunrim"},
		AltTitles: []map[string]string{{"en": "Absolute Dominion"}, {"en": "Absolute Rule"}},
	}
	if err := store.Upsert(info); err != nil {
		t.Fatalf("initial Upsert: %v", err)
	}

	info.SelectedEnglishTitle = "Absolute Rule"
	if err := store.Upsert(info); err != nil {
		t.Fatalf("store selected title: %v", err)
	}

	refreshed := &MangaInfo{
		ID:        info.ID,
		Title:     map[string]string{"ko": "Jeoldae Gunrim"},
		AltTitles: []map[string]string{{"en": "Absolute Dominion"}, {"en": "Absolute Rule"}},
	}
	if err := store.Upsert(refreshed); err != nil {
		t.Fatalf("refresh Upsert: %v", err)
	}

	got, err := store.LookupByID(info.ID)
	if err != nil {
		t.Fatalf("LookupByID: %v", err)
	}
	if got.SelectedEnglishTitle != "Absolute Rule" || got.PrimaryEnglishTitle() != "Absolute Rule" {
		t.Fatalf("saved title = %q, resolved title = %q; want Absolute Rule", got.SelectedEnglishTitle, got.PrimaryEnglishTitle())
	}
}

func TestSelectedFallbackTitlePersistsWithoutEnglishTitles(t *testing.T) {
	store := tempStore(t)
	info := &MangaInfo{
		ID:                   "fallback-title",
		Title:                map[string]string{"ko": "Jeoldae Gunrim"},
		SelectedEnglishTitle: "Bookmark title",
	}
	if err := store.Upsert(info); err != nil {
		t.Fatalf("Upsert fallback title: %v", err)
	}

	got, err := store.LookupByID(info.ID)
	if err != nil {
		t.Fatalf("LookupByID: %v", err)
	}
	if got.SelectedEnglishTitle != "Bookmark title" || got.PrimaryEnglishTitle() != "Bookmark title" {
		t.Fatalf("stored fallback = %q, resolved title = %q; want Bookmark title", got.SelectedEnglishTitle, got.PrimaryEnglishTitle())
	}

	refreshed := &MangaInfo{ID: info.ID, Title: map[string]string{"ko": "Jeoldae Gunrim"}}
	if err := store.Upsert(refreshed); err != nil {
		t.Fatalf("refresh Upsert: %v", err)
	}
	got, err = store.LookupByID(info.ID)
	if err != nil {
		t.Fatalf("LookupByID after refresh: %v", err)
	}
	if got.PrimaryEnglishTitle() != "Bookmark title" {
		t.Fatalf("refreshed title = %q; want Bookmark title", got.PrimaryEnglishTitle())
	}
}

func TestUpsertUpdatesExisting(t *testing.T) {
	store := tempStore(t)

	if err := store.Upsert(sampleInfo()); err != nil {
		t.Fatalf("first Upsert: %v", err)
	}
	info := sampleInfo()
	info.Status = "completed"
	if err := store.Upsert(info); err != nil {
		t.Fatalf("second Upsert: %v", err)
	}

	got, err := store.LookupByID(sampleInfo().ID)
	if err != nil {
		t.Fatalf("LookupByID: %v", err)
	}
	if got.Status != "completed" {
		t.Errorf("status = %q, want %q", got.Status, "completed")
	}
	count, err := store.Count()
	if err != nil {
		t.Fatalf("Count: %v", err)
	}
	if count != 1 {
		t.Errorf("count = %d, want 1", count)
	}
}

func TestLookupByTitle(t *testing.T) {
	store := tempStore(t)
	if err := store.Upsert(sampleInfo()); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	got, err := store.LookupByTitle("one piece")
	if err != nil {
		t.Fatalf("LookupByTitle: %v", err)
	}
	if got == nil {
		t.Fatal("expected match for 'one piece', got nil")
	}
	if got.ID != sampleInfo().ID {
		t.Errorf("matched id = %s, want %s", got.ID, sampleInfo().ID)
	}

	if _, err := store.LookupByTitle("no such title here"); err != nil {
		t.Fatalf("LookupByTitle missing: %v", err)
	}
	missing, err := store.LookupByTitle("no such title here")
	if err != nil {
		t.Fatalf("LookupByTitle missing: %v", err)
	}
	if missing != nil {
		t.Errorf("expected nil for missing title, got %v", missing)
	}
}

func TestLookupByTitleAltTitleMatch(t *testing.T) {
	store := tempStore(t)
	info := sampleInfo()
	info.Title = map[string]string{"ja": "ワンピース"}
	if err := store.Upsert(info); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	got, err := store.LookupByTitle("Wan Pīsu")
	if err != nil {
		t.Fatalf("LookupByTitle: %v", err)
	}
	if got == nil {
		t.Fatal("expected match via alt title, got nil")
	}
}

func TestSetTitleAlias(t *testing.T) {
	store := tempStore(t)
	info := sampleInfo()
	info.Title = map[string]string{"en": "One Piece", "ja": "ワンピース"}
	if err := store.Upsert(info); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	// The bookmarked title differs from every stored title, so only the alias
	// can resolve it.
	alias := "One Piece (Polish Scanlation Name)"
	if err := store.SetTitleAlias(alias, info.ID); err != nil {
		t.Fatalf("SetTitleAlias: %v", err)
	}

	got, err := store.LookupByTitle(alias)
	if err != nil {
		t.Fatalf("LookupByTitle via alias: %v", err)
	}
	if got == nil || got.ID != info.ID {
		t.Fatalf("expected alias lookup to return %s, got %v", info.ID, got)
	}
}

func TestSetTitleAliasUpdatesMapping(t *testing.T) {
	store := tempStore(t)
	first := sampleInfo()
	if err := store.Upsert(first); err != nil {
		t.Fatalf("Upsert first: %v", err)
	}

	second := sampleInfo()
	second.ID = "2c267bf0-b7f5-4f3e-b1b1-7e5d1a1a1a1a"
	second.Title = map[string]string{"en": "A Completely Different Manga"}
	if err := store.Upsert(second); err != nil {
		t.Fatalf("Upsert second: %v", err)
	}

	title := "My Bookmarked Title"
	if err := store.SetTitleAlias(title, first.ID); err != nil {
		t.Fatalf("SetTitleAlias initial: %v", err)
	}
	if err := store.SetTitleAlias(title, second.ID); err != nil {
		t.Fatalf("SetTitleAlias update: %v", err)
	}

	got, err := store.LookupByTitle(title)
	if err != nil {
		t.Fatalf("LookupByTitle: %v", err)
	}
	if got == nil || got.ID != second.ID {
		t.Fatalf("expected alias to resolve to %s after update, got %v", second.ID, got)
	}

	if got.Title["en"] != second.Title["en"] {
		t.Errorf("resolved title = %q, want %q", got.Title["en"], second.Title["en"])
	}
}

func TestChapterStatsRoundTripAndReopen(t *testing.T) {
	store := tempStore(t)
	key := "source-key"
	stats := ChapterStats{
		Title:         "One Piece",
		Site:          "mangadex",
		URL:           "https://mangadex.org/title/a1",
		Total:         12,
		Downloaded:    4,
		NotDownloaded: 8,
		LastRefresh:   "2026-09-26",
	}

	missing, err := store.LookupChapterStats(key)
	if err != nil {
		t.Fatal(err)
	}
	if missing != nil {
		t.Fatalf("expected no initial chapter stats, got %+v", missing)
	}
	if err := store.UpsertChapterStats(key, stats); err != nil {
		t.Fatalf("UpsertChapterStats: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	reopened, err := OpenPath(store.path)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(func() { reopened.Close() })
	got, err := reopened.LookupChapterStats(key)
	if err != nil {
		t.Fatalf("LookupChapterStats: %v", err)
	}
	if got == nil || *got != stats {
		t.Fatalf("chapter stats after reopen = %+v, want %+v", got, stats)
	}

	stats.Downloaded = 5
	stats.NotDownloaded = 7
	if err := reopened.UpsertChapterStats(key, stats); err != nil {
		t.Fatalf("update chapter stats: %v", err)
	}
	got, err = reopened.LookupChapterStats(key)
	if err != nil || got == nil || got.Downloaded != 5 || got.NotDownloaded != 7 {
		t.Fatalf("updated chapter stats = %+v, err = %v", got, err)
	}
}

func TestAdvanceChapterCheckOnlyMovesForward(t *testing.T) {
	store := tempStore(t)
	if err := store.UpsertChapterStats("source-key", ChapterStats{Title: "One Piece", Total: 10, NotDownloaded: 10}); err != nil {
		t.Fatalf("UpsertChapterStats: %v", err)
	}
	if err := store.AdvanceChapterCheck("source-key", 5); err != nil {
		t.Fatalf("AdvanceChapterCheck(5): %v", err)
	}
	if err := store.AdvanceChapterCheck("source-key", 3); err != nil {
		t.Fatalf("AdvanceChapterCheck(3): %v", err)
	}
	got, err := store.LookupChapterStats("source-key")
	if err != nil || got == nil {
		t.Fatalf("LookupChapterStats: %v (got %v)", err, got)
	}
	if got.LastCheckedChapter != 5 {
		t.Fatalf("LastCheckedChapter = %v, want 5", got.LastCheckedChapter)
	}

	if err := store.UpsertChapterStats("source-key", ChapterStats{Title: "One Piece", Total: 12, Downloaded: 2, NotDownloaded: 10}); err != nil {
		t.Fatalf("UpsertChapterStats after check: %v", err)
	}
	got, err = store.LookupChapterStats("source-key")
	if err != nil || got == nil {
		t.Fatalf("LookupChapterStats after upsert: %v (got %v)", err, got)
	}
	if got.LastCheckedChapter != 5 {
		t.Fatalf("LastCheckedChapter after upsert = %v, want 5", got.LastCheckedChapter)
	}

	if err := store.AdvanceChapterCheck("absent-key", 9); err != nil {
		t.Fatalf("AdvanceChapterCheck on missing row: %v", err)
	}
	got, err = store.LookupChapterStats("absent-key")
	if err != nil || got == nil {
		t.Fatalf("LookupChapterStats created row: %v (got %v)", err, got)
	}
	if got.LastCheckedChapter != 9 || got.Total != 0 {
		t.Fatalf("cursor-only row = %+v, want cursor 9 with zero counts", got)
	}

	if err := store.AdvanceVolumeCheck("source-key", 4); err != nil {
		t.Fatalf("AdvanceVolumeCheck(4): %v", err)
	}
	if err := store.AdvanceVolumeCheck("source-key", 2); err != nil {
		t.Fatalf("AdvanceVolumeCheck(2): %v", err)
	}
	got, err = store.LookupChapterStats("source-key")
	if err != nil || got == nil {
		t.Fatalf("LookupChapterStats after volume check: %v (got %v)", err, got)
	}
	if got.LastCheckedVolume != 4 {
		t.Fatalf("LastCheckedVolume = %v, want 4", got.LastCheckedVolume)
	}
	if err := store.UpsertChapterStats("source-key", ChapterStats{Title: "One Piece", Total: 12, Downloaded: 2, NotDownloaded: 10}); err != nil {
		t.Fatalf("UpsertChapterStats after volume check: %v", err)
	}
	got, err = store.LookupChapterStats("source-key")
	if err != nil || got == nil {
		t.Fatalf("LookupChapterStats after volume upsert: %v (got %v)", err, got)
	}
	if got.LastCheckedVolume != 4 {
		t.Fatalf("LastCheckedVolume after upsert = %v, want 4", got.LastCheckedVolume)
	}

	if err := store.AdvanceVolumeCheck("absent-volume-key", 7); err != nil {
		t.Fatalf("AdvanceVolumeCheck on missing row: %v", err)
	}
	got, err = store.LookupChapterStats("absent-volume-key")
	if err != nil || got == nil {
		t.Fatalf("LookupChapterStats created volume row: %v (got %v)", err, got)
	}
	if got.LastCheckedVolume != 7 || got.LastCheckedChapter != 0 || got.Total != 0 {
		t.Fatalf("volume cursor-only row = %+v, want volume 7 with zero counts", got)
	}
}

func TestEnsureSchemaMigratesExistingDatabase(t *testing.T) {
	store := tempStore(t)
	if _, err := store.conn.Exec(`DROP TABLE manga_chapter_stats; PRAGMA user_version = 2;`); err != nil {
		t.Fatalf("prepare version 2 database: %v", err)
	}
	if err := store.EnsureSchema(); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}

	var version int
	if err := store.conn.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatalf("read user_version: %v", err)
	}
	if version != 11 {
		t.Fatalf("user_version = %d, want 11", version)
	}

	stats := ChapterStats{Title: "One Piece", Total: 2, NotDownloaded: 2}
	if err := store.UpsertChapterStats("source-key", stats); err != nil {
		t.Fatalf("UpsertChapterStats after migration: %v", err)
	}
}

func TestMigrateLegacyDatabase(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, legacyDBFileName)
	store, err := OpenPath(legacy)
	if err != nil {
		t.Fatalf("open legacy store: %v", err)
	}
	if err := store.Upsert(sampleInfo()); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	stats := ChapterStats{Title: "One Piece", Total: 12, Downloaded: 4, NotDownloaded: 8}
	if err := store.UpsertChapterStats("source-key", stats); err != nil {
		t.Fatalf("UpsertChapterStats: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close legacy store: %v", err)
	}

	newPath := filepath.Join(dir, "kansho.db")
	if err := migrateLegacyDatabase(newPath); err != nil {
		t.Fatalf("migrateLegacyDatabase: %v", err)
	}

	if _, err := os.Stat(newPath); os.IsNotExist(err) {
		t.Fatal("new database was not created")
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("legacy database was not retained: %v", err)
	}

	migrated, err := OpenPath(newPath)
	if err != nil {
		t.Fatalf("open migrated database: %v", err)
	}
	defer migrated.Close()
	got, err := migrated.LookupByID(sampleInfo().ID)
	if err != nil || got == nil {
		t.Fatalf("migrated title lookup: %v (got %v)", err, got)
	}
	gotStats, err := migrated.LookupChapterStats("source-key")
	if err != nil || gotStats == nil || *gotStats != stats {
		t.Fatalf("migrated chapter stats = %+v, err = %v", gotStats, err)
	}
	legacyStore, err := OpenPath(legacy)
	if err != nil {
		t.Fatalf("open retained legacy database: %v", err)
	}
	defer legacyStore.Close()
	got, err = legacyStore.LookupByID(sampleInfo().ID)
	if err != nil || got == nil {
		t.Fatalf("retained legacy title lookup: %v (got %v)", err, got)
	}
}

func TestMigrateLegacyDatabaseSkipsCleanConfig(t *testing.T) {
	dir := t.TempDir()
	newPath := filepath.Join(dir, "kansho.db")
	if err := migrateLegacyDatabase(newPath); err != nil {
		t.Fatalf("migrateLegacyDatabase on clean config: %v", err)
	}
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Errorf("new database should not be created without a legacy file")
	}
}

func TestMigrateLegacyDatabaseKeepsLegacyWhenNewExists(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, legacyDBFileName)
	newPath := filepath.Join(dir, "kansho.db")

	legacyStore, err := OpenPath(legacy)
	if err != nil {
		t.Fatalf("open legacy store: %v", err)
	}
	if err := legacyStore.Close(); err != nil {
		t.Fatalf("close legacy store: %v", err)
	}
	newStore, err := OpenPath(newPath)
	if err != nil {
		t.Fatalf("open new store: %v", err)
	}
	if err := newStore.Close(); err != nil {
		t.Fatalf("close new store: %v", err)
	}

	if err := migrateLegacyDatabase(newPath); err != nil {
		t.Fatalf("migrateLegacyDatabase with both files: %v", err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatalf("legacy database should be left untouched: %v", err)
	}
}

func TestUpsertChapterStatsRejectsInvalidCounts(t *testing.T) {
	store := tempStore(t)
	err := store.UpsertChapterStats("source-key", ChapterStats{
		Total:         3,
		Downloaded:    2,
		NotDownloaded: 2,
	})
	if err == nil {
		t.Fatal("expected invalid chapter counts to be rejected")
	}
}

func TestBackup(t *testing.T) {
	store := tempStore(t)
	if err := store.Upsert(sampleInfo()); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	stats := ChapterStats{Title: "One Piece", Total: 12, Downloaded: 4, NotDownloaded: 8}
	if err := store.UpsertChapterStats("source-key", stats); err != nil {
		t.Fatalf("UpsertChapterStats: %v", err)
	}

	dest := filepath.Join(t.TempDir(), "backup.db")
	if err := store.Backup(dest); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	if _, err := os.Stat(dest); os.IsNotExist(err) {
		t.Fatal("backup file does not exist")
	}

	backup, err := OpenPath(dest)
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer backup.Close()

	got, err := backup.LookupByID(sampleInfo().ID)
	if err != nil || got == nil {
		t.Fatalf("lookup in backup: %v (got %v)", err, got)
	}
	statsGot, err := backup.LookupChapterStats("source-key")
	if err != nil || statsGot == nil || *statsGot != stats {
		t.Fatalf("chapter stats in backup = %+v, err = %v", statsGot, err)
	}
}

func TestIntegrityCheck(t *testing.T) {
	store := tempStore(t)
	result, err := store.IntegrityCheck()
	if err != nil {
		t.Fatalf("IntegrityCheck: %v", err)
	}
	if result != "ok" {
		t.Errorf("integrity check = %q, want ok", result)
	}
}

func TestCompact(t *testing.T) {
	store := tempStore(t)
	if err := store.Upsert(sampleInfo()); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	if err := store.Compact(); err != nil {
		t.Fatalf("Compact: %v", err)
	}
}

func TestValidateSchemaRejectsBogusFile(t *testing.T) {
	dir := t.TempDir()
	bogus := filepath.Join(dir, "bogus.db")
	if err := os.WriteFile(bogus, []byte("this is not a sqlite database"), 0644); err != nil {
		t.Fatalf("write bogus: %v", err)
	}
	if err := ValidateSchema(bogus); err == nil {
		t.Fatal("expected error for bogus database, got nil")
	}
}

func TestRestore(t *testing.T) {
	store := tempStore(t)
	if err := store.Upsert(sampleInfo()); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	stats := ChapterStats{Title: "One Piece", Total: 12, Downloaded: 4, NotDownloaded: 8}
	if err := store.UpsertChapterStats("source-key", stats); err != nil {
		t.Fatalf("UpsertChapterStats: %v", err)
	}

	backup := filepath.Join(t.TempDir(), "restore-source.db")
	if err := store.Backup(backup); err != nil {
		t.Fatalf("Backup: %v", err)
	}

	// Add a second record that will be wiped by the restore.
	other := sampleInfo()
	other.ID = "2c267bf0-b7f5-4f3e-b1b1-7e5d1a1a1a1a"
	other.Title = map[string]string{"en": "Marker"}
	if err := store.Upsert(other); err != nil {
		t.Fatalf("Upsert marker: %v", err)
	}

	if err := store.Restore(backup); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	if _, err := store.LookupByID(other.ID); err != nil {
		t.Fatalf("LookupByID after restore: %v", err)
	}
	found, _ := store.LookupByID(other.ID)
	if found != nil {
		t.Errorf("expected marker record to be gone after restore, got %v", found)
	}

	got, err := store.LookupByID(sampleInfo().ID)
	if err != nil || got == nil {
		t.Fatalf("restored record lookup: %v (got %v)", err, got)
	}
	if got.Title["en"] != "One Piece" {
		t.Errorf("restored title = %q, want One Piece", got.Title["en"])
	}
	statsGot, err := store.LookupChapterStats("source-key")
	if err != nil || statsGot == nil || *statsGot != stats {
		t.Fatalf("restored chapter stats = %+v, err = %v", statsGot, err)
	}

	result, err := store.IntegrityCheck()
	if err != nil || result != "ok" {
		t.Fatalf("post-restore integrity check = %q, %v", result, err)
	}
}

func TestRestoreRejectsInvalidSchema(t *testing.T) {
	store := tempStore(t)
	bogus := filepath.Join(t.TempDir(), "bogus.db")
	if err := os.WriteFile(bogus, []byte("garbage"), 0644); err != nil {
		t.Fatalf("write bogus: %v", err)
	}
	if err := store.Restore(bogus); err == nil {
		t.Fatal("expected restore to reject bogus file")
	}
}

func TestExtractID(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "https://mangadex.org/title/a1b2c3d4/manga-name", want: "a1b2c3d4"},
		{in: "https://mangadex.org/title/a1b2c3d4", want: "a1b2c3d4"},
		{in: "a1b2c3d4", want: "a1b2c3d4"},
		{in: "  a1b2c3d4  ", want: "a1b2c3d4"},
		{in: "https://mangadex.org/notatitle/a1b2c3d4", wantErr: true},
		{in: "https://other.com/title/a1b2c3d4", wantErr: true},
		{in: "", wantErr: true},
		{in: "https://mangadex.org/title/", wantErr: true},
	}
	for _, tc := range cases {
		got, err := ExtractID(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ExtractID(%q): expected error, got %q", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ExtractID(%q): unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ExtractID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAvailableLanguages(t *testing.T) {
	info := sampleInfo()
	langs := info.AvailableLanguages()
	if len(langs) != 3 {
		t.Fatalf("expected 3 languages (en/fr/ja via alt titles), got %v", langs)
	}
	if langs[0] != "en" || langs[1] != "fr" && langs[0] != "fr" {
		t.Errorf("unexpected languages: %v", langs)
	}
}

func TestTitleInFallback(t *testing.T) {
	info := sampleInfo()
	if got := info.TitleIn("en"); got != "One Piece" {
		t.Errorf("TitleIn(en) = %q", got)
	}
	if got := info.TitleIn("ja"); got != "ワンピース" {
		t.Errorf("TitleIn(ja) = %q", got)
	}
	if got := info.TitleIn("zz"); got != "One Piece" {
		t.Errorf("TitleIn(zz) fallback = %q", got)
	}
}

func TestBookmarksRoundTripAndReplace(t *testing.T) {
	store := tempStore(t)

	first := models.Manga{Manga: []models.Bookmarks{
		{Title: "One Piece", Url: "https://example.test/one", Site: "Example", Location: "/tmp/one"},
		{Title: "Berserk", Url: "https://example.test/berserk", Site: "Example", Location: "/tmp/berserk"},
	}}
	if err := store.SaveBookmarks(first); err != nil {
		t.Fatalf("SaveBookmarks: %v", err)
	}

	loaded, err := store.LoadBookmarks()
	if err != nil {
		t.Fatalf("LoadBookmarks: %v", err)
	}
	if len(loaded.Manga) != 2 {
		t.Fatalf("loaded %d bookmarks, want 2", len(loaded.Manga))
	}

	second := models.Manga{Manga: []models.Bookmarks{{Title: "Berserk"}}}
	if err := store.SaveBookmarks(second); err != nil {
		t.Fatalf("SaveBookmarks replace: %v", err)
	}
	loaded, err = store.LoadBookmarks()
	if err != nil {
		t.Fatalf("LoadBookmarks after replace: %v", err)
	}
	if len(loaded.Manga) != 1 || loaded.Manga[0].Title != "Berserk" {
		t.Fatalf("bookmarks after replace = %+v", loaded.Manga)
	}
}

func TestApplyBookmarkTypeUpdatesArePlatformScopedAndPreserveLocations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := preferences.Save(preferences.Preferences{DatabaseDirectory: filepath.Join(home, "db")}); err != nil {
		t.Fatalf("save isolated preferences: %v", err)
	}
	path := filepath.Join(t.TempDir(), "bookmark-types.db")
	linux, err := openPathForPlatform(path, "linux")
	if err != nil {
		t.Fatalf("open Linux store: %v", err)
	}
	defer linux.Close()
	windows, err := openPathForPlatform(path, "windows")
	if err != nil {
		t.Fatalf("open Windows store: %v", err)
	}
	defer windows.Close()

	if _, err := linux.conn.Exec(`INSERT INTO bookmarks_linux (title, url, type, location) VALUES
		('Alpha', 'https://example.test/alpha', 'manga', '/linux/alpha'),
		('Beta', 'https://example.test/beta', 'webtoon', '/linux/beta')`); err != nil {
		t.Fatalf("seed Linux bookmarks: %v", err)
	}
	if _, err := windows.conn.Exec(`INSERT INTO bookmarks_windows (title, url, type, location)
		VALUES ('Alpha', 'https://other.test/alpha', 'webtoon', ? )`, `C:\windows\alpha`); err != nil {
		t.Fatalf("seed Windows bookmark: %v", err)
	}

	entries, err := linux.LoadBookmarkTypeEntries()
	if err != nil || len(entries) != 2 {
		t.Fatalf("LoadBookmarkTypeEntries() = %+v, %v; want two Linux entries", entries, err)
	}
	progressCalls := 0
	updated, err := linux.ApplyBookmarkTypeUpdates([]BookmarkTypeUpdate{
		{ID: entries[0].ID, Type: "webtoon"},
		{ID: entries[1].ID, Type: ""},
	}, func(completed, total int) {
		progressCalls++
		if completed != progressCalls || total != 2 {
			t.Errorf("progress = %d / %d, want %d / 2", completed, total, progressCalls)
		}
	})
	if err != nil || updated != 2 || progressCalls != 2 {
		t.Fatalf("ApplyBookmarkTypeUpdates() = %d updates, %d progress calls, %v", updated, progressCalls, err)
	}

	linuxRows, err := linux.LoadBookmarks()
	if err != nil {
		t.Fatalf("load Linux bookmarks: %v", err)
	}
	if linuxRows.Manga[0].Type != "webtoon" || linuxRows.Manga[0].Location != "/linux/alpha" ||
		linuxRows.Manga[1].Type != "" || linuxRows.Manga[1].Location != "/linux/beta" {
		t.Fatalf("Linux bookmarks after type update = %+v", linuxRows.Manga)
	}
	windowsRows, err := windows.LoadBookmarks()
	if err != nil || len(windowsRows.Manga) != 1 || windowsRows.Manga[0].Type != "webtoon" || windowsRows.Manga[0].Location != `C:\windows\alpha` {
		t.Fatalf("Windows bookmark changed after Linux type update: %+v, %v", windowsRows.Manga, err)
	}
}

func TestImportBookmarksAddsAndFillsOnlyMissingFields(t *testing.T) {
	store := tempStore(t)
	table := store.platformBookmarksTable()
	if _, err := store.conn.Exec(`INSERT INTO ` + table + `
		(title, url, chapters, location, site, shortname, type, mangadex_id) VALUES
		('Existing', 'https://kept.test/existing', 'chapter 4', '', '', '', '', ''),
		('URLMissing', '', 'chapter 7', '/kept/url-location', 'kept-site', 'kept-short', 'manga', 'kept-url-id'),
		('Complete', 'https://kept.test/complete', 'chapter 9', '/kept/location', 'kept-site', 'kept-short', 'webtoon', 'kept-id')`); err != nil {
		t.Fatalf("seed bookmarks: %v", err)
	}
	var existingID int64
	if err := store.conn.QueryRow(`SELECT id FROM ` + table + ` WHERE title = 'Existing'`).Scan(&existingID); err != nil {
		t.Fatalf("read existing bookmark ID: %v", err)
	}

	result, err := store.ImportBookmarks([]models.Bookmarks{
		{Title: "Existing", Url: "https://incoming.test/overwrite", Chapters: "incoming chapters", Location: "/filled/location", Site: "incoming-site", Shortname: "incoming-short", Type: "webtoon", MangaDexID: "incoming-id"},
		{Title: "URLMissing", Url: "https://filled.test/url", Location: "/incoming/location", Site: "incoming-site", Shortname: "incoming-short", Type: "webtoon", MangaDexID: "incoming-id"},
		{Title: "Complete", Url: "https://incoming.test/overwrite", Location: "/incoming/location", Site: "incoming-site", Shortname: "incoming-short", Type: "manga", MangaDexID: "incoming-id"},
		{Title: "New", Url: "https://new.test/title", Location: "/new/location", Site: "new-site", Type: "webtoon", MangaDexID: "new-id"},
		{Title: "existing", Url: "https://case-conflict.test/overwrite", Location: "/case-conflict", Site: "case-conflict", Type: "manga", MangaDexID: "case-conflict-id"},
	})
	if err != nil {
		t.Fatalf("ImportBookmarks: %v", err)
	}
	if result.Added != 1 || result.Updated != 2 || result.Unchanged != 1 {
		t.Fatalf("ImportBookmarks result = %+v, want 1 added, 2 updated, 1 unchanged", result)
	}

	loaded, err := store.LoadBookmarks()
	if err != nil {
		t.Fatalf("LoadBookmarks: %v", err)
	}
	bookmarks := make(map[string]models.Bookmarks, len(loaded.Manga))
	for _, bookmark := range loaded.Manga {
		bookmarks[bookmark.Title] = bookmark
	}
	got := bookmarks["Existing"]
	if got.Url != "https://kept.test/existing" || got.Chapters != "chapter 4" || got.Location != "/filled/location" ||
		got.Site != "incoming-site" || got.Shortname != "incoming-short" || got.Type != "webtoon" || got.MangaDexID != "incoming-id" {
		t.Errorf("existing bookmark after import = %+v; wanted only blank fields filled", got)
	}
	if got = bookmarks["URLMissing"]; got.Url != "https://filled.test/url" || got.Location != "/kept/url-location" ||
		got.Site != "kept-site" || got.Shortname != "kept-short" || got.Type != "manga" || got.MangaDexID != "kept-url-id" {
		t.Errorf("URL-missing bookmark after import = %+v; wanted only blank URL filled", got)
	}
	if got = bookmarks["Complete"]; got.Url != "https://kept.test/complete" || got.Location != "/kept/location" ||
		got.Site != "kept-site" || got.Type != "webtoon" || got.MangaDexID != "kept-id" {
		t.Errorf("complete bookmark changed after import: %+v", got)
	}
	if got = bookmarks["New"]; got.Url != "https://new.test/title" || got.Location != "/new/location" ||
		got.Site != "new-site" || got.Type != "webtoon" || got.MangaDexID != "new-id" {
		t.Errorf("new bookmark = %+v", got)
	}
	var afterID int64
	if err := store.conn.QueryRow(`SELECT id FROM ` + table + ` WHERE title = 'Existing'`).Scan(&afterID); err != nil || afterID != existingID {
		t.Errorf("existing row ID = %d, %v; want unchanged ID %d", afterID, err, existingID)
	}
	if len(result.ChangedTitles) != 3 {
		t.Errorf("ChangedTitles = %v, want only changed rows", result.ChangedTitles)
	}
	if len(result.Conflicts) != 1 || result.Conflicts[0] != (BookmarkImportConflict{ImportedTitle: "existing", ExistingTitle: "Existing"}) {
		t.Errorf("Conflicts = %+v, want case-only conflict for existing vs Existing", result.Conflicts)
	}
	if len(bookmarks) != 4 {
		t.Errorf("bookmark count = %d, want 4 with the case-only conflict skipped", len(bookmarks))
	}
}

func TestApplyRootToBookmarksByPlatformAndType(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := preferences.Save(preferences.Preferences{DatabaseDirectory: filepath.Join(home, "db")}); err != nil {
		t.Fatalf("save isolated preferences: %v", err)
	}
	path := filepath.Join(t.TempDir(), "roots.db")
	linux, err := openPathForPlatform(path, "linux")
	if err != nil {
		t.Fatalf("open Linux store: %v", err)
	}
	defer linux.Close()
	windows, err := openPathForPlatform(path, "windows")
	if err != nil {
		t.Fatalf("open Windows store: %v", err)
	}
	defer windows.Close()

	if err := linux.SaveBookmarks(models.Manga{Manga: []models.Bookmarks{
		{Title: "Manga One", Type: "manga", Location: "/old/manga"},
		{Title: "Webtoon One", Type: "webtoon", Location: "/old/webtoon"},
	}}); err != nil {
		t.Fatalf("save Linux bookmarks: %v", err)
	}

	updated, err := linux.ApplyRootToBookmarks("linux", "manga", "/mnt/library/manga")
	if err != nil || updated != 1 {
		t.Fatalf("ApplyRootToBookmarks() = %d, %v; want 1, nil", updated, err)
	}
	linuxRows, err := linux.LoadBookmarks()
	if err != nil {
		t.Fatalf("load Linux bookmarks: %v", err)
	}
	if len(linuxRows.Manga) != 2 || linuxRows.Manga[0].Location != "/mnt/library/manga/Manga One" || linuxRows.Manga[1].Location != "/old/webtoon" {
		t.Fatalf("Linux locations after root update = %+v", linuxRows.Manga)
	}
	windowsRows, err := windows.LoadBookmarks()
	if err != nil || len(windowsRows.Manga) != 2 || windowsRows.Manga[0].Location != "" {
		t.Fatalf("Windows rows changed after Linux root update: %+v, %v", windowsRows.Manga, err)
	}
}

func TestBookmarkStatusesResolvesByIDAliasAndTitle(t *testing.T) {
	store, err := OpenPath(filepath.Join(t.TempDir(), "statuses.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	if err := store.Upsert(&MangaInfo{ID: "id-ongoing", Title: map[string]string{"en": "Ongoing Title"}, Status: "ongoing"}); err != nil {
		t.Fatalf("upsert ongoing: %v", err)
	}
	if err := store.Upsert(&MangaInfo{ID: "id-completed", Title: map[string]string{"en": "Completed Title"}, Status: "completed"}); err != nil {
		t.Fatalf("upsert completed: %v", err)
	}
	if err := store.SetTitleAlias("Alias Title", "id-completed"); err != nil {
		t.Fatalf("set alias: %v", err)
	}

	bookmarks := []models.Bookmarks{
		{Title: "By ID", MangaDexID: "id-ongoing"},
		{Title: "Alias Title"},
		{Title: "Completed Title"},
		{Title: "Unknown Title"},
	}
	statuses, err := store.BookmarkStatuses(bookmarks)
	if err != nil {
		t.Fatalf("BookmarkStatuses: %v", err)
	}
	want := []string{"ongoing", "completed", "completed", ""}
	if len(statuses) != len(want) {
		t.Fatalf("got %d statuses, want %d", len(statuses), len(want))
	}
	for i := range want {
		if statuses[i] != want[i] {
			t.Fatalf("statuses[%d] = %q, want %q", i, statuses[i], want[i])
		}
	}
}

func TestSetBookmarkMangaDexIDOnlyUpdatesCurrentPlatform(t *testing.T) {
	path := filepath.Join(t.TempDir(), "links.db")
	linux, err := openPathForPlatform(path, "linux")
	if err != nil {
		t.Fatalf("open Linux store: %v", err)
	}
	defer linux.Close()
	windows, err := openPathForPlatform(path, "windows")
	if err != nil {
		t.Fatalf("open Windows store: %v", err)
	}
	defer windows.Close()
	bookmarks := models.Manga{Manga: []models.Bookmarks{{
		Title: "Confirmed Title", Url: "https://mangadex.org/title/confirmed-id",
	}}}
	if err := linux.SaveBookmarks(bookmarks); err != nil {
		t.Fatalf("save Linux bookmark: %v", err)
	}
	if err := windows.SaveBookmarks(bookmarks); err != nil {
		t.Fatalf("save Windows bookmark: %v", err)
	}
	linuxRows, err := linux.LoadBookmarks()
	if err != nil || linuxRows.Manga[0].MangaDexID != "" {
		t.Fatalf("MangaDex URL alone assigned an ID: %+v, %v", linuxRows.Manga, err)
	}
	if err := linux.SetBookmarkMangaDexID("Confirmed Title", "confirmed-id"); err != nil {
		t.Fatalf("SetBookmarkMangaDexID: %v", err)
	}

	linuxRows, err = linux.LoadBookmarks()
	if err != nil || linuxRows.Manga[0].MangaDexID != "confirmed-id" {
		t.Fatalf("Linux bookmark link = %+v, %v", linuxRows.Manga, err)
	}
	windowsRows, err := windows.LoadBookmarks()
	if err != nil || windowsRows.Manga[0].MangaDexID != "" {
		t.Fatalf("Windows bookmark changed before sync: %+v, %v", windowsRows.Manga, err)
	}
}

func TestSyncPlatformBookmarksSharesTitlesAndPreservesLocations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := preferences.Save(preferences.Preferences{
		DatabaseDirectory:  filepath.Join(home, "db"),
		WindowsMangaRoot:   `D:\Manga`,
		WindowsWebtoonRoot: `D:\Webtoons`,
		LinuxMangaRoot:     "/mnt/manga",
		LinuxWebtoonRoot:   "/mnt/webtoons",
	}); err != nil {
		t.Fatalf("save preferences: %v", err)
	}

	path := filepath.Join(t.TempDir(), "sync.db")
	linux, err := openPathForPlatform(path, "linux")
	if err != nil {
		t.Fatalf("open Linux store: %v", err)
	}
	defer linux.Close()
	windows, err := openPathForPlatform(path, "windows")
	if err != nil {
		t.Fatalf("open Windows store: %v", err)
	}
	defer windows.Close()

	if err := linux.SaveBookmarks(models.Manga{Manga: []models.Bookmarks{
		{Title: "Linux Only", Type: "manga", Location: "/linux/source", MangaDexID: "id-linux"},
		{Title: "Shared Linux", Type: "manga", Location: "/linux/shared", MangaDexID: "id-shared"},
		{Title: "Unlinked Linux", Url: "https://example.test/linux", Site: "Example", Type: "webtoon", Location: "/linux/no-id"},
	}}); err != nil {
		t.Fatalf("save Linux bookmarks: %v", err)
	}
	windowsBookmarks, err := windows.LoadBookmarks()
	if err != nil {
		t.Fatalf("load Windows bookmarks before adding: %v", err)
	}
	windowsBookmarks.Manga = append(windowsBookmarks.Manga,
		models.Bookmarks{Title: "Windows Only", Type: "webtoon", Location: `C:\windows\source`, MangaDexID: "id-windows"},
		models.Bookmarks{Title: "Unlinked Windows", Url: "https://example.test/windows", Site: "Example", Type: "manga", Location: `C:\windows\no-id`},
	)
	for i := range windowsBookmarks.Manga {
		if windowsBookmarks.Manga[i].MangaDexID == "id-shared" {
			windowsBookmarks.Manga[i].Title = "Shared Windows"
			windowsBookmarks.Manga[i].Location = `C:\windows\shared`
		}
	}
	if err := windows.SaveBookmarks(windowsBookmarks); err != nil {
		t.Fatalf("save Windows bookmarks: %v", err)
	}

	result, err := linux.SyncPlatformBookmarks()
	if err != nil {
		t.Fatalf("SyncPlatformBookmarks: %v", err)
	}
	if result.InsertedToLinux != 0 || result.InsertedToWindows != 0 || len(result.Skipped) != 0 {
		t.Fatalf("sync result = %+v", result)
	}
	linuxRows, err := linux.LoadBookmarks()
	if err != nil {
		t.Fatalf("load Linux after sync: %v", err)
	}
	windowsRows, err := windows.LoadBookmarks()
	if err != nil {
		t.Fatalf("load Windows after sync: %v", err)
	}
	if len(linuxRows.Manga) != 5 || len(windowsRows.Manga) != 5 {
		t.Fatalf("row counts after sync: Linux=%d Windows=%d", len(linuxRows.Manga), len(windowsRows.Manga))
	}
	linuxByID := make(map[string]models.Bookmarks)
	windowsByID := make(map[string]models.Bookmarks)
	for _, bookmark := range linuxRows.Manga {
		linuxByID[bookmark.MangaDexID] = bookmark
	}
	for _, bookmark := range windowsRows.Manga {
		windowsByID[bookmark.MangaDexID] = bookmark
	}
	if linuxByID["id-linux"].Title != windowsByID["id-linux"].Title || windowsByID["id-linux"].Location != `D:\Manga\Linux Only` {
		t.Fatalf("Linux title was not shared with a Windows-specific root: Linux=%+v Windows=%+v", linuxByID["id-linux"], windowsByID["id-linux"])
	}
	if linuxByID["id-windows"].Title != windowsByID["id-windows"].Title || linuxByID["id-windows"].Location != "/mnt/webtoons/Windows Only" {
		t.Fatalf("Windows title was not shared with a Linux-specific root: Linux=%+v Windows=%+v", linuxByID["id-windows"], windowsByID["id-windows"])
	}
	if linuxByID["id-shared"].Title != "Shared Windows" || windowsByID["id-shared"].Title != "Shared Windows" ||
		linuxByID["id-shared"].Location != "/linux/shared" || windowsByID["id-shared"].Location != `C:\windows\shared` {
		t.Fatalf("sync should share title metadata but preserve per-OS locations: Linux=%+v Windows=%+v", linuxByID["id-shared"], windowsByID["id-shared"])
	}
	for _, title := range []string{"Unlinked Linux", "Unlinked Windows"} {
		var linuxFound, windowsFound bool
		for _, bookmark := range linuxRows.Manga {
			linuxFound = linuxFound || bookmark.Title == title
		}
		for _, bookmark := range windowsRows.Manga {
			windowsFound = windowsFound || bookmark.Title == title
		}
		if !linuxFound || !windowsFound {
			t.Fatalf("unlinked title %q missing from both tables: Linux=%+v Windows=%+v", title, linuxRows.Manga, windowsRows.Manga)
		}
	}
}

func TestSyncPlatformBookmarksReconcilesIDAndURLDuplicates(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := preferences.Save(preferences.Preferences{DatabaseDirectory: filepath.Join(home, "db")}); err != nil {
		t.Fatalf("save isolated preferences: %v", err)
	}
	path := filepath.Join(t.TempDir(), "identity-sync.db")
	linux, err := openPathForPlatform(path, "linux")
	if err != nil {
		t.Fatalf("open Linux store: %v", err)
	}
	defer linux.Close()
	windows, err := openPathForPlatform(path, "windows")
	if err != nil {
		t.Fatalf("open Windows store: %v", err)
	}
	defer windows.Close()

	if _, err := linux.conn.Exec(`INSERT INTO bookmarks_linux (title, url, location, site, type, mangadex_id, updated_at) VALUES
		('Absolute Dominion', 'https://example.test/absolute-dominion', '/linux/older', 'Example', 'webtoon', 'absolute-id', '2026-01-01 00:00:00'),
		('Absolute Dominion', 'https://example.test/absolute-dominion', '/linux/newer', 'Example', 'webtoon', 'absolute-id', '2026-01-02 00:00:00')`); err != nil {
		t.Fatalf("seed duplicate Linux bookmarks: %v", err)
	}
	if _, err := windows.conn.Exec(`INSERT INTO bookmarks_windows (title, url, location, site, type, mangadex_id, updated_at)
		VALUES ('Absolute Dominion', 'https://example.test/absolute-dominion', ?, 'Example', 'webtoon', '', '2026-01-03 00:00:00')`, `C:\windows\absolute`); err != nil {
		t.Fatalf("seed unlinked Windows bookmark: %v", err)
	}

	result, err := linux.SyncPlatformBookmarks()
	if err != nil {
		t.Fatalf("SyncPlatformBookmarks: %v", err)
	}
	if result.InsertedToLinux != 0 || result.InsertedToWindows != 0 {
		t.Fatalf("sync inserted duplicate rows: %+v", result)
	}
	linuxRows, err := linux.LoadBookmarks()
	if err != nil {
		t.Fatalf("load Linux bookmarks: %v", err)
	}
	windowsRows, err := windows.LoadBookmarks()
	if err != nil {
		t.Fatalf("load Windows bookmarks: %v", err)
	}
	if len(linuxRows.Manga) != 1 || linuxRows.Manga[0].MangaDexID != "absolute-id" || linuxRows.Manga[0].Location != "/linux/newer" {
		t.Fatalf("Linux rows after sync = %+v, want the newer linked row only", linuxRows.Manga)
	}
	if len(windowsRows.Manga) != 1 || windowsRows.Manga[0].MangaDexID != "absolute-id" || windowsRows.Manga[0].Location != `C:\windows\absolute` {
		t.Fatalf("Windows rows after sync = %+v, want one linked row with local location", windowsRows.Manga)
	}
}

func TestSyncPlatformBookmarksRebasesConfiguredRootsWhenTypeChanges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := preferences.Save(preferences.Preferences{
		DatabaseDirectory:  filepath.Join(home, "db"),
		WindowsMangaRoot:   `D:\Manga`,
		WindowsWebtoonRoot: `D:\Webtoons`,
		LinuxMangaRoot:     "/mnt/manga",
		LinuxWebtoonRoot:   "/mnt/webtoons",
	}); err != nil {
		t.Fatalf("save preferences: %v", err)
	}

	path := filepath.Join(t.TempDir(), "type-change.db")
	linux, err := openPathForPlatform(path, "linux")
	if err != nil {
		t.Fatalf("open Linux store: %v", err)
	}
	defer linux.Close()
	windows, err := openPathForPlatform(path, "windows")
	if err != nil {
		t.Fatalf("open Windows store: %v", err)
	}
	defer windows.Close()

	if err := linux.SaveBookmarks(models.Manga{Manga: []models.Bookmarks{
		{Title: "Rooted Title", Site: "Example", Type: "manga", Location: "/mnt/manga/Rooted Title", MangaDexID: "rooted-id"},
		{Title: "Custom Title", Site: "Example", Type: "manga", Location: "/custom/linux", MangaDexID: "custom-id"},
	}}); err != nil {
		t.Fatalf("save initial Linux bookmarks: %v", err)
	}

	windowsBookmarks, err := windows.LoadBookmarks()
	if err != nil {
		t.Fatalf("load initial Windows bookmarks: %v", err)
	}
	for i := range windowsBookmarks.Manga {
		if windowsBookmarks.Manga[i].MangaDexID == "custom-id" {
			windowsBookmarks.Manga[i].Location = `C:\custom\windows`
		}
	}
	if err := windows.SaveBookmarks(windowsBookmarks); err != nil {
		t.Fatalf("set custom Windows location: %v", err)
	}

	linuxBookmarks, err := linux.LoadBookmarks()
	if err != nil {
		t.Fatalf("load Linux bookmarks before type change: %v", err)
	}
	for i := range linuxBookmarks.Manga {
		linuxBookmarks.Manga[i].Type = "webtoon"
		if linuxBookmarks.Manga[i].MangaDexID == "rooted-id" {
			linuxBookmarks.Manga[i].Location = "/mnt/webtoons/Rooted Title"
		}
	}
	if err := linux.SaveBookmarks(linuxBookmarks); err != nil {
		t.Fatalf("save Linux bookmarks after type change: %v", err)
	}

	windowsBookmarks, err = windows.LoadBookmarks()
	if err != nil {
		t.Fatalf("load Windows bookmarks after type change: %v", err)
	}
	locations := make(map[string]string, len(windowsBookmarks.Manga))
	for _, bookmark := range windowsBookmarks.Manga {
		locations[bookmark.MangaDexID] = bookmark.Location
	}
	if locations["rooted-id"] != `D:\Webtoons\Rooted Title` {
		t.Errorf("Windows default-root location after type change = %q, want %q",
			locations["rooted-id"], `D:\Webtoons\Rooted Title`)
	}
	if locations["custom-id"] != `C:\custom\windows` {
		t.Errorf("Windows custom location after type change = %q, want it preserved", locations["custom-id"])
	}
}

func TestLegacyBookmarksMigrationRenamesFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	configDir := filepath.Join(home, ".config", "kansho")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	legacy := filepath.Join(configDir, "bookmarks.json")
	if err := os.WriteFile(legacy, []byte(`{"manga":[{"title":"Migrated","url":"u","chapters":"","location":"","site":"s","shortname":""}]}`), 0644); err != nil {
		t.Fatalf("write legacy bookmarks: %v", err)
	}

	store, err := Open()
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer store.Close()

	loaded, err := store.LoadBookmarks()
	if err != nil {
		t.Fatalf("LoadBookmarks: %v", err)
	}
	if len(loaded.Manga) != 1 || loaded.Manga[0].Title != "Migrated" {
		t.Fatalf("migrated bookmarks = %+v", loaded.Manga)
	}
	for _, platform := range []string{"linux", "windows"} {
		platformBookmarks, err := store.LoadPlatformBookmarks(platform)
		if err != nil || len(platformBookmarks.Manga) != 1 || platformBookmarks.Manga[0].Title != "Migrated" {
			t.Fatalf("%s bookmarks after open sync = %+v, %v", platform, platformBookmarks.Manga, err)
		}
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy bookmarks file still exists: %v", err)
	}
	if _, err := os.Stat(legacy + ".bak"); err != nil {
		t.Fatalf("legacy bookmarks backup missing: %v", err)
	}
}

func TestWriteLockBlocksWritesAndCanBeCleared(t *testing.T) {
	store := tempStore(t)
	owner, err := store.acquireWriteLock()
	if err != nil {
		t.Fatalf("acquireWriteLock: %v", err)
	}
	defer store.releaseWriteLock(owner)

	err = store.SaveBookmarks(models.Manga{Manga: []models.Bookmarks{{Title: "Blocked"}}})
	if err == nil {
		t.Fatal("SaveBookmarks succeeded while write lock was held")
	}
	if _, ok := err.(*LockedError); !ok {
		t.Fatalf("SaveBookmarks error = %T %v, want *LockedError", err, err)
	}

	count, err := store.LockCount()
	if err != nil || count != 1 {
		t.Fatalf("LockCount = %d, %v; want 1, nil", count, err)
	}
	cleared, err := store.ClearLocks()
	if err != nil || cleared != 1 {
		t.Fatalf("ClearLocks = %d, %v; want 1, nil", cleared, err)
	}

	if err := store.SaveBookmarks(models.Manga{Manga: []models.Bookmarks{{Title: "Allowed"}}}); err != nil {
		t.Fatalf("SaveBookmarks after ClearLocks: %v", err)
	}
}

func TestCompareAndMergeMissingRows(t *testing.T) {
	source := tempStore(t)
	targetPath := filepath.Join(t.TempDir(), "target.db")
	target, err := OpenPath(targetPath)
	if err != nil {
		t.Fatalf("open target: %v", err)
	}
	defer target.Close()

	sourceBookmarks := models.Manga{Manga: []models.Bookmarks{
		{Title: "Shared", Url: "u1", Site: "s"},
		{Title: "Only In Source", Url: "u2", Site: "s"},
	}}
	if err := source.SaveBookmarks(sourceBookmarks); err != nil {
		t.Fatalf("source SaveBookmarks: %v", err)
	}
	targetBookmarks := models.Manga{Manga: []models.Bookmarks{
		{Title: "Shared", Url: "u1", Site: "s"},
		{Title: "Only In Target", Url: "u3", Site: "s"},
	}}
	if err := target.SaveBookmarks(targetBookmarks); err != nil {
		t.Fatalf("target SaveBookmarks: %v", err)
	}
	if err := source.UpsertManualMetadata("manual-bookmark", &MangaInfo{
		Title: map[string]string{"en": "Manual title"},
	}); err != nil {
		t.Fatalf("source UpsertManualMetadata: %v", err)
	}
	if err := source.RecordChapterDownload("Source History", "12"); err != nil {
		t.Fatalf("source RecordChapterDownload: %v", err)
	}

	diff, err := target.CompareWith(source.Path())
	if err != nil {
		t.Fatalf("CompareWith: %v", err)
	}
	if diff.TotalMissing != 4 {
		t.Fatalf("TotalMissing = %d, want 2 platform rows, manual metadata, and history (%+v)", diff.TotalMissing, diff)
	}

	result, err := target.MergeMissingFrom(source.Path(), nil)
	if err != nil {
		t.Fatalf("MergeMissingFrom: %v", err)
	}
	if result.TotalInserted != 4 {
		t.Fatalf("TotalInserted = %d, want 2 platform rows, manual metadata, and history", result.TotalInserted)
	}
	if _, err := os.Stat(result.BackupPath); err != nil {
		t.Fatalf("target backup missing: %v", err)
	}

	merged, err := target.LoadBookmarks()
	if err != nil {
		t.Fatalf("LoadBookmarks after merge: %v", err)
	}
	if len(merged.Manga) != 3 {
		t.Fatalf("merged bookmarks = %+v, want 3 rows", merged.Manga)
	}
	manual, err := target.LookupManualMetadata("manual-bookmark")
	if err != nil || manual == nil || manual.Title["en"] != "Manual title" {
		t.Fatalf("merged manual metadata = %+v, err=%v", manual, err)
	}
	history, err := target.ListChapterDownloads(0, "Source History")
	if err != nil || len(history) != 1 || history[0].ChapterNumber != "12" {
		t.Fatalf("merged download history = %+v, err=%v", history, err)
	}
}

func TestMergeLegacyBookmarksIntoActivePlatformTable(t *testing.T) {
	source := tempStore(t)
	if _, err := source.conn.Exec(`DROP TABLE bookmarks_linux; DROP TABLE bookmarks_windows`); err != nil {
		t.Fatalf("remove platform bookmark tables: %v", err)
	}
	if _, err := source.conn.Exec(`INSERT INTO bookmarks (title, url, location, site)
		VALUES ('Legacy Merge', 'https://example.test/legacy', '/old/location', 'Example')`); err != nil {
		t.Fatalf("insert legacy bookmark: %v", err)
	}
	target := tempStore(t)
	if _, err := target.MergeMissingFrom(source.Path(), nil); err != nil {
		t.Fatalf("MergeMissingFrom legacy database: %v", err)
	}
	loaded, err := target.LoadBookmarks()
	if err != nil {
		t.Fatalf("LoadBookmarks after merge: %v", err)
	}
	if len(loaded.Manga) != 1 || loaded.Manga[0].Title != "Legacy Merge" {
		t.Fatalf("active platform bookmarks after legacy merge = %+v", loaded.Manga)
	}
}

func TestSaveBookmarksTrimsTitleAndURL(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := preferences.Save(preferences.Preferences{DatabaseDirectory: filepath.Join(home, "db")}); err != nil {
		t.Fatalf("save isolated preferences: %v", err)
	}
	store := tempStore(t)

	if err := store.SaveBookmarks(models.Manga{Manga: []models.Bookmarks{{
		Title: "  Spaced Title  ",
		Url:   "  https://example.test/title  ",
		Type:  "manga",
	}}}); err != nil {
		t.Fatalf("SaveBookmarks: %v", err)
	}

	var title, url string
	if err := store.conn.QueryRow(`SELECT title, url FROM bookmarks_linux LIMIT 1`).Scan(&title, &url); err != nil {
		t.Fatalf("read stored bookmark: %v", err)
	}
	if title != "Spaced Title" {
		t.Errorf("stored title = %q, want %q", title, "Spaced Title")
	}
	if url != "https://example.test/title" {
		t.Errorf("stored url = %q, want %q", url, "https://example.test/title")
	}
}

func TestLoadBookmarksTrimsExistingWhitespace(t *testing.T) {
	store := tempStore(t)
	if _, err := store.conn.Exec(`INSERT INTO bookmarks_linux (title, url, type) VALUES (?, ?, ?)`,
		"  Legacy Title  ", "  https://example.test/legacy  ", "manga"); err != nil {
		t.Fatalf("insert legacy bookmark: %v", err)
	}

	loaded, err := store.LoadBookmarks()
	if err != nil {
		t.Fatalf("LoadBookmarks: %v", err)
	}
	if len(loaded.Manga) != 1 {
		t.Fatalf("loaded %d bookmarks, want 1", len(loaded.Manga))
	}
	if loaded.Manga[0].Title != "Legacy Title" || loaded.Manga[0].Url != "https://example.test/legacy" {
		t.Fatalf("loaded bookmark = %+v, want trimmed title and URL", loaded.Manga[0])
	}
}

func TestConcurrentWritesQueueForSameDatabasePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	first, err := OpenPath(path)
	if err != nil {
		t.Fatalf("open first store: %v", err)
	}
	defer first.Close()
	second, err := OpenPath(path)
	if err != nil {
		t.Fatalf("open second store: %v", err)
	}
	defer second.Close()

	started := make(chan struct{})
	release := make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- first.withWriteTx(func(tx *sql.Tx) error {
			close(started)
			<-release
			_, err := tx.Exec(`INSERT INTO kansho_meta (key, value) VALUES ('first', '1')`)
			return err
		})
	}()
	<-started

	secondDone := make(chan error, 1)
	go func() {
		if err := second.UpsertChapterStats("second", ChapterStats{
			Title: "Second Manga", Total: 1, NotDownloaded: 1,
		}); err != nil {
			secondDone <- err
			return
		}
		secondDone <- second.RecordChapterDownload("Second Manga", "1")
	}()

	select {
	case err := <-secondDone:
		t.Fatalf("second write returned before the first transaction finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	if err := <-firstDone; err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := <-secondDone; err != nil {
		t.Fatalf("second write should queue and succeed, got: %v", err)
	}
	history, err := second.ListChapterDownloads(0, "Second Manga")
	if err != nil || len(history) != 1 {
		t.Fatalf("download history after queued writes = %+v, %v; want one chapter", history, err)
	}
}

func TestAdvanceCursorQueuesBehindActiveWrite(t *testing.T) {
	store := tempStore(t)

	started := make(chan struct{})
	release := make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- store.withWriteTx(func(tx *sql.Tx) error {
			close(started)
			<-release
			return nil
		})
	}()
	<-started

	advanceDone := make(chan error, 1)
	go func() { advanceDone <- store.AdvanceChapterCheck("queued-cursor", 7) }()

	select {
	case err := <-advanceDone:
		t.Fatalf("cursor advance returned before the active write finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)
	if err := <-firstDone; err != nil {
		t.Fatalf("active write: %v", err)
	}
	if err := <-advanceDone; err != nil {
		t.Fatalf("cursor advance should queue and succeed, got: %v", err)
	}

	stats, err := store.LookupChapterStats("queued-cursor")
	if err != nil {
		t.Fatalf("LookupChapterStats: %v", err)
	}
	if stats == nil || stats.LastCheckedChapter != 7 {
		t.Fatalf("cursor stats = %+v, want LastCheckedChapter 7", stats)
	}
}
