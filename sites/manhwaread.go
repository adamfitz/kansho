package sites

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"

	"kansho/config"
	"kansho/downloader"

	"github.com/PuerkitoBio/goquery"
)

type ManhwaReadSite struct{}

var _ downloader.SitePlugin = (*ManhwaReadSite)(nil)

var manhwaReadChapterRe = regexp.MustCompile(`/chapter-([0-9]+)(?:\.([0-9]+)|x([0-9]+))?(?:-[^/]*)?/?$`)
var manhwaReadChapterDataRe = regexp.MustCompile(`(?s)var\s+chapterData\s*=\s*(\{.*?\});`)

func (m *ManhwaReadSite) GetSiteName() string { return "manhwaread" }
func (m *ManhwaReadSite) GetDomain() string   { return "manhwaread.com" }
func (m *ManhwaReadSite) NeedsCFBypass() bool { return false }

func (m *ManhwaReadSite) GetChapterExtractionMethod() *downloader.ChapterExtractionMethod {
	return &downloader.ChapterExtractionMethod{
		Type:         "custom",
		WaitSelector: "#chaptersList a.chapter-item",
		CustomParser: parseManhwaReadChapters,
	}
}

func (m *ManhwaReadSite) GetImageExtractionMethod() *downloader.ImageExtractionMethod {
	return &downloader.ImageExtractionMethod{
		Type:         "custom",
		CustomParser: parseManhwaReadImages,
	}
}

func parseManhwaReadChapters(html string) (map[string]string, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(html)))
	if err != nil {
		return nil, fmt.Errorf("manhwaread: failed to parse chapter list: %w", err)
	}

	result := make(map[string]string)
	doc.Find("#chaptersList a.chapter-item").Each(func(_ int, s *goquery.Selection) {
		href, exists := s.Attr("href")
		if !exists {
			return
		}

		label := strings.TrimSpace(s.Find(".chapter-item__name").Text())
		if label == "" {
			label = strings.TrimSpace(s.Text())
		}

		num, suffix := manhwaReadChapterNumber(href)
		if num < 0 {
			num, suffix = manhwaReadChapterNumber(label)
		}

		data := map[string]string{
			"url":  href,
			"text": label,
			"num":  "",
		}
		if num >= 0 {
			data["num"] = strconv.Itoa(num)
			if suffix != "" {
				data["num"] += suffix
			}
		}

		filename := (&ManhwaReadSite{}).NormalizeChapterFilename(data)
		result[filename] = (&ManhwaReadSite{}).NormalizeChapterURL(href, "")
	})

	if len(result) == 0 {
		return nil, fmt.Errorf("manhwaread: no chapters found in chapter list")
	}
	return result, nil
}

type manhwaReadChapterData struct {
	Data string `json:"data"`
	Base string `json:"base"`
}

type manhwaReadImage struct {
	Src string `json:"src"`
}

func parseManhwaReadImages(html string) ([]string, error) {
	match := manhwaReadChapterDataRe.FindStringSubmatch(html)
	if len(match) == 2 {
		var chapterData manhwaReadChapterData
		if err := json.Unmarshal([]byte(match[1]), &chapterData); err == nil && chapterData.Data != "" {
			padding := (4 - len(chapterData.Data)%4) % 4
			decoded, err := base64.StdEncoding.DecodeString(chapterData.Data + strings.Repeat("=", padding))
			if err == nil {
				var images []manhwaReadImage
				if err := json.Unmarshal(decoded, &images); err == nil {
					result := make([]string, 0, len(images))
					seen := make(map[string]bool)
					for _, image := range images {
						src := strings.TrimSpace(image.Src)
						if src == "" {
							continue
						}
						if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
							// Keep absolute paths as-is.
						} else {
							src = strings.TrimRight(chapterData.Base, "/") + "/" + strings.TrimLeft(src, "/")
						}
						if seen[src] {
							continue
						}
						seen[src] = true
						result = append(result, src)
					}
					if len(result) > 0 {
						return result, nil
					}
				}
			}
		}
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(html)))
	if err != nil {
		return nil, fmt.Errorf("manhwaread: failed to parse reading page: %w", err)
	}

	var result []string
	seen := make(map[string]bool)
	doc.Find("div.reading-content img, #readerarea img, .chapter-content img").Each(func(_ int, s *goquery.Selection) {
		src := strings.TrimSpace(s.AttrOr("data-src", ""))
		if src == "" {
			src = strings.TrimSpace(s.AttrOr("src", ""))
		}
		if src == "" || strings.HasPrefix(src, "data:") || seen[src] {
			return
		}
		seen[src] = true
		result = append(result, src)
	})
	if len(result) == 0 {
		return nil, fmt.Errorf("manhwaread: no chapter images found")
	}
	return result, nil
}

func (m *ManhwaReadSite) NormalizeChapterURL(rawURL, baseURL string) string {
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
	return "https://manhwaread.com" + rawURL
}

func (m *ManhwaReadSite) NormalizeChapterFilename(data map[string]string) string {
	raw := strings.TrimSpace(data["num"])
	if raw == "" {
		raw = strings.TrimSpace(data["text"])
	}
	if raw == "" {
		raw = strings.TrimSpace(data["url"])
	}

	num, suffix := manhwaReadChapterNumber(raw)
	if num < 0 {
		match := regexp.MustCompile(`(?i)chapter\s*([0-9]+)(?:\.([0-9]+))?(?:x([0-9]+))?`).FindStringSubmatch(raw)
		if len(match) >= 2 {
			num, _ = strconv.Atoi(match[1])
			if len(match) >= 4 && match[3] != "" {
				suffix = "x" + match[3]
			} else if len(match) >= 3 && match[2] != "" {
				suffix = "." + match[2]
			}
		}
	}

	if num < 0 {
		sanitized := strings.ToLower(strings.TrimSpace(raw))
		sanitized = regexp.MustCompile(`[^a-z0-9.]+`).ReplaceAllString(sanitized, "-")
		sanitized = strings.Trim(sanitized, "-")
		if sanitized == "" {
			sanitized = "chapter"
		}
		log.Printf("[ManhwaRead] WARNING: Could not parse chapter number from: %+v", data)
		return sanitized + ".cbz"
	}

	name := fmt.Sprintf("ch%03d", num)
	if suffix != "" {
		name += suffix
	}
	return name + ".cbz"
}

func manhwaReadChapterNumber(raw string) (int, string) {
	match := manhwaReadChapterRe.FindStringSubmatch(raw)
	if len(match) == 0 {
		match = regexp.MustCompile(`(?i)(?:chapter[-\s]*|^)([0-9]+)(?:\.([0-9]+))?(?:x([0-9]+))?`).FindStringSubmatch(raw)
	}
	if len(match) >= 2 {
		num, err := strconv.Atoi(match[1])
		if err == nil {
			if len(match) >= 4 {
				if match[3] != "" {
					return num, "x" + match[3]
				}
				if match[2] != "" {
					return num, "." + match[2]
				}
			}
		}
	}
	return -1, ""
}

func ManhwaReadDownloadChapters(ctx context.Context, manga *config.Bookmarks, progressCallback func(string, float64, int, int, int)) error {
	site := &ManhwaReadSite{}
	cfg := &downloader.DownloadConfig{Manga: manga, Site: site, ProgressCallback: progressCallback}
	manager := downloader.NewManager(cfg)
	return manager.Download(ctx)
}
