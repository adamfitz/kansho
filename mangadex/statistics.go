package mangadex

import (
	"fmt"
	"sort"
	"strings"

	"kansho/models"
)

type Statistics struct {
	TotalTitles    int
	MangaCount     int
	WebtoonCount   int
	OtherTypeCount int
	StatusCounts   []StatusCount
	SiteCounts     []NameCount
	Metadata       MetadataStats
}

type StatusCount struct {
	Status string
	Count  int
}

type NameCount struct {
	Name  string
	Count int
}

type MetadataStats struct {
	TitlesWithMetadata int
	MangaDex           int
	Manual             int
	NoMetadata         int
}

type MetadataVerificationFailure struct {
	MangaKey string
	Title    string
	Type     string
	Site     string
	Location string
	FilePath string
	FileName string
	Error    string
}

type MetadataFailureGroup struct {
	Title    string
	Type     string
	Site     string
	Location string
	MangaKey string
	Failures []MetadataVerificationFailure
}

func (s *Store) CollectStatistics() (Statistics, error) {
	bookmarks, err := s.LoadBookmarks()
	if err != nil {
		return Statistics{}, err
	}
	stats := Statistics{TotalTitles: len(bookmarks.Manga)}

	statusMap := map[string]int{}
	siteMap := map[string]int{}
	typeSetManga := 0
	typeSetWebtoon := 0
	other := 0

	statuses, err := s.BookmarkStatuses(bookmarks.Manga)
	if err != nil {
		return Statistics{}, err
	}

	manualKeys, err := s.manualMetadataKeys()
	if err != nil {
		return Statistics{}, err
	}
	mangadexKeys, err := s.linkedMangaDexKeys(bookmarks.Manga)
	if err != nil {
		return Statistics{}, err
	}

	for i, b := range bookmarks.Manga {
		typ := strings.ToLower(strings.TrimSpace(b.Type))
		switch typ {
		case "manga":
			typeSetManga++
		case "webtoon":
			typeSetWebtoon++
		default:
			other++
		}

		site := strings.TrimSpace(b.Site)
		if site == "" {
			site = "(local)"
		}
		siteMap[site]++

		status := strings.TrimSpace(statuses[i])
		if status == "" {
			status = "unknown"
		}
		statusMap[strings.ToLower(status)]++

		key := mangaSourceKeyForBookmark(b)
		hasManual := manualKeys[key]
		hasDex := mangadexKeys[key]
		switch {
		case hasManual:
			stats.Metadata.Manual++
			stats.Metadata.TitlesWithMetadata++
		case hasDex:
			stats.Metadata.MangaDex++
			stats.Metadata.TitlesWithMetadata++
		default:
			stats.Metadata.NoMetadata++
		}
	}

	stats.MangaCount = typeSetManga
	stats.WebtoonCount = typeSetWebtoon
	stats.OtherTypeCount = other
	stats.StatusCounts = sortedStatusCounts(statusMap)
	stats.SiteCounts = sortedNameCounts(siteMap)
	return stats, nil
}

func sortedStatusCounts(m map[string]int) []StatusCount {
	out := make([]StatusCount, 0, len(m))
	for k, v := range m {
		out = append(out, StatusCount{Status: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return out[i].Status < out[j].Status
		}
		return out[i].Count > out[j].Count
	})
	return out
}

func sortedNameCounts(m map[string]int) []NameCount {
	out := make([]NameCount, 0, len(m))
	for k, v := range m {
		out = append(out, NameCount{Name: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].Count > out[j].Count
	})
	return out
}

func (s *Store) manualMetadataKeys() (map[string]bool, error) {
	rows, err := s.conn.Query(`SELECT manga_key FROM manga_manual_metadata WHERE trim(info_json) <> '' AND info_json <> '{}'`)
	if err != nil {
		return nil, fmt.Errorf("list manual metadata keys: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("read manual metadata key: %w", err)
		}
		out[strings.TrimSpace(key)] = true
	}
	return out, rows.Err()
}

func (s *Store) linkedMangaDexKeys(bookmarks []models.Bookmarks) (map[string]bool, error) {
	byID, err := s.titleStatusesByID()
	if err != nil {
		return nil, err
	}
	byTitle, err := s.titleStatusesByTitle()
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, b := range bookmarks {
		key := mangaSourceKeyForBookmark(b)
		id := strings.TrimSpace(b.MangaDexID)
		if id != "" {
			if _, ok := byID[id]; ok {
				out[key] = true
				continue
			}
			// ID set but not cached locally still means metadata source is MangaDex.
			out[key] = true
			continue
		}
		if _, ok := byTitle[strings.ToLower(strings.TrimSpace(b.Title))]; ok {
			out[key] = true
		}
	}
	return out, nil
}

func mangaSourceKeyForBookmark(manga models.Bookmarks) string {
	site := strings.ToLower(strings.TrimSpace(manga.Site))
	target := strings.TrimSpace(manga.Url)
	if target == "" {
		target = strings.ToLower(strings.TrimSpace(manga.Title))
	}
	sum := sha256Sum(site + "\x00" + target)
	return sum
}
