package mangadex

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	_ "modernc.org/sqlite"

	"kansho/preferences"
)

// dbFileName is the name of the SQLite database inside the configured
// database directory. It stores bookmarks, MangaDex title information, generic
// per-manga chapter count snapshots, chapter download history, and Kansho's
// advisory write locks.
const dbFileName = preferences.DatabaseFileName

// sqliteDSN is shared by every connection so all writes use an immediate
// transaction (avoiding deferred-transaction lock upgrades) and wait for
// another connection instead of failing instantly.
const sqliteDSN = "?_journal_mode=WAL&_busy_timeout=10000&_foreign_keys=on&_txlock=immediate"

// legacyDBFileName is the old database file name used before the database
// became a general Kansho store. Open migrates it to dbFileName once so
// existing local title data and chapter stats are not lost.
const legacyDBFileName = "mangadex.db"

// PreRestoreFileName is the file the current database is preserved as just
// before a restore swaps it out for the user's backup.
const PreRestoreFileName = "kansho.pre-restore.db"

// GetStore returns the process-wide default local database, opening it (and its
// schema) on first use.
func GetStore() (*Store, error) {
	defaultStoreMu.Lock()
	defer defaultStoreMu.Unlock()

	if defaultStore != nil {
		return defaultStore, nil
	}
	store, err := Open()
	if err != nil {
		return nil, err
	}
	defaultStore = store
	return defaultStore, nil
}

// ReopenDefault closes the process-wide default database and opens it again at
// the location currently stored in kansho.conf. This is used after the user
// changes the database directory in Preferences.
func ReopenDefault() error {
	defaultStoreMu.Lock()
	defer defaultStoreMu.Unlock()

	if defaultStore != nil {
		if err := defaultStore.Close(); err != nil {
			log.Printf("[mangadex] close previous default database: %v", err)
		}
		defaultStore = nil
	}
	store, err := Open()
	if err != nil {
		return err
	}
	defaultStore = store
	return nil
}

var (
	defaultStoreMu sync.Mutex
	defaultStore   *Store
)

// Store is the local SQLite database for bookmarks, MangaDex title information,
// manga chapter count snapshots, and chapter download history. It is stored at
// ~/.config/kansho/kansho.db.
type Store struct {
	conn     *sql.DB
	path     string
	platform string
}

// pathWriteLocks serializes database writes per database path. SQLite allows
// only one writer at a time, so concurrent operations on the same database (for
// example a metadata Repair advancing its cursor while a chapter download saves
// bookmark state) queue here instead of racing the advisory write lock and
// failing with a spurious LockedError. Closing and reopening the Store for the
// same path keeps sharing the same lock. The advisory lock still rejects
// writers from other Kansho processes.
var pathWriteLocks sync.Map // database path -> *sync.Mutex

func (s *Store) writeLock() *sync.Mutex {
	if mu, ok := pathWriteLocks.Load(s.path); ok {
		return mu.(*sync.Mutex)
	}
	mu, _ := pathWriteLocks.LoadOrStore(s.path, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

// DefaultDBPath returns the database path configured in kansho.conf.
func DefaultDBPath() (string, error) {
	prefs, err := preferences.Load()
	if err != nil {
		return "", err
	}
	return prefs.DatabasePath()
}

// migrateLegacyDatabase copies an existing mangadex.db to kansho.db on first
// startup after the rename. The legacy file is retained as a recovery copy.
func migrateLegacyDatabase(newPath string) error {
	legacyPath := filepath.Join(filepath.Dir(newPath), legacyDBFileName)
	if _, err := os.Stat(legacyPath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if _, err := os.Stat(newPath); err == nil {
		return nil // new database already in place; leave the legacy file alone
	} else if !os.IsNotExist(err) {
		return err
	}

	if err := ValidateSchema(legacyPath); err != nil {
		log.Printf("[mangadex] skip migration of %s: not a Kansho database (%v)", legacyPath, err)
		return nil
	}

	conn, err := sql.Open("sqlite", legacyPath+"?_busy_timeout=5000")
	if err != nil {
		return fmt.Errorf("open legacy database: %w", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		return fmt.Errorf("ping legacy database: %w", err)
	}
	quoted := strings.ReplaceAll(newPath, "'", "''")
	if _, err := conn.Exec(fmt.Sprintf("VACUUM INTO '%s'", quoted)); err != nil {
		conn.Close()
		return fmt.Errorf("migrate legacy database: %w", err)
	}
	if err := conn.Close(); err != nil {
		return fmt.Errorf("close legacy database: %w", err)
	}
	if err := ValidateSchema(newPath); err != nil {
		return fmt.Errorf("migrated database failed validation: %w", err)
	}

	return nil
}

// Open opens (or creates) the local database at the default location and
// ensures the schema exists. A legacy mangadex.db is migrated to kansho.db
// automatically on first use.
func Open() (*Store, error) {
	path, err := DefaultDBPath()
	if err != nil {
		return nil, fmt.Errorf("kansho db path: %w", err)
	}
	if err := migrateLegacyDatabase(path); err != nil {
		return nil, fmt.Errorf("migrate legacy database: %w", err)
	}
	store, err := OpenPath(path)
	if err != nil {
		return nil, err
	}
	if err := store.migrateLegacyBookmarks(); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("migrate legacy bookmarks: %w", err)
	}
	if err := store.migrateLegacyBookmarksToPlatform(); err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("migrate bookmarks to %s table: %w", store.platform, err)
	}
	if _, err := store.SyncPlatformBookmarks(); err != nil {
		log.Printf("[mangadex] synchronize platform bookmarks on open: %v", err)
	}
	return store, nil
}

// OpenPath opens (or creates) the database at an explicit path.
func OpenPath(path string) (*Store, error) {
	return openPathForPlatform(path, runtime.GOOS)
}

func openPathForPlatform(path, goos string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, fmt.Errorf("create kansho database directory: %w", err)
	}

	conn, err := sql.Open("sqlite", path+sqliteDSN)
	if err != nil {
		return nil, fmt.Errorf("open Kansho database: %w", err)
	}
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ping Kansho database: %w", err)
	}

	platform := "linux"
	if goos == "windows" {
		platform = "windows"
	}
	s := &Store{conn: conn, path: path, platform: platform}
	if err := s.EnsureSchema(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ensure Kansho schema: %w", err)
	}
	return s, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	return s.conn.Close()
}

// Path returns the database file path.
func (s *Store) Path() string {
	return s.path
}

// EnsureSchema creates the title, alias, chapter statistic, and download
// history tables and their indexes if they do not exist.
func (s *Store) EnsureSchema() error {
	schema := `
	CREATE TABLE IF NOT EXISTS manga_title (
		id                     INTEGER PRIMARY KEY AUTOINCREMENT,
		mangadex_id            TEXT NOT NULL UNIQUE,
		primary_title          TEXT NOT NULL,
		selected_english_title TEXT NOT NULL DEFAULT '',
		title_json             TEXT NOT NULL DEFAULT '{}',
		alt_titles_json        TEXT NOT NULL DEFAULT '[]',
		description_json       TEXT NOT NULL DEFAULT '{}',
		original_language      TEXT NOT NULL DEFAULT '',
		publication_demographic TEXT NOT NULL DEFAULT '',
		year                   INTEGER,
		content_rating         TEXT NOT NULL DEFAULT '',
		status                 TEXT NOT NULL DEFAULT '',
		tags_json              TEXT NOT NULL DEFAULT '[]',
		author                 TEXT NOT NULL DEFAULT '',
		artist                 TEXT NOT NULL DEFAULT '',
		cover_url              TEXT NOT NULL DEFAULT '',
		url                    TEXT NOT NULL DEFAULT '',
		updated_at             DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_manga_title_primary
		ON manga_title (primary_title);
	CREATE INDEX IF NOT EXISTS idx_manga_title_updated
		ON manga_title (updated_at);
	CREATE TABLE IF NOT EXISTS manga_title_lookup (
		lookup_title TEXT PRIMARY KEY,
		mangadex_id  TEXT NOT NULL,
		updated_at   DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_manga_title_lookup_id
		ON manga_title_lookup (mangadex_id);
	CREATE TABLE IF NOT EXISTS manga_manual_metadata (
		manga_key  TEXT PRIMARY KEY,
		info_json  TEXT NOT NULL,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE IF NOT EXISTS manga_chapter_stats (
		manga_key             TEXT PRIMARY KEY,
		title                 TEXT NOT NULL DEFAULT '',
		site                  TEXT NOT NULL DEFAULT '',
		url                   TEXT NOT NULL DEFAULT '',
		total_chapters         INTEGER NOT NULL CHECK (total_chapters >= 0),
		downloaded_chapters    INTEGER NOT NULL CHECK (downloaded_chapters >= 0),
		not_downloaded_chapters INTEGER NOT NULL CHECK (not_downloaded_chapters >= 0),
		last_refresh          TEXT NOT NULL DEFAULT '',
		last_checked_chapter  REAL NOT NULL DEFAULT 0,
		last_checked_volume   REAL NOT NULL DEFAULT 0,
		updated_at             DATETIME DEFAULT CURRENT_TIMESTAMP,
		CHECK (downloaded_chapters <= total_chapters),
		CHECK (downloaded_chapters + not_downloaded_chapters = total_chapters)
	);
	CREATE INDEX IF NOT EXISTS idx_manga_chapter_stats_title
		ON manga_chapter_stats (title);
	CREATE TABLE IF NOT EXISTS manga_metadata_prefs (
		manga_key                TEXT PRIMARY KEY,
		prompt_mangadex_metadata INTEGER NOT NULL DEFAULT 1,
		updated_at               DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE IF NOT EXISTS manga_cover_cache (
		mangadex_id TEXT PRIMARY KEY,
		cover_jpeg  BLOB NOT NULL,
		cover_url   TEXT NOT NULL DEFAULT '',
		updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE IF NOT EXISTS bookmarks (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		title      TEXT NOT NULL DEFAULT '',
		url        TEXT NOT NULL DEFAULT '',
		chapters   TEXT NOT NULL DEFAULT '',
		location   TEXT NOT NULL DEFAULT '',
		site       TEXT NOT NULL DEFAULT '',
		shortname  TEXT NOT NULL DEFAULT '',
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_bookmarks_title
		ON bookmarks (title);
	CREATE INDEX IF NOT EXISTS idx_bookmarks_identity
		ON bookmarks (title, url, chapters, location, site, shortname);
	CREATE TABLE IF NOT EXISTS bookmarks_linux (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		title       TEXT NOT NULL DEFAULT '',
		url         TEXT NOT NULL DEFAULT '',
		chapters    TEXT NOT NULL DEFAULT '',
		location    TEXT NOT NULL DEFAULT '',
		site        TEXT NOT NULL DEFAULT '',
		shortname   TEXT NOT NULL DEFAULT '',
		type        TEXT NOT NULL DEFAULT 'manga',
		mangadex_id TEXT NOT NULL DEFAULT '',
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_bookmarks_linux_title
		ON bookmarks_linux (title);
	CREATE INDEX IF NOT EXISTS idx_bookmarks_linux_mangadex_id
		ON bookmarks_linux (mangadex_id);
	CREATE TABLE IF NOT EXISTS bookmarks_windows (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		title       TEXT NOT NULL DEFAULT '',
		url         TEXT NOT NULL DEFAULT '',
		chapters    TEXT NOT NULL DEFAULT '',
		location    TEXT NOT NULL DEFAULT '',
		site        TEXT NOT NULL DEFAULT '',
		shortname   TEXT NOT NULL DEFAULT '',
		type        TEXT NOT NULL DEFAULT 'manga',
		mangadex_id TEXT NOT NULL DEFAULT '',
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_bookmarks_windows_title
		ON bookmarks_windows (title);
	CREATE INDEX IF NOT EXISTS idx_bookmarks_windows_mangadex_id
		ON bookmarks_windows (mangadex_id);
	CREATE TABLE IF NOT EXISTS kansho_meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE IF NOT EXISTS kansho_locks (
		lock_name   TEXT PRIMARY KEY,
		owner       TEXT NOT NULL DEFAULT '',
		acquired_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
	);
	CREATE TABLE IF NOT EXISTS metadata_verification_failures (
		id             INTEGER PRIMARY KEY AUTOINCREMENT,
		platform       TEXT NOT NULL DEFAULT '',
		manga_key      TEXT NOT NULL DEFAULT '',
		title          TEXT NOT NULL DEFAULT '',
		type           TEXT NOT NULL DEFAULT '',
		site           TEXT NOT NULL DEFAULT '',
		location       TEXT NOT NULL DEFAULT '',
		file_path      TEXT NOT NULL,
		file_name      TEXT NOT NULL DEFAULT '',
		error          TEXT NOT NULL DEFAULT '',
		updated_at     DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(platform, file_path)
	);
	CREATE INDEX IF NOT EXISTS idx_metadata_verification_failures_platform
		ON metadata_verification_failures (platform, title, file_name);
	CREATE INDEX IF NOT EXISTS idx_metadata_verification_failures_key
		ON metadata_verification_failures (platform, manga_key);
	CREATE TABLE IF NOT EXISTS chapter_downloads (
		title_key      TEXT NOT NULL,
		title          TEXT NOT NULL,
		chapter_number TEXT NOT NULL,
		downloaded_at  INTEGER NOT NULL,
		PRIMARY KEY (title_key, chapter_number)
	);
	CREATE INDEX IF NOT EXISTS idx_chapter_downloads_at
		ON chapter_downloads (downloaded_at DESC);
	CREATE INDEX IF NOT EXISTS idx_chapter_downloads_title_key
		ON chapter_downloads (title_key, downloaded_at DESC);
	PRAGMA user_version = 11;
	`
	_, err := s.conn.Exec(schema)
	if err != nil {
		return err
	}

	columns, err := s.conn.Query("PRAGMA table_info(manga_chapter_stats)")
	if err != nil {
		return fmt.Errorf("read chapter stats schema: %w", err)
	}
	defer columns.Close()

	hasLastRefresh := false
	hasLastCheckedChapter := false
	hasLastCheckedVolume := false
	for columns.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt interface{}
		if err := columns.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return fmt.Errorf("read chapter stats column: %w", err)
		}
		if name == "last_refresh" {
			hasLastRefresh = true
		}
		if name == "last_checked_chapter" {
			hasLastCheckedChapter = true
		}
		if name == "last_checked_volume" {
			hasLastCheckedVolume = true
		}
	}
	if err := columns.Err(); err != nil {
		return fmt.Errorf("read chapter stats columns: %w", err)
	}
	if !hasLastRefresh {
		if _, err := s.conn.Exec("ALTER TABLE manga_chapter_stats ADD COLUMN last_refresh TEXT NOT NULL DEFAULT ''"); err != nil {
			return fmt.Errorf("add last_refresh column: %w", err)
		}
	}
	if !hasLastCheckedChapter {
		if _, err := s.conn.Exec("ALTER TABLE manga_chapter_stats ADD COLUMN last_checked_chapter REAL NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("add last_checked_chapter column: %w", err)
		}
	}
	if !hasLastCheckedVolume {
		if _, err := s.conn.Exec("ALTER TABLE manga_chapter_stats ADD COLUMN last_checked_volume REAL NOT NULL DEFAULT 0"); err != nil {
			return fmt.Errorf("add last_checked_volume column: %w", err)
		}
	}

	titleColumns, err := s.conn.Query("PRAGMA table_info(manga_title)")
	if err != nil {
		return fmt.Errorf("read manga title schema: %w", err)
	}
	hasSelectedEnglishTitle := false
	for titleColumns.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt interface{}
		if err := titleColumns.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			titleColumns.Close()
			return fmt.Errorf("read manga title column: %w", err)
		}
		if name == "selected_english_title" {
			hasSelectedEnglishTitle = true
		}
	}
	if err := titleColumns.Err(); err != nil {
		titleColumns.Close()
		return fmt.Errorf("read manga title columns: %w", err)
	}
	if err := titleColumns.Close(); err != nil {
		return fmt.Errorf("close manga title schema: %w", err)
	}
	if !hasSelectedEnglishTitle {
		if _, err := s.conn.Exec("ALTER TABLE manga_title ADD COLUMN selected_english_title TEXT NOT NULL DEFAULT ''"); err != nil {
			return fmt.Errorf("add selected English title column: %w", err)
		}
	}
	return nil
}

type ChapterStats struct {
	Title              string
	Site               string
	URL                string
	Total              int
	Downloaded         int
	NotDownloaded      int
	LastRefresh        string
	LastCheckedChapter float64
	LastCheckedVolume  float64
}

// rowMeta is the persistent form of a MangaInfo record inside the database.
type rowMeta struct {
	ID                     int64
	MangaDexID             string
	PrimaryTitle           string
	SelectedEnglishTitle   string
	TitleJSON              string
	AltTitlesJSON          string
	DescriptionJSON        string
	OriginalLanguage       string
	PublicationDemographic string
	Year                   *int
	ContentRating          string
	Status                 string
	TagsJSON               string
	Author                 string
	Artist                 string
	CoverURL               string
	URL                    string
}

const rowColumns = `id, mangadex_id, primary_title, selected_english_title, title_json, alt_titles_json,
	description_json, original_language, publication_demographic, year, content_rating,
	status, tags_json, author, artist, cover_url, url`

func scanRow(row interface {
	Scan(dest ...interface{}) error
}) (*rowMeta, error) {
	var m rowMeta
	if err := row.Scan(&m.ID, &m.MangaDexID, &m.PrimaryTitle, &m.SelectedEnglishTitle, &m.TitleJSON,
		&m.AltTitlesJSON, &m.DescriptionJSON, &m.OriginalLanguage,
		&m.PublicationDemographic, &m.Year, &m.ContentRating, &m.Status,
		&m.TagsJSON, &m.Author, &m.Artist, &m.CoverURL, &m.URL); err != nil {
		return nil, err
	}
	return &m, nil
}

func rowToInfo(m *rowMeta) (*MangaInfo, error) {
	info := &MangaInfo{
		ID:                     m.MangaDexID,
		SelectedEnglishTitle:   m.SelectedEnglishTitle,
		OriginalLanguage:       m.OriginalLanguage,
		PublicationDemographic: m.PublicationDemographic,
		Year:                   m.Year,
		ContentRating:          m.ContentRating,
		Status:                 m.Status,
		Author:                 m.Author,
		Artist:                 m.Artist,
		CoverURL:               m.CoverURL,
		URL:                    m.URL,
		Title:                  map[string]string{},
		Description:            map[string]string{},
		AltTitles:              []map[string]string{},
		Tags:                   []TagInfo{},
	}
	_ = json.Unmarshal([]byte(m.TitleJSON), &info.Title)
	_ = json.Unmarshal([]byte(m.AltTitlesJSON), &info.AltTitles)
	_ = json.Unmarshal([]byte(m.DescriptionJSON), &info.Description)
	_ = json.Unmarshal([]byte(m.TagsJSON), &info.Tags)
	if len(info.EnglishTitleCandidates()) > 0 && !info.hasEnglishTitleCandidate(info.SelectedEnglishTitle) {
		info.SelectedEnglishTitle = ""
	}
	if info.Title == nil {
		info.Title = map[string]string{}
	}
	if info.Description == nil {
		info.Description = map[string]string{}
	}
	return info, nil
}

// marshalledInfo converts a MangaInfo into its persistent row form.
func marshalledInfo(info *MangaInfo) *rowMeta {
	titleJSON, _ := json.Marshal(info.Title)
	altJSON, _ := json.Marshal(info.AltTitles)
	descJSON, _ := json.Marshal(info.Description)
	tagsJSON, _ := json.Marshal(info.Tags)
	return &rowMeta{
		MangaDexID:             info.ID,
		PrimaryTitle:           info.PrimaryEnglishTitle(),
		SelectedEnglishTitle:   info.SelectedEnglishTitle,
		TitleJSON:              string(titleJSON),
		AltTitlesJSON:          string(altJSON),
		DescriptionJSON:        string(descJSON),
		OriginalLanguage:       info.OriginalLanguage,
		PublicationDemographic: info.PublicationDemographic,
		Year:                   info.Year,
		ContentRating:          info.ContentRating,
		Status:                 info.Status,
		TagsJSON:               string(tagsJSON),
		Author:                 info.Author,
		Artist:                 info.Artist,
		CoverURL:               info.CoverURL,
		URL:                    info.URL,
	}
}

// SetTitleAlias records that a bookmarked manga title corresponds to a given
// MangaDex title ID. The mapping lets later lookups by the exact bookmarked
// title succeed even when that title differs from the stored primary (English)
// title, so a title resolved once is always served from the local database
// afterwards.
func (s *Store) SetTitleAlias(title, id string) error {
	title = strings.TrimSpace(title)
	if title == "" || id == "" {
		return fmt.Errorf("cannot alias an empty title or id")
	}
	return s.withWriteTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO manga_title_lookup (lookup_title, mangadex_id, updated_at)
			VALUES (?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(lookup_title) DO UPDATE SET
				mangadex_id = excluded.mangadex_id,
				updated_at = CURRENT_TIMESTAMP`, title, id)
		if err != nil {
			return fmt.Errorf("store title alias %q -> %s: %w", title, id, err)
		}
		return nil
	})
}

// LookupByTitle finds the best-matching local MangaDex record for a manga
// title. It matches case-insensitively against the exact bookmarked title map
// first, then the primary (English) title, then falls back to any stored title /
// alt title. Returns nil when no local record matches.
func (s *Store) LookupByTitle(title string) (*MangaInfo, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, fmt.Errorf("empty title for mangadex lookup")
	}

	var id string
	err := s.conn.QueryRow(`SELECT mangadex_id FROM manga_title_lookup
		WHERE lookup_title = ? COLLATE NOCASE`, title).Scan(&id)
	if err == nil {
		return s.LookupByID(id)
	}
	if err != sql.ErrNoRows {
		return nil, fmt.Errorf("lookup %q in mangadex alias table: %w", title, err)
	}

	query := fmt.Sprintf(`SELECT %s FROM manga_title
		WHERE lower(primary_title) = lower(?) OR lower(title_json) LIKE lower(?)
		   OR lower(alt_titles_json) LIKE lower(?)
		ORDER BY CASE WHEN lower(primary_title) = lower(?) THEN 0 ELSE 1 END
		LIMIT 1`, rowColumns)
	like := "%" + title + "%"
	row := s.conn.QueryRow(query, title, like, like, title)

	m, err := scanRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup %q in mangadex db: %w", title, err)
	}
	return rowToInfo(m)
}

// LookupByID finds a local record by its MangaDex manga ID.
func (s *Store) LookupByID(id string) (*MangaInfo, error) {
	query := fmt.Sprintf(`SELECT %s FROM manga_title WHERE mangadex_id = ?`, rowColumns)
	row := s.conn.QueryRow(query, id)

	m, err := scanRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup mangadex id %s: %w", id, err)
	}
	return rowToInfo(m)
}

// LookupManualMetadata returns manually entered metadata for one bookmark.
func (s *Store) LookupManualMetadata(key string) (*MangaInfo, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("cannot look up manual metadata without a manga key")
	}
	var data string
	err := s.conn.QueryRow(`SELECT info_json FROM manga_manual_metadata WHERE manga_key = ?`, key).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup manual metadata: %w", err)
	}
	var info MangaInfo
	if err := json.Unmarshal([]byte(data), &info); err != nil {
		return nil, fmt.Errorf("decode manual metadata: %w", err)
	}
	if info.Title == nil {
		info.Title = map[string]string{}
	}
	if info.Description == nil {
		info.Description = map[string]string{}
	}
	info.ID = ""
	info.SelectedEnglishTitle = ""
	return &info, nil
}

// UpsertManualMetadata stores user-entered metadata without changing any
// MangaDex title record.
func (s *Store) UpsertManualMetadata(key string, info *MangaInfo) error {
	key = strings.TrimSpace(key)
	if key == "" || info == nil {
		return fmt.Errorf("manual metadata requires a manga key and metadata")
	}
	storedInfo := *info
	storedInfo.ID = ""
	storedInfo.SelectedEnglishTitle = ""
	data, err := json.Marshal(&storedInfo)
	if err != nil {
		return fmt.Errorf("encode manual metadata: %w", err)
	}
	return s.withWriteTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO manga_manual_metadata (manga_key, info_json, updated_at)
			VALUES (?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(manga_key) DO UPDATE SET
				info_json = excluded.info_json,
				updated_at = CURRENT_TIMESTAMP`, key, string(data))
		if err != nil {
			return fmt.Errorf("store manual metadata: %w", err)
		}
		return nil
	})
}

// DeleteManualMetadata makes a bookmark use its MangaDex metadata source again.
func (s *Store) DeleteManualMetadata(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("cannot delete manual metadata without a manga key")
	}
	return s.withWriteTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM manga_manual_metadata WHERE manga_key = ?`, key); err != nil {
			return fmt.Errorf("delete manual metadata: %w", err)
		}
		return nil
	})
}

// Upsert stores (or updates) MangaDex title information keyed by manga ID.
func (s *Store) Upsert(info *MangaInfo) error {
	if info == nil || info.ID == "" {
		return fmt.Errorf("cannot store mangadex info without an ID")
	}
	storedInfo := *info
	if len(storedInfo.EnglishTitleCandidates()) > 0 && !storedInfo.hasEnglishTitleCandidate(storedInfo.SelectedEnglishTitle) {
		storedInfo.SelectedEnglishTitle = ""
	}
	if storedInfo.SelectedEnglishTitle == "" {
		existing, err := s.LookupByID(info.ID)
		if err != nil {
			return err
		}
		if existing != nil {
			if storedInfo.hasEnglishTitleCandidate(existing.SelectedEnglishTitle) ||
				len(storedInfo.EnglishTitleCandidates()) == 0 {
				storedInfo.SelectedEnglishTitle = existing.SelectedEnglishTitle
			}
		}
	}
	m := marshalledInfo(&storedInfo)

	return s.withWriteTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO manga_title
			(mangadex_id, primary_title, selected_english_title, title_json, alt_titles_json, description_json,
			 original_language, publication_demographic, year, content_rating, status,
			 tags_json, author, artist, cover_url, url, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(mangadex_id) DO UPDATE SET
				primary_title = excluded.primary_title,
				selected_english_title = excluded.selected_english_title,
				title_json = excluded.title_json,
				alt_titles_json = excluded.alt_titles_json,
				description_json = excluded.description_json,
				original_language = excluded.original_language,
				publication_demographic = excluded.publication_demographic,
				year = excluded.year,
				content_rating = excluded.content_rating,
				status = excluded.status,
				tags_json = excluded.tags_json,
				author = excluded.author,
				artist = excluded.artist,
				cover_url = excluded.cover_url,
				url = excluded.url,
				updated_at = CURRENT_TIMESTAMP`,
			m.MangaDexID, m.PrimaryTitle, m.SelectedEnglishTitle, m.TitleJSON, m.AltTitlesJSON, m.DescriptionJSON,
			m.OriginalLanguage, m.PublicationDemographic, m.Year, m.ContentRating, m.Status,
			m.TagsJSON, m.Author, m.Artist, m.CoverURL, m.URL)
		if err != nil {
			return fmt.Errorf("upsert mangadex info %s: %w", info.ID, err)
		}
		return nil
	})
}

func (s *Store) UpsertChapterStats(key string, stats ChapterStats) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("cannot store chapter stats without a manga key")
	}
	if stats.Total < 0 || stats.Downloaded < 0 || stats.NotDownloaded < 0 {
		return fmt.Errorf("chapter counts cannot be negative")
	}
	if stats.Downloaded > stats.Total || stats.Downloaded+stats.NotDownloaded != stats.Total {
		return fmt.Errorf("chapter counts must add up to the total")
	}

	return s.withWriteTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO manga_chapter_stats
			(manga_key, title, site, url, total_chapters, downloaded_chapters,
			 not_downloaded_chapters, last_refresh, last_checked_chapter,
			 last_checked_volume, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(manga_key) DO UPDATE SET
				title = excluded.title,
				site = excluded.site,
				url = excluded.url,
				total_chapters = excluded.total_chapters,
				downloaded_chapters = excluded.downloaded_chapters,
				not_downloaded_chapters = excluded.not_downloaded_chapters,
				last_refresh = excluded.last_refresh,
				updated_at = CURRENT_TIMESTAMP`,
			key, stats.Title, stats.Site, stats.URL, stats.Total,
			stats.Downloaded, stats.NotDownloaded, stats.LastRefresh,
			stats.LastCheckedChapter, stats.LastCheckedVolume)
		if err != nil {
			return fmt.Errorf("store chapter stats for %s: %w", key, err)
		}
		return nil
	})
}

func (s *Store) LookupChapterStats(key string) (*ChapterStats, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, nil
	}

	var stats ChapterStats
	err := s.conn.QueryRow(`SELECT title, site, url, total_chapters,
		downloaded_chapters, not_downloaded_chapters, last_refresh,
		last_checked_chapter, last_checked_volume
		FROM manga_chapter_stats WHERE manga_key = ?`, key).Scan(
		&stats.Title,
		&stats.Site,
		&stats.URL,
		&stats.Total,
		&stats.Downloaded,
		&stats.NotDownloaded,
		&stats.LastRefresh,
		&stats.LastCheckedChapter,
		&stats.LastCheckedVolume,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup chapter stats for %s: %w", key, err)
	}
	return &stats, nil
}

// AdvanceChapterCheck records that every chapter up to chapter has been
// checked for the given title. The stored value never moves backwards, so a
// later check can resume after the highest checked chapter. A missing chapter
// stats row is created with zero counts so the cursor can persist before the
// first remote refresh.
func (s *Store) AdvanceChapterCheck(key string, chapter float64) error {
	key = strings.TrimSpace(key)
	if key == "" || chapter <= 0 {
		return nil
	}
	return s.withWrite(func() error {
		_, err := s.conn.Exec(`INSERT INTO manga_chapter_stats
		(manga_key, total_chapters, downloaded_chapters, not_downloaded_chapters,
		 last_checked_chapter, updated_at)
		VALUES (?, 0, 0, 0, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(manga_key) DO UPDATE SET
			last_checked_chapter = CASE
				WHEN last_checked_chapter < excluded.last_checked_chapter
				THEN excluded.last_checked_chapter
				ELSE last_checked_chapter
			END,
			updated_at = CURRENT_TIMESTAMP`,
			key, chapter)
		if err != nil {
			return fmt.Errorf("advance chapter check for %s: %w", key, err)
		}
		return nil
	})
}

// AdvanceVolumeCheck records that every volume up to volume has been checked
// for the given title. Volume archives use a separate cursor from numbered
// chapters because a volume number and a chapter number are not comparable. The
// stored value never moves backwards.
func (s *Store) AdvanceVolumeCheck(key string, volume float64) error {
	key = strings.TrimSpace(key)
	if key == "" || volume <= 0 {
		return nil
	}
	return s.withWrite(func() error {
		_, err := s.conn.Exec(`INSERT INTO manga_chapter_stats
		(manga_key, total_chapters, downloaded_chapters, not_downloaded_chapters,
		 last_checked_volume, updated_at)
		VALUES (?, 0, 0, 0, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(manga_key) DO UPDATE SET
			last_checked_volume = CASE
				WHEN last_checked_volume < excluded.last_checked_volume
				THEN excluded.last_checked_volume
				ELSE last_checked_volume
			END,
			updated_at = CURRENT_TIMESTAMP`,
			key, volume)
		if err != nil {
			return fmt.Errorf("advance volume check for %s: %w", key, err)
		}
		return nil
	})
}

// Count returns the number of stored title records.
func (s *Store) Count() (int, error) {
	var n int
	err := s.conn.QueryRow(`SELECT COUNT(*) FROM manga_title`).Scan(&n)
	return n, err
}

// Backup writes a consistent snapshot of the database to dest using
// SQLite's VACUUM INTO.
func (s *Store) Backup(dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return fmt.Errorf("create backup directory: %w", err)
	}
	quoted := strings.ReplaceAll(dest, "'", "''")
	if _, err := s.conn.Exec(fmt.Sprintf("VACUUM INTO '%s'", quoted)); err != nil {
		return fmt.Errorf("backup Kansho database: %w", err)
	}
	return nil
}

// IntegrityCheck runs PRAGMA integrity_check and returns its result.
func (s *Store) IntegrityCheck() (string, error) {
	var result string
	err := s.conn.QueryRow("PRAGMA integrity_check").Scan(&result)
	if err != nil {
		return "", fmt.Errorf("integrity check: %w", err)
	}
	return result, nil
}

// Compact optimizes and shrinks the database file.
func (s *Store) Compact() error {
	if _, err := s.conn.Exec("PRAGMA optimize"); err != nil {
		return fmt.Errorf("optimize Kansho database: %w", err)
	}
	if _, err := s.conn.Exec("VACUUM"); err != nil {
		return fmt.Errorf("vacuum Kansho database: %w", err)
	}
	return nil
}

// ValidateSchema checks that a SQLite file has the expected manga_title schema
// and passes an integrity check. This is used before a restore to avoid
// importing a corrupt or incompatible file.
func ValidateSchema(dbPath string) error {
	conn, err := sql.Open("sqlite", dbPath+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return fmt.Errorf("open candidate database: %w", err)
	}
	defer conn.Close()

	var integ string
	if err := conn.QueryRow("PRAGMA integrity_check").Scan(&integ); err != nil || integ != "ok" {
		if err == nil {
			err = fmt.Errorf("integrity check returned %q", integ)
		}
		return fmt.Errorf("candidate database failed integrity check: %w", err)
	}

	rows, err := conn.Query("PRAGMA table_info(manga_title)")
	if err != nil {
		return fmt.Errorf("candidate database has no manga_title table: %w", err)
	}
	defer rows.Close()

	expected := map[string]bool{
		"primary_title": false, "title_json": false, "alt_titles_json": false,
		"description_json": false, "mangadex_id": false,
	}
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt interface{}
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return fmt.Errorf("read candidate schema: %w", err)
		}
		if _, ok := expected[name]; ok {
			expected[name] = true
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read candidate schema: %w", err)
	}

	for col, present := range expected {
		if !present {
			return fmt.Errorf("candidate database is missing column %q in manga_title (incompatible schema)", col)
		}
	}
	return nil
}

// Restore replaces the current database with the file at src. The source must
// pass schema validation and an integrity check first. The current database is
// backed up to a timestamped file inside the config directory before the swap
// so a bad restore is never destructive.
func (s *Store) Restore(src string) (restoreErr error) {
	if err := ValidateSchema(src); err != nil {
		return fmt.Errorf("restore rejected: %w", err)
	}

	safetyBackup := filepath.Join(filepath.Dir(s.path), PreRestoreFileName)
	_ = s.Backup(safetyBackup)

	tempPath := s.path + ".restore"
	if err := os.MkdirAll(filepath.Dir(tempPath), 0755); err != nil {
		return fmt.Errorf("prepare restore directory: %w", err)
	}
	if err := s.conn.Close(); err != nil {
		return fmt.Errorf("close current database: %w", err)
	}
	s.conn = nil
	reopenOnReturn := true
	defer func() {
		if !reopenOnReturn {
			return
		}
		conn, err := sql.Open("sqlite", s.path+sqliteDSN)
		if err == nil {
			err = conn.Ping()
		}
		if err != nil {
			if conn != nil {
				_ = conn.Close()
			}
			reopenErr := fmt.Errorf("reopen database after failed restore: %w", err)
			if restoreErr == nil {
				restoreErr = reopenErr
			} else {
				restoreErr = fmt.Errorf("%v; %w", restoreErr, reopenErr)
			}
			return
		}
		s.conn = conn
	}()

	srcContent, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("read restore source: %w", err)
	}
	if err := os.RemoveAll(tempPath); err != nil {
		return fmt.Errorf("clear temp restore path: %w", err)
	}
	if err := os.WriteFile(tempPath, srcContent, 0644); err != nil {
		return fmt.Errorf("stage restored database: %w", err)
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("install restored database: %w", err)
	}

	// Re-open and validate the restored database.
	conn, err := sql.Open("sqlite", s.path+sqliteDSN)
	if err != nil {
		return fmt.Errorf("reopen restored database: %w", err)
	}
	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return fmt.Errorf("ping restored database: %w", err)
	}
	s.conn = conn
	reopenOnReturn = false
	result, err := s.IntegrityCheck()
	if err != nil {
		return fmt.Errorf("validate restored database: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("restored database failed integrity check: %s", result)
	}
	// Keep older backups usable: add any newer tables (e.g. the title alias
	// table) that the restored file may be missing.
	if err := s.EnsureSchema(); err != nil {
		return fmt.Errorf("upgrade restored database schema: %w", err)
	}
	return nil
}

// GetMetadataPromptAllowed reports whether the prompt to link a manga to
// MangaDex metadata is allowed for the given manga key. Returns true by
// default when no preference is stored.
func (s *Store) GetMetadataPromptAllowed(key string) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return true, nil
	}
	var v int
	err := s.conn.QueryRow(`SELECT prompt_mangadex_metadata FROM manga_metadata_prefs WHERE manga_key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return true, nil
	}
	if err != nil {
		return true, err
	}
	return v == 1, nil
}

// SetMetadataPromptAllowed stores the prompt preference for a manga key.
func (s *Store) SetMetadataPromptAllowed(key string, allowed bool) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	val := 0
	if allowed {
		val = 1
	}
	return s.withWriteTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO manga_metadata_prefs (manga_key, prompt_mangadex_metadata, updated_at)
			VALUES (?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(manga_key) DO UPDATE SET prompt_mangadex_metadata = excluded.prompt_mangadex_metadata, updated_at = CURRENT_TIMESTAMP`, key, val)
		return err
	})
}

// GetCoverCache returns cached cover JPEG bytes for a MangaDex ID.
func (s *Store) GetCoverCache(id string) ([]byte, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, nil
	}
	var b []byte
	err := s.conn.QueryRow(`SELECT cover_jpeg FROM manga_cover_cache WHERE mangadex_id = ?`, id).Scan(&b)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

// CachedCover is a saved MangaDex title with optional cover URL and image data.
type CachedCover struct {
	MangaID  string
	Title    string
	CoverURL string
	JPEG     []byte
}

// ListCoverCache returns saved MangaDex titles and cached covers, ordered by title.
func (s *Store) ListCoverCache() ([]CachedCover, error) {
	rows, err := s.conn.Query(`SELECT c.mangadex_id,
		COALESCE(m.primary_title, ''), COALESCE(m.title_json, '{}'), COALESCE(m.alt_titles_json, '[]'),
		COALESCE(NULLIF(m.cover_url, ''), c.cover_url), c.cover_jpeg
		FROM manga_cover_cache c
		LEFT JOIN manga_title m ON m.mangadex_id = c.mangadex_id
		UNION ALL
		SELECT m.mangadex_id, m.primary_title, m.title_json, m.alt_titles_json, m.cover_url, NULL
		FROM manga_title m
		LEFT JOIN manga_cover_cache c ON c.mangadex_id = m.mangadex_id
		WHERE c.mangadex_id IS NULL
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var covers []CachedCover
	for rows.Next() {
		var cover CachedCover
		var primaryTitle, titleJSON, altTitlesJSON string
		if err := rows.Scan(&cover.MangaID, &primaryTitle, &titleJSON, &altTitlesJSON, &cover.CoverURL, &cover.JPEG); err != nil {
			return nil, err
		}
		cover.Title = storedCoverTitle(primaryTitle, titleJSON, altTitlesJSON)
		covers = append(covers, cover)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return covers, nil
}

func storedCoverTitle(primaryTitle, titleJSON, altTitlesJSON string) string {
	var titles map[string]string
	_ = json.Unmarshal([]byte(titleJSON), &titles)
	if title := strings.TrimSpace(titles["en"]); title != "" {
		return title
	}
	var altTitles []map[string]string
	_ = json.Unmarshal([]byte(altTitlesJSON), &altTitles)
	for _, alternate := range altTitles {
		if title := strings.TrimSpace(alternate["en"]); title != "" {
			return title
		}
	}
	if title := strings.TrimSpace(primaryTitle); title != "" {
		return title
	}
	languages := make([]string, 0, len(titles))
	for language := range titles {
		languages = append(languages, language)
	}
	sort.Strings(languages)
	for _, language := range languages {
		if title := strings.TrimSpace(titles[language]); title != "" {
			return title
		}
	}
	for _, alternate := range altTitles {
		languages = languages[:0]
		for language := range alternate {
			languages = append(languages, language)
		}
		sort.Strings(languages)
		for _, language := range languages {
			if title := strings.TrimSpace(alternate[language]); title != "" {
				return title
			}
		}
	}
	return "Untitled manga"
}

// SetCoverCache stores cover JPEG bytes for a MangaDex ID.
func (s *Store) SetCoverCache(id string, data []byte, coverURL string) error {
	id = strings.TrimSpace(id)
	if id == "" || len(data) == 0 {
		return nil
	}
	return s.withWriteTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO manga_cover_cache (mangadex_id, cover_jpeg, cover_url, updated_at)
			VALUES (?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(mangadex_id) DO UPDATE SET cover_jpeg = excluded.cover_jpeg, cover_url = excluded.cover_url, updated_at = CURRENT_TIMESTAMP`, id, data, coverURL)
		return err
	})
}

func (s *Store) Platform() string {
	if strings.TrimSpace(s.platform) == "" {
		return "linux"
	}
	return s.platform
}
