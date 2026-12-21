package downloader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"strings"
	"time"

	"kansho/cf"
	"kansho/parser"

	"github.com/PuerkitoBio/goquery"
)

// DomainFromURL extracts the hostname from a URL, falling back to the provided
// hint if parsing fails. Using the actual request URL as the domain source means
// CF bypass data is always looked up under the domain the browser extension used
// (e.g. "www.mgeko.cc"), regardless of what GetDomain() returns.
func DomainFromURL(rawURL, hint string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Hostname() == "" {
		return hint
	}
	return parsed.Hostname()
}

// ResolveBypassDomain picks the domain key used for CF bypass data.
// Prefers exact URL host when data exists; falls back to site hint/aliases
// (handles migrations like ravenscans.net -> ravenscans.org).
func ResolveBypassDomain(rawURL, hint string) string {
	d := DomainFromURL(rawURL, hint)
	if _, err := cf.LoadFromFile(d); err == nil {
		return d
	}
	candidates := []string{}
	if hint != "" && hint != d {
		candidates = append(candidates, hint)
	}
	add := func(v string) {
		if v == "" || v == d {
			return
		}
		for _, c := range candidates {
			if c == v {
				return
			}
		}
		candidates = append(candidates, v)
	}
	if strings.HasPrefix(d, "www.") {
		add(strings.TrimPrefix(d, "www."))
	} else {
		add("www." + d)
	}
	if hint != "" {
		if strings.HasPrefix(hint, "www.") {
			add(strings.TrimPrefix(hint, "www."))
		} else {
			add("www." + hint)
		}
	}
	for _, c := range candidates {
		if _, err := cf.LoadFromFile(c); err == nil {
			return c
		}
	}
	if hint != "" && d != hint {
		dBase := strings.TrimPrefix(d, "www.")
		hBase := strings.TrimPrefix(hint, "www.")
		trimTLD := func(s string) string {
			parts := strings.Split(s, ".")
			if len(parts) > 2 {
				return strings.Join(parts[:len(parts)-1], ".")
			}
			if len(parts) == 2 {
				return parts[0]
			}
			return s
		}
		if trimTLD(dBase) != "" && trimTLD(dBase) == trimTLD(hBase) {
			return hint
		}
	}
	return d
}

// FetchChapterURLs fetches chapter URLs using site's extraction method.
// An optional *decayBackoff controller (enabled by the site's SiteRetryPolicy)
// is passed through by the manager so the effective backoff rises across
// failing chapters and only trickles back down once fetches succeed again.
func FetchChapterURLs(ctx context.Context, mangaURL string, site SitePlugin, backoff ...*decayBackoff) (map[string]string, error) {
	var decay *decayBackoff
	if len(backoff) > 0 {
		decay = backoff[0]
	}

	chapterMap, err := extractChapters(ctx, mangaURL, site)
	if err == nil {
		if decay != nil {
			decay.succeed()
		}
		return chapterMap, nil
	}

	var cfErr *cf.CfChallengeError
	if errors.As(err, &cfErr) {
		log.Printf("[Downloader] ⚠️ CF challenge detected - returning error to queue")
		return nil, cfErr
	}

	policy := siteRetryPolicy(site)
	maxRetries := policy.MaxFetchRetries
	lastErr := err

	for attempt := 1; attempt < maxRetries; attempt++ {
		var backoffWait time.Duration
		if decay != nil {
			backoffWait = decay.delay(attempt)
		} else {
			backoffWait = time.Duration(math.Pow(2, float64(attempt))) * policy.FetchBackoff
		}
		log.Printf("[Downloader] Retry %d/%d for chapter list after %v", attempt+1, maxRetries, backoffWait)

		if !parser.SleepCtx(ctx, backoffWait) {
			log.Printf("[Downloader] Chapter fetch cancelled during retry backoff")
			return nil, ctx.Err()
		}

		chapterMap, err := extractChapters(ctx, mangaURL, site)
		if err == nil {
			if decay != nil {
				decay.succeed()
			}
			log.Printf("[Downloader] ✓ Success fetching chapters after %d retries", attempt+1)
			return chapterMap, nil
		}

		if errors.As(err, &cfErr) {
			log.Printf("[Downloader] ⚠️ CF challenge detected - returning error to queue")
			return nil, cfErr
		}

		lastErr = err
		log.Printf("[Downloader] Failed to fetch chapters (attempt %d/%d): %v", attempt+1, maxRetries, err)
	}

	if decay != nil {
		decay.fail()
	}
	return nil, fmt.Errorf("failed after %d retries: %w", maxRetries, lastErr)
}

// FetchChapterURLsSingle fetches chapter URLs exactly once with no built-in
// retries. The UI's chapter-list refresh pool owns its own retry and backoff
// policy (see refreshpool), so it uses this variant to avoid stacking two
// independent retry loops on top of each other. CF challenge errors are still
// returned unwrapped so callers can react to them.
func FetchChapterURLsSingle(ctx context.Context, mangaURL string, site SitePlugin) (map[string]string, error) {
	chapterMap, err := extractChapters(ctx, mangaURL, site)
	if err != nil {
		var cfErr *cf.CfChallengeError
		if errors.As(err, &cfErr) {
			log.Printf("[Downloader] ⚠️ CF challenge detected - returning error to caller")
		}
		return nil, err
	}
	return chapterMap, nil
}

// FetchChapterImages fetches image URLs using site's extraction method.
// An optional *decayBackoff controller (enabled by the site's SiteRetryPolicy)
// is passed through by the manager so the effective backoff rises across
// failing chapters and only trickles back down once fetches succeed again.
func FetchChapterImages(ctx context.Context, chapterURL string, site SitePlugin, backoff ...*decayBackoff) ([]string, error) {
	var decay *decayBackoff
	if len(backoff) > 0 {
		decay = backoff[0]
	}

	imageURLs, err := extractImages(ctx, chapterURL, site)
	if err == nil {
		if decay != nil {
			decay.succeed()
		}
		return imageURLs, nil
	}

	var cfErr *cf.CfChallengeError
	if errors.As(err, &cfErr) {
		log.Printf("[Downloader] ⚠️ CF challenge detected - returning error to queue")
		return nil, cfErr
	}

	policy := siteRetryPolicy(site)
	maxRetries := policy.MaxFetchRetries
	lastErr := err

	for attempt := 1; attempt < maxRetries; attempt++ {
		var backoffWait time.Duration
		if decay != nil {
			backoffWait = decay.delay(attempt)
		} else {
			backoffWait = time.Duration(math.Pow(2, float64(attempt))) * policy.FetchBackoff
		}
		log.Printf("[Downloader] Retry %d/%d for chapter images after %v", attempt+1, maxRetries, backoffWait)

		if !parser.SleepCtx(ctx, backoffWait) {
			log.Printf("[Downloader] Chapter images fetch cancelled during retry backoff")
			return nil, ctx.Err()
		}

		imageURLs, err := extractImages(ctx, chapterURL, site)
		if err == nil {
			if decay != nil {
				decay.succeed()
			}
			log.Printf("[Downloader] ✓ Success fetching images after %d retries", attempt+1)
			return imageURLs, nil
		}

		if errors.As(err, &cfErr) {
			log.Printf("[Downloader] ⚠️ CF challenge detected - returning error to queue")
			return nil, cfErr
		}

		lastErr = err
		log.Printf("[Downloader] Failed to fetch images (attempt %d/%d): %v", attempt+1, maxRetries, err)
	}

	if decay != nil {
		decay.fail()
	}
	return nil, fmt.Errorf("failed after %d retries: %w", maxRetries, lastErr)
}

// extractChapters uses the site's extraction method to get chapters
func extractChapters(ctx context.Context, mangaURL string, site SitePlugin) (map[string]string, error) {
	method := site.GetChapterExtractionMethod()

	switch method.Type {
	case "javascript":
		return extractChaptersWithJS(ctx, mangaURL, site, method)
	case "html_selector":
		return extractChaptersWithSelector(ctx, mangaURL, site, method)
	case "custom":
		return extractChaptersCustom(ctx, mangaURL, site, method)
	case "api":
		return extractChaptersWithAPI(ctx, mangaURL, site, method)
	default:
		return nil, fmt.Errorf("unknown extraction type: %s", method.Type)
	}
}

// extractImages uses the site's extraction method to get images
func extractImages(ctx context.Context, chapterURL string, site SitePlugin) ([]string, error) {
	method := site.GetImageExtractionMethod()

	switch method.Type {
	case "javascript":
		return extractImagesWithJS(ctx, chapterURL, site, method)
	case "html_selector":
		return extractImagesWithSelector(ctx, chapterURL, site, method)
	case "custom":
		return extractImagesCustom(ctx, chapterURL, site, method)
	case "api":
		return extractImagesWithAPI(ctx, chapterURL, site, method)
	default:
		return nil, fmt.Errorf("unknown extraction type: %s", method.Type)
	}
}

// extractChaptersWithJS uses JavaScript evaluation
func extractChaptersWithJS(ctx context.Context, mangaURL string, site SitePlugin, method *ChapterExtractionMethod) (map[string]string, error) {
	// Some sites need the manga URL opened in the user's real browser before
	// extraction so their browser extension captures CF cookies, even when no
	// CF challenge is detected on the page (e.g. the main manga page has no
	// CF but image CDNs require cf_clearance). This forces a CfChallengeError
	// to be returned, which triggers the CF dialog in the UI.
	// Skip the prompt if CF data already exists on disk.
	if manualSite, ok := site.(ManualCFPromptSite); ok && manualSite.NeedsManualCFPrompt() {
		domain := ResolveBypassDomain(mangaURL, site.GetDomain())
		if _, err := cf.LoadFromFile(domain); err != nil {
			log.Printf("[Downloader] No CF data on disk for %s — opening browser for manual capture", domain)
			if err := cf.OpenInBrowser(mangaURL); err != nil {
				return nil, fmt.Errorf("failed to open browser for manual CF prompt: %w", err)
			}
			return nil, &cf.CfChallengeError{
				URL:        mangaURL,
				StatusCode: 0,
				Indicators: []string{"Manual CF prompt for domain: " + domain},
			}
		}
		log.Printf("[Downloader] CF data already exists for %s — skipping manual prompt", domain)
	}

	jsCtx, cancel := context.WithTimeout(ctx, chapterTimeout(method.Timeout))
	defer cancel()

	var rawData []map[string]string

	session, err := NewBrowserSession(jsCtx, ResolveBypassDomain(mangaURL, site.GetDomain()), site.NeedsCFBypass())
	if err != nil {
		return nil, err
	}
	defer session.Close()

	if err := session.NavigateScrollPaginateAndEvaluate(mangaURL, downloaderOptions(method.WaitSelector, method.JavaScript, method.NextPageJS, false, method.Timeout), &rawData); err != nil {
		return nil, fmt.Errorf("navigation and JavaScript evaluation failed: %w", err)
	}

	result := make(map[string]string)
	for _, data := range rawData {
		filename := site.NormalizeChapterFilename(data)
		url := site.NormalizeChapterURL(data["url"], mangaURL)
		if url == "" || filename == "" {
			continue
		}
		result[filename] = url
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("no chapters found on %s (selector/js returned 0 items)", mangaURL)
	}

	return result, nil
}

// extractChaptersWithSelector uses HTML parsing
func extractChaptersWithSelector(ctx context.Context, mangaURL string, site SitePlugin, method *ChapterExtractionMethod) (map[string]string, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	html, err := FetchHTML(fetchCtx, mangaURL, ResolveBypassDomain(mangaURL, site.GetDomain()), site.NeedsCFBypass(), method.WaitSelector)
	if err != nil {
		return nil, err
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(html)))
	if err != nil {
		return nil, fmt.Errorf("failed to parse HTML: %w", err)
	}

	result := make(map[string]string)
	doc.Find(method.Selector).Each(func(i int, s *goquery.Selection) {
		href, exists := s.Attr("href")
		if !exists {
			return
		}

		text := s.Text()
		data := map[string]string{
			"url":  href,
			"text": text,
		}

		filename := site.NormalizeChapterFilename(data)
		url := site.NormalizeChapterURL(href, mangaURL)
		result[filename] = url
	})

	return result, nil
}

// extractChaptersCustom uses site's custom parser
func extractChaptersCustom(ctx context.Context, mangaURL string, site SitePlugin, method *ChapterExtractionMethod) (map[string]string, error) {
	if method.CustomParser == nil && method.ContextParser == nil {
		return nil, fmt.Errorf("custom parser not provided")
	}

	var dbg *Debugger
	if d, ok := site.(DebugSite); ok {
		dbg = d.Debugger()
	}

	exec, err := NewRequestExecutor(mangaURL, site.NeedsCFBypass(), dbg)
	if err != nil {
		return nil, fmt.Errorf("failed to create request executor: %w", err)
	}

	fetchCtx, cancel := context.WithTimeout(ctx, chapterTimeout(method.Timeout))
	defer cancel()

	html, err := exec.FetchHTML(fetchCtx, mangaURL, method.WaitSelector)
	if err != nil {
		return nil, fmt.Errorf("failed to get HTML via executor: %w", err)
	}

	if method.ContextParser != nil {
		return method.ContextParser(fetchCtx, html)
	}
	return method.CustomParser(html)
}

// extractImagesWithJS uses JavaScript evaluation
func extractImagesWithJS(ctx context.Context, chapterURL string, site SitePlugin, method *ImageExtractionMethod) ([]string, error) {
	jsCtx, cancel := context.WithTimeout(ctx, chapterTimeout(method.Timeout))
	defer cancel()

	var imageURLs []string

	session, err := NewBrowserSession(jsCtx, ResolveBypassDomain(chapterURL, site.GetDomain()), site.NeedsCFBypass())
	if err != nil {
		return nil, err
	}
	defer session.Close()

	if err := session.NavigateScrollPaginateAndEvaluate(chapterURL, downloaderOptions(method.WaitSelector, method.JavaScript, "", method.ScrollToLoad, method.Timeout), &imageURLs); err != nil {
		return nil, fmt.Errorf("navigation and JavaScript evaluation failed: %w", err)
	}

	return imageURLs, nil
}

// chapterTimeout returns the extraction timeout to use for a JS-based method,
// defaulting to 45s when the method does not specify one.
func chapterTimeout(methodTimeout time.Duration) time.Duration {
	if methodTimeout <= 0 {
		return 45 * time.Second
	}
	return methodTimeout
}

// downloaderOptions builds a NavigateOptions for browser-based extraction from
// a site's extraction method fields.
func downloaderOptions(waitSelector, javascript, nextPageJS string, scrollToLoad bool, timeout time.Duration) NavigateOptions {
	return NavigateOptions{
		WaitSelector: waitSelector,
		JavaScript:   javascript,
		NextPageJS:   nextPageJS,
		ScrollToLoad: scrollToLoad,
		Timeout:      timeout,
	}
}

// extractImagesWithSelector uses HTML parsing
func extractImagesWithSelector(ctx context.Context, chapterURL string, site SitePlugin, method *ImageExtractionMethod) ([]string, error) {
	fetchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	html, err := FetchHTML(fetchCtx, chapterURL, ResolveBypassDomain(chapterURL, site.GetDomain()), site.NeedsCFBypass(), method.WaitSelector)
	if err != nil {
		return nil, err
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(html)))
	if err != nil {
		return nil, fmt.Errorf("failed to parse HTML: %w", err)
	}

	var imageURLs []string
	doc.Find(method.Selector).Each(func(i int, s *goquery.Selection) {
		src := s.AttrOr(method.Attribute, "")
		if src != "" {
			imageURLs = append(imageURLs, src)
		}
	})

	return imageURLs, nil
}

// extractImagesCustom uses site's custom parser.
// If WaitSelector is set, it forces browser rendering via FetchHTMLBatched (chromedp),
// which batches navigate + WaitReady + OuterHTML into a single chromedp.Run call.
// This avoids the sequential context cancellation issue in FetchHTML where Navigate
// exhausts the parent context before GetHTML can run.
// If WaitSelector is empty, it uses RequestExecutor (HTTP first, browser fallback)
// for efficiency on sites that serve images in SSR HTML.
func extractImagesCustom(ctx context.Context, chapterURL string, site SitePlugin, method *ImageExtractionMethod) ([]string, error) {
	if method.CustomParser == nil {
		return nil, fmt.Errorf("custom parser not provided")
	}

	var html string
	var err error

	if method.WaitSelector != "" {
		// WaitSelector set: force browser rendering so React/Next.js content is present.
		// FetchHTMLBatched runs navigate+wait+getHTML in one chromedp.Run call, avoiding
		// context cancellation between sequential Navigate and GetHTML calls.
		// The site's Debugger is passed through so HTML can be saved to disk when
		// SaveHTML is enabled in the site's Debugger() method.
		var dbg *Debugger
		if d, ok := site.(DebugSite); ok {
			dbg = d.Debugger()
		}
		html, err = FetchHTMLBatched(ctx, chapterURL, ResolveBypassDomain(chapterURL, site.GetDomain()), site.NeedsCFBypass(), dbg)
		if err != nil {
			return nil, fmt.Errorf("failed to get rendered HTML via browser: %w", err)
		}
	} else {
		// No WaitSelector: use RequestExecutor (HTTP first, browser fallback)
		var dbg *Debugger
		if d, ok := site.(DebugSite); ok {
			dbg = d.Debugger()
		}

		exec, err := NewRequestExecutor(chapterURL, site.NeedsCFBypass(), dbg)
		if err != nil {
			return nil, fmt.Errorf("failed to create request executor: %w", err)
		}

		fetchCtx, cancel := context.WithTimeout(ctx, chapterTimeout(method.Timeout))
		defer cancel()

		html, err = exec.FetchHTML(fetchCtx, chapterURL, "")
		if err != nil {
			return nil, fmt.Errorf("failed to get HTML via executor: %w", err)
		}
	}

	return method.CustomParser(html)
}

// extractChaptersWithAPI uses API-based extraction
func extractChaptersWithAPI(ctx context.Context, mangaURL string, site SitePlugin, method *ChapterExtractionMethod) (map[string]string, error) {
	if method.APIFunc == nil && method.ContextAPIFunc == nil {
		return nil, fmt.Errorf("API function not provided")
	}

	client, err := NewAPIClient(ResolveBypassDomain(mangaURL, site.GetDomain()), site.NeedsCFBypass())
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}

	var rawData []map[string]string
	if method.ContextAPIFunc != nil {
		rawData, err = method.ContextAPIFunc(ctx, mangaURL, client)
	} else {
		rawData, err = method.APIFunc(mangaURL, client)
	}
	if err != nil {
		return nil, err
	}

	result := make(map[string]string)
	for _, data := range rawData {
		filename := site.NormalizeChapterFilename(data)
		url := site.NormalizeChapterURL(data["url"], mangaURL)

		if existingURL, exists := result[filename]; exists {
			log.Printf("[Downloader:API] WARNING: Duplicate chapter %s found (existing: %s, new: %s) - keeping first",
				filename, existingURL, url)
			continue
		}

		result[filename] = url
	}

	return result, nil
}

// extractImagesWithAPI uses API-based extraction
func extractImagesWithAPI(ctx context.Context, chapterURL string, site SitePlugin, method *ImageExtractionMethod) ([]string, error) {
	if method.APIFunc == nil {
		return nil, fmt.Errorf("API function not provided")
	}

	client, err := NewAPIClient(ResolveBypassDomain(chapterURL, site.GetDomain()), site.NeedsCFBypass())
	if err != nil {
		return nil, fmt.Errorf("failed to create API client: %w", err)
	}

	chapterData := map[string]string{
		"url": chapterURL,
	}

	imageURLs, err := method.APIFunc(chapterURL, chapterData, client)
	if err != nil {
		return nil, err
	}

	return imageURLs, nil
}
