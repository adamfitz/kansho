package mangadex

import (
	"database/sql"
	"fmt"
	"strings"
)

func (s *Store) UpsertMetadataVerificationFailure(f MetadataVerificationFailure, platform string) error {
	platform = normalizePlatform(platform)
	if strings.TrimSpace(f.FilePath) == "" {
		return fmt.Errorf("verification failure requires file path")
	}
	return s.withWriteTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO metadata_verification_failures
			(platform, manga_key, title, type, site, location, file_path, file_name, error, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(platform, file_path) DO UPDATE SET
				manga_key = CASE WHEN excluded.manga_key <> '' THEN excluded.manga_key ELSE manga_key END,
				title = CASE WHEN excluded.title <> '' THEN excluded.title ELSE title END,
				type = CASE WHEN excluded.type <> '' THEN excluded.type ELSE type END,
				site = CASE WHEN excluded.site <> '' THEN excluded.site ELSE site END,
				location = CASE WHEN excluded.location <> '' THEN excluded.location ELSE location END,
				file_name = CASE WHEN excluded.file_name <> '' THEN excluded.file_name ELSE file_name END,
				error = excluded.error,
				updated_at = CURRENT_TIMESTAMP`,
			platform, strings.TrimSpace(f.MangaKey), strings.TrimSpace(f.Title), strings.TrimSpace(f.Type),
			strings.TrimSpace(f.Site), strings.TrimSpace(f.Location), strings.TrimSpace(f.FilePath),
			strings.TrimSpace(f.FileName), strings.TrimSpace(f.Error))
		if err != nil {
			return fmt.Errorf("store metadata verification failure: %w", err)
		}
		return nil
	})
}

func (s *Store) DeleteMetadataVerificationFailure(platform, filePath string) error {
	platform = normalizePlatform(platform)
	filePath = strings.TrimSpace(filePath)
	if filePath == "" {
		return nil
	}
	return s.withWriteTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM metadata_verification_failures WHERE platform = ? AND file_path = ?`, platform, filePath)
		if err != nil {
			return fmt.Errorf("delete metadata verification failure: %w", err)
		}
		return nil
	})
}

func (s *Store) ClearMetadataVerificationFailures(platform string) error {
	platform = normalizePlatform(platform)
	return s.withWriteTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM metadata_verification_failures WHERE platform = ?`, platform)
		if err != nil {
			return fmt.Errorf("clear metadata verification failures: %w", err)
		}
		return nil
	})
}

func (s *Store) ListMetadataVerificationFailures(platform string) ([]MetadataVerificationFailure, error) {
	platform = normalizePlatform(platform)
	rows, err := s.conn.Query(`SELECT manga_key, title, type, site, location, file_path, file_name, error
		FROM metadata_verification_failures WHERE platform = ? ORDER BY lower(title), file_name, file_path`, platform)
	if err != nil {
		return nil, fmt.Errorf("list metadata verification failures: %w", err)
	}
	defer rows.Close()
	out := []MetadataVerificationFailure{}
	for rows.Next() {
		var f MetadataVerificationFailure
		if err := rows.Scan(&f.MangaKey, &f.Title, &f.Type, &f.Site, &f.Location, &f.FilePath, &f.FileName, &f.Error); err != nil {
			return nil, fmt.Errorf("read metadata verification failure: %w", err)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func GroupMetadataFailures(failures []MetadataVerificationFailure) []MetadataFailureGroup {
	order := []string{}
	index := map[string]int{}
	out := []MetadataFailureGroup{}
	for _, f := range failures {
		key := strings.TrimSpace(f.MangaKey)
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(f.Title)) + "\x00" + strings.TrimSpace(f.Location)
		}
		i, ok := index[key]
		if !ok {
			index[key] = len(out)
			order = append(order, key)
			out = append(out, MetadataFailureGroup{Title: f.Title, Type: f.Type, Site: f.Site, Location: f.Location, MangaKey: f.MangaKey})
			i = len(out) - 1
		}
		out[i].Failures = append(out[i].Failures, f)
	}
	_ = order
	return out
}

func normalizePlatform(platform string) string {
	platform = strings.ToLower(strings.TrimSpace(platform))
	if platform == "windows" {
		return "windows"
	}
	return "linux"
}
