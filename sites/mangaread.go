package sites

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"

	"kansho/config"
	"kansho/downloader"

	"github.com/PuerkitoBio/goquery"
)

type MangareadSite struct{}

var _ downloader.SitePlugin = (*MangareadSite)(nil)

var mangareadChapterNumRe = regexp.MustCompile(`/chapter-([0-9]+(?:[.-][0-9]+)*)/?$`)

func (m *MangareadSite) GetSiteName() string { return "mangaread" }
func (m *MangareadSite) GetDomain() string   { return "www.mangaread.org" }
func (m *MangareadSite) NeedsCFBypass() bool { return false }

func (m *MangareadSite) GetChapterExtractionMethod() *downloader.ChapterExtractionMethod {
	return &downloader.ChapterExtractionMethod{
		Type:         "custom",
		WaitSelector: "li.wp-manga-chapter a",
		CustomParser: func(html string) (map[string]string, error) {
			doc, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(html)))
			if err != nil {
				return nil, fmt.Errorf("failed to parse mangaread chapter list: %w", err)
			}
			result := make(map[string]string)
			parsed := 0
			doc.Find("li.wp-manga-chapter a").Each(func(_ int, s *goquery.Selection) {
				href, _ := s.Attr("href")
				href = strings.TrimSpace(href)
				if href == "" {
					return
				}
				match := mangareadChapterNumRe.FindStringSubmatch(href)
				num := ""
				if len(match) >= 2 {
					num = strings.ReplaceAll(match[1], "-", ".")
				}
				data := map[string]string{
					"num":  num,
					"url":  href,
					"text": strings.TrimSpace(s.Text()),
				}
				filename := m.NormalizeChapterFilename(data)
				result[filename] = m.NormalizeChapterURL(href, "")
				parsed++
			})
			if parsed == 0 {
				return nil, fmt.Errorf("no wp-manga-chapter links found in mangaread HTML")
			}
			return result, nil
		},
	}
}

func (m *MangareadSite) GetImageExtractionMethod() *downloader.ImageExtractionMethod {
	return &downloader.ImageExtractionMethod{
		Type: "custom",
		CustomParser: func(html string) ([]string, error) {
			doc, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(html)))
			if err != nil {
				return nil, fmt.Errorf("failed to parse mangaread reading page: %w", err)
			}
			var imageURLs []string
			seen := make(map[string]bool)
			doc.Find("div.reading-content img").Each(func(_ int, s *goquery.Selection) {
				src := strings.TrimSpace(s.AttrOr("data-src", ""))
				if src == "" {
					src = strings.TrimSpace(s.AttrOr("src", ""))
				}
				if src == "" || strings.HasPrefix(src, "data:") {
					return
				}
				if !strings.Contains(src, "/wp-content/uploads/") {
					return
				}
				if seen[src] {
					return
				}
				seen[src] = true
				imageURLs = append(imageURLs, src)
			})
			if len(imageURLs) == 0 {
				return nil, fmt.Errorf("no reading-content images found in mangaread HTML")
			}
			return imageURLs, nil
		},
	}
}

func (m *MangareadSite) NormalizeChapterURL(rawURL, baseURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
		return rawURL
	}
	if strings.HasPrefix(rawURL, "//") {
		return "https:" + rawURL
	}
	if !strings.HasPrefix(rawURL, "/") {
		rawURL = "/" + rawURL
	}
	return "https://www.mangaread.org" + rawURL
}

func (m *MangareadSite) NormalizeChapterFilename(data map[string]string) string {
	num := strings.TrimSpace(data["num"])
	if num == "" {
		num = strings.TrimSpace(data["text"])
	}
	// extract number from text like "Chapter 54.1"
	if num != "" {
		re := regexp.MustCompile(`(?i)chapter\s*([0-9]+(?:[.-][0-9]+)*)`)
		if match := re.FindStringSubmatch(num); len(match) >= 2 {
			num = strings.ReplaceAll(match[1], "-", ".")
		}
	}
	if num == "" {
		sanitized := strings.ToLower(strings.TrimSpace(data["text"]))
		sanitized = regexp.MustCompile(`[^a-z0-9.]+`).ReplaceAllString(sanitized, "-")
		sanitized = strings.Trim(sanitized, "-")
		if sanitized == "" {
			sanitized = "chapter"
		}
		log.Printf("[Mangaread] WARNING: Could not parse chapter number from: %+v", data)
		return sanitized + ".cbz"
	}

	num = strings.ReplaceAll(num, "-", ".")
	parts := strings.SplitN(num, ".", 2)
	intPart := parts[0]
	filename := fmt.Sprintf("ch%03s", intPart)
	if len(parts) == 2 && parts[1] != "" {
		filename += "." + parts[1]
	}
	log.Printf("[Mangaread] Normalized: %s → %s.cbz", data["num"], filename)
	return filename + ".cbz"
}

func MangareadDownloadChapters(ctx context.Context, manga *config.Bookmarks, progressCallback func(string, float64, int, int, int)) error {
	site := &MangareadSite{}
	cfg := &downloader.DownloadConfig{Manga: manga, Site: site, ProgressCallback: progressCallback}
	manager := downloader.NewManager(cfg)
	return manager.Download(ctx)
}
