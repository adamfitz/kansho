package sites

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"regexp"
	"strconv"
	"strings"

	"kansho/config"
	"kansho/downloader"

	"github.com/PuerkitoBio/goquery"
)

type VortexscansSite struct{}

var _ downloader.SitePlugin = (*VortexscansSite)(nil)

func (s *VortexscansSite) GetSiteName() string { return "vortexscans" }
func (s *VortexscansSite) GetDomain() string   { return "vortexscans.org" }
func (s *VortexscansSite) NeedsCFBypass() bool { return false }

func (s *VortexscansSite) Debugger() *downloader.Debugger {
	return &downloader.Debugger{SaveHTML: false, HTMLPath: "vortexscans_debug.html"}
}

func (s *VortexscansSite) GetChapterExtractionMethod() *downloader.ChapterExtractionMethod {
	return &downloader.ChapterExtractionMethod{
		Type:         "custom",
		CustomParser: parseVortexscansChapters,
	}
}

func (s *VortexscansSite) GetImageExtractionMethod() *downloader.ImageExtractionMethod {
	return &downloader.ImageExtractionMethod{
		Type:         "custom",
		CustomParser: parseVortexscansImages,
	}
}

func (s *VortexscansSite) NormalizeChapterURL(rawURL, baseURL string) string {
	if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
		return rawURL
	}
	if strings.HasPrefix(rawURL, "//") {
		return "https:" + rawURL
	}
	if !strings.HasPrefix(rawURL, "/") {
		rawURL = "/" + rawURL
	}
	return "https://vortexscans.org" + rawURL
}

func (s *VortexscansSite) NormalizeChapterFilename(data map[string]string) string {
	raw := data["num"]
	if raw == "" {
		raw = data["text"]
	}
	if raw == "" {
		raw = data["url"]
	}
	n, frac := vortexscansChapterNumber(raw)
	if n < 0 {
		n2, frac2 := vortexscansChapterNumber(data["url"])
		n, frac = n2, frac2
	}
	if n < 0 {
		sanitized := strings.ToLower(strings.TrimSpace(raw))
		sanitized = regexp.MustCompile(`[^a-z0-9.]+`).ReplaceAllString(sanitized, "-")
		sanitized = strings.Trim(sanitized, "-")
		if sanitized == "" {
			sanitized = "chapter"
		}
		log.Printf("[Vortexscans] WARNING: could not parse chapter number from %q", raw)
		return sanitized + ".cbz"
	}
	name := fmt.Sprintf("ch%03d", n)
	if frac != "" {
		name += "." + frac
	}
	return name + ".cbz"
}

func parseVortexscansChapters(html string) (map[string]string, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(html)))
	if err != nil {
		return nil, fmt.Errorf("Vortexscans: failed to parse chapter list HTML: %w", err)
	}

	result := make(map[string]string)
	seen := make(map[string]bool)
	site := &VortexscansSite{}
	doc.Find("a[href]").Each(func(_ int, a *goquery.Selection) {
		href, ok := a.Attr("href")
		if !ok || href == "" {
			return
		}
		if !strings.Contains(href, "/chapter-") {
			return
		}
		u := site.NormalizeChapterURL(strings.TrimSpace(href), "")
		if seen[u] {
			return
		}
		num := vortexscansChapterNumberFromURL(u)
		data := map[string]string{
			"url":  u,
			"text": strings.TrimSpace(a.Text()),
			"num":  num,
		}
		filename := site.NormalizeChapterFilename(data)
		seen[u] = true
		result[filename] = u
	})

	if len(result) == 0 {
		return nil, fmt.Errorf("Vortexscans: no chapters found in chapter list")
	}
	return result, nil
}

func parseVortexscansImages(html string) ([]string, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(html)))
	if err != nil {
		return nil, fmt.Errorf("Vortexscans: failed to parse chapter HTML: %w", err)
	}

	seen := make(map[string]bool)
	var images []string
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		raw = strings.ReplaceAll(raw, "&#x2F;", "/")
		if strings.HasPrefix(raw, "//") {
			raw = "https:" + raw
		}
		if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
			return
		}
		if !strings.Contains(raw, "storage.vortexscans.org") || !strings.Contains(raw, "/upload/series/") {
			return
		}
		raw = strings.Replace(raw, "storage.vortexscans.org//upload/", "storage.vortexscans.org/upload/", 1)
		if seen[raw] {
			return
		}
		seen[raw] = true
		images = append(images, raw)
	}

	doc.Find("img").Each(func(_ int, img *goquery.Selection) {
		for _, attr := range []string{"src", "data-src", "data-lazy-src"} {
			if v, ok := img.Attr(attr); ok {
				add(v)
			}
		}
	})

	if len(images) == 0 {
		re := regexp.MustCompile(`https://storage\.vortexscans\.org//?upload/series/[^\s"'\\]+`)
		for _, m := range re.FindAllString(html, -1) {
			add(m)
		}
	}

	if len(images) == 0 {
		return nil, fmt.Errorf("Vortexscans: no chapter images found")
	}
	return images, nil
}

func vortexscansChapterNumber(s string) (int, string) {
	re := regexp.MustCompile(`(?i)chapter[-_\s]*([0-9]+)(?:[._-]([0-9]+))?`)
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return -1, ""
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return -1, ""
	}
	frac := ""
	if len(m) > 2 {
		frac = m[2]
	}
	return n, frac
}

func vortexscansChapterNumberFromURL(u string) string {
	re := regexp.MustCompile(`(?i)/chapter-([0-9]+(?:[._-][0-9]+)?)`)
	m := re.FindStringSubmatch(u)
	if len(m) < 2 {
		return ""
	}
	return strings.ReplaceAll(strings.ReplaceAll(m[1], "_", "."), "-", ".")
}

func VortexscansDownloadChapters(ctx context.Context, manga *config.Bookmarks, progressCallback func(string, float64, int, int, int)) error {
	site := &VortexscansSite{}
	cfg := &downloader.DownloadConfig{Manga: manga, Site: site, ProgressCallback: progressCallback}
	manager := downloader.NewManager(cfg)
	return manager.Download(ctx)
}
