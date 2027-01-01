package mangadex

import (
	"fmt"
	"strings"
	"time"
)

type ChapterDownload struct {
	Title         string
	ChapterNumber string
	DownloadedAt  time.Time
}

func downloadTitleKey(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

func (s *Store) RecordChapterDownload(title, chapterNumber string) error {
	title = strings.TrimSpace(title)
	chapterNumber = strings.TrimSpace(chapterNumber)
	if title == "" {
		return fmt.Errorf("record chapter download: title is empty")
	}
	if chapterNumber == "" {
		return fmt.Errorf("record chapter download for %s: chapter number is empty", title)
	}
	key := downloadTitleKey(title)
	now := time.Now().UTC().Unix()

	return s.withWrite(func() error {
		_, err := s.conn.Exec(`INSERT INTO chapter_downloads
			(title_key, title, chapter_number, downloaded_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(title_key, chapter_number) DO UPDATE SET
				title = excluded.title,
				downloaded_at = excluded.downloaded_at`,
			key, title, chapterNumber, now)
		if err != nil {
			return fmt.Errorf("record chapter download for %s: %w", title, err)
		}
		return nil
	})
}

func (s *Store) ListDownloadTitles() ([]string, error) {
	rows, err := s.conn.Query(`SELECT title FROM chapter_downloads ORDER BY lower(title), title`)
	if err != nil {
		return nil, fmt.Errorf("list download titles: %w", err)
	}
	defer rows.Close()

	var titles []string
	seen := map[string]bool{}
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			return nil, fmt.Errorf("read download title: %w", err)
		}
		key := downloadTitleKey(title)
		if seen[key] {
			continue
		}
		seen[key] = true
		titles = append(titles, title)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list download titles: %w", err)
	}
	return titles, nil
}

func (s *Store) ListChapterDownloads(since int64, title string) ([]ChapterDownload, error) {
	query := `SELECT title, chapter_number, downloaded_at FROM chapter_downloads WHERE 1 = 1`
	var args []interface{}
	if since > 0 {
		query += ` AND downloaded_at >= ?`
		args = append(args, since)
	}
	if title = strings.TrimSpace(title); title != "" {
		query += ` AND title_key = ?`
		args = append(args, downloadTitleKey(title))
	}
	query += ` ORDER BY downloaded_at DESC, lower(title), chapter_number`

	rows, err := s.conn.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("list chapter downloads: %w", err)
	}
	defer rows.Close()

	var out []ChapterDownload
	for rows.Next() {
		var item ChapterDownload
		var downloadedAt int64
		if err := rows.Scan(&item.Title, &item.ChapterNumber, &downloadedAt); err != nil {
			return nil, fmt.Errorf("read chapter download: %w", err)
		}
		item.DownloadedAt = time.Unix(downloadedAt, 0).UTC()
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list chapter downloads: %w", err)
	}
	return out, nil
}
