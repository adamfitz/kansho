package downloader

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kansho/mangadex"
	"kansho/metadata"
	"kansho/metadataqueue"
	"kansho/parser"
)

// Manager orchestrates the entire download process
type Manager struct {
	config *DownloadConfig
	domain string

	// imageTimer is the adaptive per-image attempt deadline for this manga's
	// download. It starts at imageAttemptBase, grows by imageAttemptStep after
	// every failed image download and resets to the base after a success.
	// Only touched by the manager's own goroutine (chapters and images are
	// downloaded sequentially), so no locking is needed.
	imageTimer adaptiveTimeout

	// retryBackoff is the decaying backoff controller fed to the chapter-list
	// and chapter-image fetch retry loops when the site's SiteRetryPolicy has
	// DecayBackoff enabled. It is nil for sites that keep the static backoff.
	retryBackoff *decayBackoff
}

// Adaptive attempt-timeout policy for image downloads: the first try of every
// image gets imageAttemptBase; each failure of that manga's download adds
// imageAttemptStep to the next attempt's context deadline (capped at
// imageAttemptMax) so slow or struggling sites get progressively longer; any
// success snaps the deadline back to the base.
const (
	imageAttemptBase = 2 * time.Minute
	imageAttemptStep = 10 * time.Second
	imageAttemptMax  = 30 * time.Minute
)

// adaptiveTimeout implements that grow-on-failure / reset-on-success policy.
// Use initAdaptiveTimeout to build one; a zero-value adaptiveTimeout has a
// base of 0, which makes next() return an already-expired 0 deadline.
type adaptiveTimeout struct {
	base    time.Duration // deadline for the first attempt
	step    time.Duration // added to the deadline after every failure
	max     time.Duration // ceiling for the growth
	current time.Duration // 0 means "at base"
}

// initAdaptiveTimeout returns an adaptiveTimeout seeded from the base/step/max
// policy. It must be used instead of the zero value so next() yields the base
// deadline instead of 0s.
func initAdaptiveTimeout(base, step, max time.Duration) adaptiveTimeout {
	return adaptiveTimeout{base: base, step: step, max: max, current: 0}
}

// next returns the deadline to use for the upcoming attempt.
func (a *adaptiveTimeout) next() time.Duration {
	if a.current < a.base {
		return a.base
	}
	return a.current
}

// fail records a failed attempt: the next deadline grows by one step.
func (a *adaptiveTimeout) fail() {
	if a.current < a.base { // seed from the base on the first failure
		a.current = a.base
	}
	a.current += a.step
	if a.current > a.max {
		a.current = a.max
	}
}

// succeed records a successful attempt: the deadline resets to the base.
func (a *adaptiveTimeout) succeed() {
	a.current = 0
}

// NewManager creates a new download manager
func NewManager(config *DownloadConfig) *Manager {
	// Extract domain from manga URL
	parsedURL, _ := url.Parse(config.Manga.Url)
	domain := parsedURL.Hostname()

	// Only build the decaying backoff controller for sites that opted in. The
	// effective base rides on the image backoff; a site that enables DecayBackoff
	// typically sets the fetch backoff to the same value.
	var retryBackoff *decayBackoff
	if policy := siteRetryPolicy(config.Site); policy.DecayBackoff {
		step := policy.DecayStep
		if step <= 0 {
			step = policy.ImageBackoff
		}
		retryBackoff = &decayBackoff{
			base: policy.ImageBackoff,
			step: step,
			max:  policy.DecayMax,
		}
	}

	return &Manager{
		config:       config,
		domain:       domain,
		imageTimer:   initAdaptiveTimeout(imageAttemptBase, imageAttemptStep, imageAttemptMax),
		retryBackoff: retryBackoff,
	}
}

// Download executes the full download workflow
func (m *Manager) Download(ctx context.Context) error {
	manga := m.config.Manga
	site := m.config.Site
	callback := m.config.ProgressCallback

	log.Printf("[Downloader] Starting download for %s from %s", manga.Title, site.GetSiteName())

	// Step 1: Get all chapter URLs from the site
	if callback != nil {
		callback("Fetching chapter list...", 0, 0, 0, 0)
	}

	chapterMap, err := FetchChapterURLs(ctx, manga.Url, site, m.retryBackoff)
	if err != nil {
		return fmt.Errorf("failed to get chapter URLs: %w", err)
	}

	log.Printf("[Downloader] Found %d total chapters", len(chapterMap))

	// Step 2: Get already downloaded chapters
	downloadedChapters, err := parser.LocalChapterList(manga.Location)
	if err != nil {
		return fmt.Errorf("failed to list local chapters: %w", err)
	}

	log.Printf("[Downloader] Found %d already downloaded chapters", len(downloadedChapters))

	totalChaptersFound := len(chapterMap)

	// Step 3: Remove already downloaded chapters
	for _, chapter := range downloadedChapters {
		delete(chapterMap, chapter)
	}

	newChaptersToDownload := len(chapterMap)
	if newChaptersToDownload == 0 {
		log.Printf("[Downloader] No new chapters to download")
		if callback != nil {
			callback("No new chapters to download", 1.0, 0, 0, totalChaptersFound)
		}
		return nil
	}

	log.Printf("[Downloader] %d new chapters to download", newChaptersToDownload)
	if callback != nil {
		callback(fmt.Sprintf("Found %d new chapters to download", newChaptersToDownload), 0, 0, 0, totalChaptersFound)
	}

	// Step 4: Sort chapters
	sortedChapters, err := parser.SortKeys(chapterMap)
	if err != nil {
		return fmt.Errorf("failed to sort chapters: %w", err)
	}

	// Step 5: Download each chapter
	for idx, cbzName := range sortedChapters {
		select {
		case <-ctx.Done():
			log.Printf("[Downloader:%s] Cancelled - stopping download", manga.Title)
			if callback != nil {
				callback("Cancelling...", 0, 0, idx, totalChaptersFound)
			}
			return ctx.Err()
		default:
		}

		chapterURL := chapterMap[cbzName]
		actualChapterNum := extractChapterNumber(cbzName)
		currentDownload := idx + 1
		// Progress at the START of this chapter (each chapter contributes 1/n of total progress)
		progress := float64(currentDownload-1) / float64(newChaptersToDownload)

		if callback != nil {
			callback(
				fmt.Sprintf("Downloading chapter %d of %d", actualChapterNum, totalChaptersFound),
				progress,
				actualChapterNum,
				currentDownload,
				totalChaptersFound,
			)
		}

		log.Printf("[Downloader:%s] Starting chapter download: %d/%d", manga.Title, actualChapterNum, totalChaptersFound)

		// Download this chapter with retry
		err := m.downloadChapterWithRetry(ctx, chapterURL, cbzName, actualChapterNum, currentDownload, totalChaptersFound, newChaptersToDownload, progress)
		if err != nil {
			log.Printf("[Downloader:%s] Failed to download chapter %s: %v", manga.Title, cbzName, err)
			continue
		}

		log.Printf("[Downloader:%s] ✓ Completed chapter %s", manga.Title, cbzName)
	}

	log.Printf("[Downloader] Download complete for %s", manga.Title)
	if callback != nil {
		callback(
			fmt.Sprintf("Download complete! Downloaded %d chapters", newChaptersToDownload),
			1.0,
			0,
			newChaptersToDownload,
			totalChaptersFound,
		)
	}

	return nil
}

// DownloadSingleChapter downloads a single chapter to the manga's configured
// location. This is used by the UI's per-chapter download feature.
//
// Parameters:
//   - ctx: cancellable context for aborting the download
//   - chapterURL: the URL of the chapter on the target site
//   - cbzName: the CBZ filename to produce, e.g. "ch001.cbz"
func (m *Manager) DownloadSingleChapter(ctx context.Context, chapterURL, cbzName string) error {
	callback := m.config.ProgressCallback

	actualChapterNum := extractChapterNumber(cbzName)

	if callback != nil {
		callback(fmt.Sprintf("Downloading chapter %d", actualChapterNum), 0.0, actualChapterNum, 1, 1)
	}

	err := m.downloadChapter(ctx, chapterURL, cbzName, actualChapterNum, 1, 1, 1, 0.0)
	if err != nil {
		return err
	}

	if callback != nil {
		callback(fmt.Sprintf("Download complete: %s", cbzName), 1.0, actualChapterNum, 1, 1)
	}

	return nil
}

// downloadChapterWithRetry downloads a single chapter with retry logic
func (m *Manager) downloadChapterWithRetry(ctx context.Context, chapterURL, cbzName string, actualChapterNum, currentDownload, totalChaptersFound, newChaptersToDownload int, progress float64) error {
	policy := siteRetryPolicy(m.config.Site)
	maxRetries := policy.MaxChapterRetries
	baseBackoff := policy.ChapterBackoff
	var lastErr error

	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(math.Pow(2, float64(attempt))) * baseBackoff

			if cb := m.config.ProgressCallback; cb != nil {
				cb(fmt.Sprintf("Retrying chapter %d in %v (attempt %d/%d)...", actualChapterNum, backoff, attempt+1, maxRetries), progress, actualChapterNum, currentDownload, totalChaptersFound)
			}

			log.Printf("[Downloader:%s] Retry %d/%d after %v", cbzName, attempt+1, maxRetries, backoff)
			if !parser.SleepCtx(ctx, backoff) {
				log.Printf("[Downloader:%s] Retry cancelled during backoff", cbzName)
				return ctx.Err()
			}
		}

		err := m.downloadChapter(ctx, chapterURL, cbzName, actualChapterNum, currentDownload, totalChaptersFound, newChaptersToDownload, progress)
		if err == nil {
			if attempt > 0 {
				log.Printf("[Downloader:%s] ✓ Success after %d retries", cbzName, attempt+1)
			}
			return nil
		}

		lastErr = err
		log.Printf("[Downloader:%s] Failed (attempt %d/%d): %v", cbzName, attempt+1, maxRetries, err)
	}

	return fmt.Errorf("failed after %d retries: %w", maxRetries, lastErr)
}

// downloadChapter handles downloading a single chapter
func (m *Manager) downloadChapter(ctx context.Context, chapterURL, cbzName string, actualChapterNum, currentDownload, totalChaptersFound, newChaptersToDownload int, progress float64) error {
	manga := m.config.Manga
	site := m.config.Site
	callback := m.config.ProgressCallback

	// Create temp directory
	chapterDir := filepath.Join("/tmp", site.GetSiteName(), strings.TrimSuffix(cbzName, ".cbz"))
	if err := os.MkdirAll(chapterDir, 0755); err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	defer os.RemoveAll(chapterDir)

	var imageURLs []string
	successCount := 0

	// For kunmanga specifically, use the browser's network stack to download
	// images directly — this bypasses Cloudflare's TLS fingerprint checks that
	// block Go/curl HTTP clients. Other CF-bypass sites (mgeko, manhuaus) keep
	// the original Colly-based download path.
	if site.GetSiteName() == "kunmanga" {
		imgMethod := site.GetImageExtractionMethod()
		log.Printf("[Downloader:%s] Trying browser-based download for kunmanga", cbzName)

		browserCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()

		session, err := NewBrowserSession(browserCtx, ResolveBypassDomain(chapterURL, site.GetDomain()), true)
		if err != nil {
			log.Printf("[Downloader:%s] Failed to create browser session, falling back to HTTP: %v", cbzName, err)
		} else {
			chapterImages, dlErr := session.DownloadChapterImages(
				chapterURL,
				imgMethod.WaitSelector,
				imgMethod.JavaScript,
				"",
			)
			session.Close()

			if dlErr != nil {
				log.Printf("[Downloader:%s] Browser download failed, falling back to HTTP: %v", cbzName, dlErr)
			} else if len(chapterImages.Data) == 0 {
				log.Printf("[Downloader:%s] Browser returned 0 images, falling back to HTTP", cbzName)
			} else {
				log.Printf("[Downloader:%s] Browser downloaded %d images", cbzName, len(chapterImages.Data))

				for id, imgURL := range chapterImages.URLs {
					data, ok := chapterImages.Data[imgURL]
					if !ok {
						log.Printf("[Downloader:%s] Image URL not in browser results: %s", cbzName, imgURL)
						continue
					}
					filename := fmt.Sprintf("%03d", id+1)
					ext := guessExtension(data)
					if err := os.WriteFile(filepath.Join(chapterDir, filename+"."+ext), data, 0644); err != nil {
						log.Printf("[Downloader:%s] Failed to save image %s: %v", cbzName, filename, err)
						continue
					}
					successCount++
				}

				imageURLs = chapterImages.URLs
				log.Printf("[Downloader:%s] Downloaded %d/%d images from browser", cbzName, successCount, len(chapterImages.Data))
			}
		}
	}

	// For sites with encrypted images (e.g. philiascans), use browser to extract
	// metadata from React fiber, then fetch + decrypt images via HTTP + Go.
	if successCount == 0 && site.GetSiteName() == "philiascans" {
		imgMethod := site.GetImageExtractionMethod()
		log.Printf("[Downloader:%s] Trying browser-based encrypted image extraction for philiascans", cbzName)

		browserCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()

		session, err := NewBrowserSession(browserCtx, ResolveBypassDomain(chapterURL, site.GetDomain()), false)
		if err != nil {
			log.Printf("[Downloader:%s] Failed to create browser session, falling back to HTTP: %v", cbzName, err)
		} else {
			// Build transform function if site supports decryption
			var transformFn ImageTransformFunc
			if decryptor, ok := site.(ImageDecryptorSite); ok {
				transformFn = decryptor.TransformImage
			}

			chapterImages, dlErr := session.DownloadCanvasImages(chapterURL, imgMethod.WaitSelector, transformFn)
			// Note: DownloadCanvasImages closes the session internally

			if dlErr != nil {
				log.Printf("[Downloader:%s] Encrypted extraction failed, falling back to HTTP: %v", cbzName, dlErr)
			} else if len(chapterImages.Data) == 0 {
				log.Printf("[Downloader:%s] Encrypted extraction returned 0 images, falling back to HTTP", cbzName)
			} else {
				log.Printf("[Downloader:%s] Extracted %d encrypted images", cbzName, len(chapterImages.Data))

				for id, key := range chapterImages.URLs {
					data, ok := chapterImages.Data[key]
					if !ok {
						log.Printf("[Downloader:%s] Image key not in results: %s", cbzName, key)
						continue
					}
					filename := fmt.Sprintf("%03d", id+1)
					ext := guessExtension(data)
					if err := os.WriteFile(filepath.Join(chapterDir, filename+"."+ext), data, 0644); err != nil {
						log.Printf("[Downloader:%s] Failed to save image %s: %v", cbzName, filename, err)
						continue
					}
					successCount++
				}

				imageURLs = chapterImages.URLs
				log.Printf("[Downloader:%s] Downloaded %d/%d images from encrypted extraction", cbzName, successCount, len(chapterImages.Data))
			}
		}
	}

	// Fallback to standard flow for non-CF sites or non-JS extraction methods
	if successCount == 0 {
		var err error
		imageURLs, err = FetchChapterImages(ctx, chapterURL, site, m.retryBackoff)
		if err != nil {
			return fmt.Errorf("failed to get chapter images: %w", err)
		}

		if len(imageURLs) == 0 {
			return fmt.Errorf("no images found")
		}

		log.Printf("[Downloader:%s] Found %d images", cbzName, len(imageURLs))

		rateLimiter := parser.NewRateLimiter(1500 * time.Millisecond)
		defer rateLimiter.Stop()

		for imgIdx, imgURL := range imageURLs {
			log.Printf("[Downloader:%s] Downloading image %d/%d", cbzName, imgIdx+1, len(imageURLs))
			select {
			case <-ctx.Done():
				log.Printf("[Downloader:%s] Cancelled during image download", cbzName)
				return ctx.Err()
			default:
			}

			if !rateLimiter.WaitCtx(ctx) {
				log.Printf("[Downloader:%s] Cancelled during rate limit wait", cbzName)
				return ctx.Err()
			}

			status := fmt.Sprintf("Chapter %d/%d: Downloading image %d/%d", actualChapterNum, totalChaptersFound, imgIdx+1, len(imageURLs))
			imgProgress := progress + (float64(imgIdx+1) / float64(len(imageURLs)) / float64(newChaptersToDownload))

			if callback != nil {
				callback(status, imgProgress, actualChapterNum, currentDownload, totalChaptersFound)
			}

			filename := fmt.Sprintf("%03d", imgIdx+1)
			err := m.downloadImageWithRetry(ctx, imgURL, chapterDir, filename, status, callback, imgProgress, actualChapterNum, currentDownload, totalChaptersFound)
			if err != nil {
				log.Printf("[Downloader:%s] Failed to download image %d: %v", cbzName, imgIdx+1, err)
			} else {
				successCount++
			}
		}
	}

	log.Printf("[Downloader:%s] Downloaded %d/%d images", cbzName, successCount, len(imageURLs))

	if successCount == 0 {
		return fmt.Errorf("no images downloaded successfully")
	}

	// Create CBZ
	select {
	case <-ctx.Done():
		log.Printf("[Downloader:%s] Cancelled before CBZ creation", cbzName)
		return ctx.Err()
	default:
	}

	if callback != nil {
		callback(
			fmt.Sprintf("Chapter %d/%d: Creating CBZ file...", actualChapterNum, totalChaptersFound),
			float64(currentDownload)/float64(newChaptersToDownload),
			actualChapterNum,
			currentDownload,
			totalChaptersFound,
		)
	}

	cbzPath := filepath.Join(manga.Location, cbzName)
	if err := parser.CreateCbzFromDir(chapterDir, cbzPath); err != nil {
		return fmt.Errorf("failed to create CBZ: %w", err)
	}

	log.Printf("[Downloader] ✓ Created CBZ: %s (%d images)", cbzName, successCount)
	go func() {
		store, err := mangadex.GetStore()
		if err != nil {
			log.Printf("[Downloader] could not open database for download history: %v", err)
			return
		}
		chapter := metadata.ExtractChapterNumber(cbzName)
		if chapter == "" {
			if volume := metadata.ExtractVolumeNumber(cbzName); volume != "" {
				chapter = "Vol. " + volume
			}
		}
		if chapter == "" {
			chapter = strings.TrimSuffix(cbzName, ".cbz")
		}
		if err := store.RecordChapterDownload(manga.Title, chapter); err != nil {
			log.Printf("[Downloader] could not record download history for %s: %v", cbzName, err)
		}
	}()
	go func() {
		info, err := metadata.GetMangaInfoForBookmark(*manga)
		if err != nil || info == nil {
			return
		}
		store, err := mangadex.GetStore()
		if err != nil {
			return
		}
		if err := metadata.ApplyToCBZ(store, info, cbzPath); err != nil {
			log.Printf("[Metadata] failed to apply metadata to %s: %v", cbzPath, err)
			return
		}
		chapter, hasChapter := metadata.ChapterNumberValue(cbzName)
		volume, hasVolume := metadata.VolumeNumberValue(cbzName)
		label := metadata.ExtractChapterNumber(cbzName)
		if label != "" {
			label = "Chapter " + label
		} else if volumeLabel := metadata.ExtractVolumeNumber(cbzName); volumeLabel != "" {
			label = "Volume " + volumeLabel
		} else {
			label = cbzName
		}
		key := metadata.MangaSourceKey(*manga)
		metadataqueue.Get().Submit(&metadataqueue.Task{
			Action:    "Check",
			Title:     manga.Title,
			Chapter:   label,
			DedupeKey: fmt.Sprintf("metadata:%s:%s:%s", key, "Check", cbzName),
			Run: func(ctx context.Context) error {
				return metadata.CheckCBZ(cbzPath)
			},
			OnSuccess: func() {
				switch {
				case hasChapter:
					if err := store.AdvanceChapterCheck(key, chapter); err != nil {
						log.Printf("[Metadata] could not advance checked chapter for %s: %v", cbzPath, err)
					}
				case hasVolume:
					if err := store.AdvanceVolumeCheck(key, volume); err != nil {
						log.Printf("[Metadata] could not advance checked volume for %s: %v", cbzPath, err)
					}
				}
			},
		})
	}()
	return nil
}

// guessExtension returns the file extension based on magic bytes
func guessExtension(data []byte) string {
	if len(data) < 4 {
		return "bin"
	}
	// WebP: RIFF....WEBP
	if data[0] == 0x52 && data[1] == 0x49 && data[2] == 0x46 && data[3] == 0x46 {
		return "webp"
	}
	// JPEG
	if data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "jpg"
	}
	// PNG
	if data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4E && data[3] == 0x47 {
		return "png"
	}
	// GIF
	if data[0] == 0x47 && data[1] == 0x49 && data[2] == 0x46 {
		return "gif"
	}
	return "bin"
}

// downloadImageWithRetry downloads a single image with retry logic
func (m *Manager) downloadImageWithRetry(ctx context.Context, imageURL, targetDir, filename, status string, callback ProgressCallback, progress float64, actualChapter, currentDownload, totalChaptersFound int) error {
	policy := siteRetryPolicy(m.config.Site)
	maxRetries := policy.MaxImageRetries
	baseBackoff := policy.ImageBackoff
	var lastErr error

	// notify logs each phase and pushes it through the progress callback so the
	// status bar updates live for every download, regardless of site.
	notify := func(message string) {
		log.Printf("[Downloader:%s] %s", filename, message)
		if callback != nil {
			callback(message, progress, actualChapter, currentDownload, totalChaptersFound)
		}
	}

	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(math.Pow(2, float64(attempt))) * baseBackoff
			notify(fmt.Sprintf("%s — retry %d/%d in %v (last error: %v)", status, attempt, maxRetries, backoff, lastErr))
			if !parser.SleepCtx(ctx, backoff) {
				log.Printf("[Downloader:%s] Retry cancelled for: %s", filename, imageURL)
				return ctx.Err()
			}
		}

		notify(fmt.Sprintf("%s (attempt %d/%d)", status, attempt+1, maxRetries))

		// Adaptive deadline for this attempt: starts at imageAttemptBase,
		// grows by imageAttemptStep after every failed image download of this
		// manga and resets to the base after any success. The parser helpers
		// apply the deadline to the request themselves.
		deadline := m.imageTimer.next()

		// Use parser's download function with CF support if needed.
		// FlameComics gets the shared keep-alive client with stall detection;
		// every other site keeps its legacy per-image download path.
		var err error
		if m.config.Site.GetSiteName() == "flamecomics" {
			err = parser.DownloadFlameComicsImageTimeout(ctx, filename, imageURL, targetDir, m.domain, deadline)
		} else if m.config.Site.GetSiteName() == "comix" {
			err = parser.DownloadConvertToJPGRenameWithRefererTimeout(ctx, filename, imageURL, targetDir, "https://comix.to/", deadline)
		} else if m.config.Site.NeedsCFBypass() {
			err = parser.DownloadConvertToJPGRenameCfTimeout(ctx, filename, imageURL, targetDir, m.domain, deadline)
		} else {
			err = parser.DownloadConvertToJPGRenameTimeout(ctx, filename, imageURL, targetDir, deadline)
		}

		if err == nil {
			m.imageTimer.succeed()
			return nil
		}
		lastErr = err
		m.imageTimer.fail()

		// FlameComics stall detection surfaces a StalledError; report it clearly
		// so the status bar shows the stall instead of sitting on "downloading".
		var stalled *parser.StalledError
		if errors.As(lastErr, &stalled) {
			notify(fmt.Sprintf("%s — STALLED (no data received), waiting to retry", status))
		}
	}

	return lastErr
}

// extractChapterNumber extracts the numeric chapter number from filenames like "ch001.cbz"
func extractChapterNumber(filename string) int {
	name := strings.TrimSuffix(filename, ".cbz")
	name = strings.TrimPrefix(name, "ch")
	parts := strings.Split(name, ".")
	if len(parts) == 0 {
		return 0
	}

	var chapterNum int
	fmt.Sscanf(parts[0], "%d", &chapterNum)
	return chapterNum
}
