package ui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"kansho/cf"
	"kansho/config"
	"kansho/downloader"
	"kansho/mangadex"
	"kansho/metadata"
	"kansho/models"
	"kansho/parser"
	"kansho/refreshpool"
	"kansho/sites"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

// chapterState is the per-chapter download state shown in the chapter list.
type chapterState int

const (
	chapterNotDownloaded chapterState = iota
	chapterDownloaded
	chapterQueued
	chapterDownloading
	chapterWaitingCF
	chapterFailed
	chapterCancelled
)

// ChapterItem is a single row in the chapter list.
// The chapter list is split into three panes: name, progress bar, and the
// download indicator / action controls.
type ChapterItem struct {
	Name       string
	URL        string
	Downloaded bool
	State      chapterState
	Progress   float64
}

type chapterStatsRepository interface {
	UpsertChapterStats(string, mangadex.ChapterStats) error
	LookupChapterStats(string) (*mangadex.ChapterStats, error)
}

// ChapterListView is the right-hand card that shows the chapters for the
// currently selected manga. Each chapter row has three panes:
//   - Left:  the chapter name
//   - Middle: a per-chapter download progress bar
//   - Right:  a green tick (downloaded), a download arrow button (not
//     downloaded), and a red circle-with-slash button (cancel / delete),
//     right-aligned
//
// Selecting a manga loads ONLY the chapters that exist on disk plus any remote
// chapters that were previously fetched for that manga via the Refresh button.
// The per-manga remote chapter cache (remoteChapters) persists for the lifetime
// of the application, so switching away to another manga and back keeps showing
// the remote chapters. Remote chapters are NEVER loaded automatically; they are
// populated only when the user clicks Refresh. New chapters are added to the
// list but NOT downloaded until the user explicitly starts them.
type ChapterListView struct {
	Card                fyne.CanvasObject
	selectedMangaLabel  *widget.Label
	chapterList         *widget.List
	contentContainer    *fyne.Container
	downloadAllButton   *widget.Button
	refreshButton       *widget.Button
	downloadQueueButton *DownloadQueueButton
	loadingIndicator    *bashSpinner
	state               *KanshoAppState
	chapters            []*ChapterItem
	cfDialogShown       map[string]bool
	loadGeneration      int
	refreshing          bool
	// remoteChapters caches, per manga source identity, the chapters fetched
	// from the target site (chapter name -> download URL). It persists for the
	// lifetime of the application so refreshed chapters stay visible across
	// manga switches.
	remoteChapters    map[string]map[string]string
	chapterStats      *mangadex.ChapterStats
	chapterStatsStore chapterStatsRepository

	// disableMetadataPrompt lets tests avoid the background MangaDex prompt
	// goroutine, which would otherwise outlive a test and race with the next
	// Fyne test app.
	disableMetadataPrompt bool

	// statusBar is the main window's status bar. It is optional (nil in
	// tests); when attached, it shows the selected manga's site and chapter
	// counts.
	statusBar *MainStatusBar

	// MangaDex title information pane. The chapter list card is temporarily
	// replaced by the info pane when the user clicks the (i) info button; the
	// card's chapter-list chrome (header/footer) is hidden while it is shown.
	inInfoMode     bool
	infoBackButton *widget.Button
	infoTitleLabel *widget.Label
	chapterTop     *fyne.Container
	chapterBottom  *fyne.Container
	infoTop        *fyne.Container
	infoBottom     *fyne.Container
}

func NewChapterListView(state *KanshoAppState, downloadQueueButton *DownloadQueueButton) *ChapterListView {
	view := &ChapterListView{
		state:               state,
		chapters:            []*ChapterItem{},
		cfDialogShown:       make(map[string]bool),
		downloadQueueButton: downloadQueueButton,
		remoteChapters:      make(map[string]map[string]string),
	}

	view.selectedMangaLabel = widget.NewLabel("")
	view.selectedMangaLabel.Truncation = fyne.TextTruncateEllipsis
	view.selectedMangaLabel.TextStyle = fyne.TextStyle{Bold: true}

	// Download All button - adds all missing chapters for the selected manga
	// to the download queue
	view.downloadAllButton = widget.NewButton("Download All Missing", func() {
		view.onDownloadAllClicked()
	})
	view.downloadAllButton.Disable()

	// Refresh button - fetches the remote chapter list from the target site
	// and merges new (not downloaded) chapters into the list. Remote chapters
	// are never loaded automatically.
	view.refreshButton = widget.NewButtonWithIcon("Refresh", theme.ViewRefreshIcon(), func() {
		view.onRefreshClicked()
	})
	view.refreshButton.Disable()

	// Bash-style spinner (same animation as the main status bar) shown while
	// the chapter list is loading (from disk or the site)
	view.loadingIndicator = newBashSpinner()
	view.loadingIndicator.Hide()

	// The chapter list, split into 3 panes per row:
	// | chapter name | progress bar | tick / download / cross controls |
	view.chapterList = widget.NewList(
		func() int {
			return len(view.chapters)
		},
		view.createChapterRow,
		view.updateChapterRow,
	)

	view.contentContainer = container.NewStack(
		widget.NewLabel(""),
	)

	// Bottom bar: loading spinner (left), Refresh + Download All (right)
	bottomBar := container.NewBorder(
		nil,
		nil,
		view.loadingIndicator,
		nil,
		container.NewHBox(
			layout.NewSpacer(),
			view.refreshButton,
			view.downloadAllButton,
		),
	)

	// Chapter-list chrome (header + footer). Both top and bottom are stacks
	// with a chapter variant and an info-pane variant; Fyne skips hidden stack
	// children, so showing one hides the other without manual layout.
	view.chapterTop = container.NewVBox(
		NewBoldLabel("Chapter List"),
		NewSeparator(),
		view.selectedMangaLabel,
	)
	view.chapterBottom = container.NewVBox(
		NewSeparator(),
		bottomBar,
	)

	// Info-pane chrome: a back button + heading at the top, a spacer footer at
	// the bottom. Hidden until the user asks for MangaDex title info.
	view.infoTitleLabel = widget.NewLabel("MangaDex Title Information")
	view.infoTitleLabel.TextStyle = fyne.TextStyle{Bold: true}
	view.infoTitleLabel.Truncation = fyne.TextTruncateEllipsis
	view.infoBackButton = widget.NewButtonWithIcon("Back to Chapter List", theme.NavigateBackIcon(), func() {
		view.backToChapterList()
	})
	view.infoTop = container.NewVBox(
		container.NewBorder(nil, nil, view.infoBackButton, nil, view.infoTitleLabel),
		NewSeparator(),
	)
	view.infoBottom = container.NewVBox(NewSeparator())
	view.infoTop.Hide()
	view.infoBottom.Hide()

	cardContent := container.NewBorder(
		container.NewStack(view.chapterTop, view.infoTop),
		container.NewStack(view.chapterBottom, view.infoBottom),
		nil,
		nil,
		view.contentContainer,
	)

	view.Card = NewCard(cardContent)

	// Register queue callbacks so per-chapter progress and the download queue
	// summary button stay in sync with the active downloads.
	queue := config.GetDownloadQueue()
	queue.SetCallbacks(
		func(task *config.DownloadTask) {
			fyne.Do(func() {
				view.refreshAfterTaskChange()
			})
		},
		func(task *config.DownloadTask) {
			fyne.Do(func() {
				if task.Status == "completed" {
					view.updateStoredDownloadedCount(&task.Manga)
				}
				if task.Status == "waiting_cf" && !view.cfDialogShown[task.ID] {
					view.showCFDialog(task)
					view.cfDialogShown[task.ID] = true
				}
				view.refreshAfterTaskChange()
			})
		},
		func(taskID string) {
			fyne.Do(func() {
				delete(view.cfDialogShown, taskID)
				view.refreshAfterTaskChange()
			})
		},
		func() {
			fyne.Do(func() {
				view.refreshAfterTaskChange()
			})
		},
	)

	view.state.RegisterMangaSelectedCallback(func(id int) {
		view.onMangaSelected(id)
	})

	view.state.RegisterMangaDeletedCallback(func(id int) {
		if view.state.SelectedMangaID == -1 {
			view.showNoSelection()
		}
	})

	return view
}

// SetStatusBar attaches the main window's status bar to this view. The view
// keeps it up to date as the selection, chapter list, and download queue
// change. The bar is optional; without it the view works exactly as before.
func (v *ChapterListView) SetStatusBar(bar *MainStatusBar) {
	v.statusBar = bar
	v.updateStatusBar()
}

// ShowMangaInfo replaces the chapter list pane with the MangaDex title
// information for the given title. The chapter-list chrome is swapped for the
// info-pane chrome, and the user returns to the chapter list via the heading
// back button.
func (v *ChapterListView) ShowMangaInfo(info *mangadex.MangaInfo, bookmarkTitle string) {
	if info == nil {
		return
	}
	v.inInfoMode = true
	v.infoTitleLabel.SetText("MangaDex Title Information")
	v.infoTop.Show()
	v.infoBottom.Show()
	v.chapterTop.Hide()
	v.chapterBottom.Hide()

	infoContent := buildMangaInfoContent(v.state.Window, func(o fyne.CanvasObject) {
		v.setInfoContent(o)
	}, info, bookmarkTitle, "en")
	v.setInfoContent(infoContent)

	v.Card.Refresh()
}

// setInfoContent swaps the card's center content (used to redraw the info pane
// after a refresh).
func (v *ChapterListView) setInfoContent(o fyne.CanvasObject) {
	v.contentContainer.Objects = []fyne.CanvasObject{o}
	v.contentContainer.Refresh()
}

// backToChapterList restores the chapter list chrome and re-renders the
// chapters for the current selection.
func (v *ChapterListView) backToChapterList() {
	v.restoreChapterChrome()
	if v.state.SelectedMangaID >= 0 {
		v.onMangaSelected(v.state.SelectedMangaID)
	} else {
		v.showNoSelection()
	}
}

// restoreChapterChrome switches the card header/footer back from the info pane
// to the chapter list. Used when leaving the info pane, or automatically when
// the user selects a different manga. It does not touch the center content,
// which the caller re-renders.
func (v *ChapterListView) restoreChapterChrome() {
	if !v.inInfoMode {
		return
	}
	v.inInfoMode = false
	v.infoTop.Hide()
	v.infoBottom.Hide()
	v.chapterTop.Show()
	v.chapterBottom.Show()
	v.Card.Refresh()
}

func mangaSourceKey(manga *config.Bookmarks) string {
	if manga == nil {
		return ""
	}
	site := strings.ToLower(strings.TrimSpace(manga.Site))
	target := strings.TrimSpace(manga.Url)
	if target == "" {
		target = strings.ToLower(strings.TrimSpace(manga.Title))
	}
	sum := sha256.Sum256([]byte(site + "\x00" + target))
	return fmt.Sprintf("%x", sum)
}

func (v *ChapterListView) getChapterStatsStore() (chapterStatsRepository, error) {
	if v.chapterStatsStore != nil {
		return v.chapterStatsStore, nil
	}
	return mangadex.GetStore()
}

func (v *ChapterListView) loadChapterStats(manga *config.Bookmarks) {
	v.chapterStats = nil
	store, err := v.getChapterStatsStore()
	if err != nil {
		log.Printf("[UI] Failed to open database for chapter counts of %s: %v", manga.Title, err)
		return
	}
	stats, err := store.LookupChapterStats(mangaSourceKey(manga))
	if err != nil {
		log.Printf("[UI] Failed to load chapter counts for %s: %v", manga.Title, err)
		return
	}
	v.chapterStats = stats
}

func chapterStatsFromItems(manga *config.Bookmarks, items []*ChapterItem) mangadex.ChapterStats {
	downloaded := 0
	for _, item := range items {
		if item.Downloaded {
			downloaded++
		}
	}
	return mangadex.ChapterStats{
		Title:         manga.Title,
		Site:          manga.Site,
		URL:           manga.Url,
		Total:         len(items),
		Downloaded:    downloaded,
		NotDownloaded: len(items) - downloaded,
		LastRefresh:   "",
	}
}

func chapterStatsWithDownloaded(manga *config.Bookmarks, current mangadex.ChapterStats, downloaded int) mangadex.ChapterStats {
	total := current.Total
	if downloaded > total {
		total = downloaded
	}
	return mangadex.ChapterStats{
		Title:         manga.Title,
		Site:          manga.Site,
		URL:           manga.Url,
		Total:         total,
		Downloaded:    downloaded,
		NotDownloaded: total - downloaded,
		LastRefresh:   current.LastRefresh,
	}
}

// chapterStatsHasSnapshot reports whether stats came from a real chapter-list
// snapshot. A row with zero counts and no refresh date only exists to hold the
// metadata check cursor.
func chapterStatsHasSnapshot(stats *mangadex.ChapterStats) bool {
	return stats != nil && (stats.Total > 0 || stats.LastRefresh != "")
}

func chapterStatsEqual(a, b mangadex.ChapterStats) bool {
	return a.Title == b.Title && a.Site == b.Site && a.URL == b.URL &&
		a.Total == b.Total && a.Downloaded == b.Downloaded &&
		a.NotDownloaded == b.NotDownloaded
}

func (v *ChapterListView) saveChapterStats(manga *config.Bookmarks, stats mangadex.ChapterStats) (*mangadex.ChapterStats, error) {
	store, err := v.getChapterStatsStore()
	if err != nil {
		return nil, err
	}
	key := mangaSourceKey(manga)
	if err := store.UpsertChapterStats(key, stats); err != nil {
		return nil, err
	}
	return store.LookupChapterStats(key)
}

func downloadedChapterCount(items []*ChapterItem) int {
	downloaded := 0
	for _, item := range items {
		if item.Downloaded {
			downloaded++
		}
	}
	return downloaded
}

func (v *ChapterListView) syncSelectedChapterStats() {
	if !chapterStatsHasSnapshot(v.chapterStats) {
		return
	}
	manga := v.state.GetSelectedManga()
	if manga == nil {
		return
	}
	stats := chapterStatsWithDownloaded(manga, *v.chapterStats, downloadedChapterCount(v.chapters))
	if chapterStatsEqual(stats, *v.chapterStats) {
		return
	}
	saved, err := v.saveChapterStats(manga, stats)
	if err != nil {
		log.Printf("[UI] Failed to update chapter counts for %s: %v", manga.Title, err)
		return
	}
	if saved != nil {
		v.chapterStats = saved
	}
}

func (v *ChapterListView) updateStoredDownloadedCount(manga *config.Bookmarks) {
	store, err := v.getChapterStatsStore()
	if err != nil {
		log.Printf("[UI] Failed to open database for chapter counts of %s: %v", manga.Title, err)
		return
	}
	key := mangaSourceKey(manga)
	current, err := store.LookupChapterStats(key)
	if err != nil {
		log.Printf("[UI] Failed to load chapter counts for %s: %v", manga.Title, err)
		return
	}
	if !chapterStatsHasSnapshot(current) {
		return
	}
	localNames, err := readLocalChapterNames(manga)
	if err != nil {
		return
	}
	stats := chapterStatsWithDownloaded(manga, *current, len(localNames))
	if chapterStatsEqual(stats, *current) {
		return
	}
	if err := store.UpsertChapterStats(key, stats); err != nil {
		log.Printf("[UI] Failed to update chapter counts for %s: %v", manga.Title, err)
		return
	}
	saved, err := store.LookupChapterStats(key)
	if err != nil {
		log.Printf("[UI] Failed to reload chapter counts for %s: %v", manga.Title, err)
		return
	}
	if selected := v.state.GetSelectedManga(); saved != nil && mangaSourceKey(selected) == key {
		v.chapterStats = saved
	}
}

// updateStatusBar refreshes the main window status bar for the currently
// selected manga. Chapter counts are shown only from a complete snapshot loaded
// from the local database.
func (v *ChapterListView) updateStatusBar() {
	if v.statusBar == nil {
		return
	}

	manga := v.state.GetSelectedManga()
	if manga == nil {
		v.statusBar.SetIdle()
		return
	}

	site := manga.Site
	if site == "" && manga.Url != "" {
		if host, err := url.Parse(manga.Url); err == nil && host.Hostname() != "" {
			site = strings.TrimPrefix(host.Hostname(), "www.")
		}
	}

	var counts *chapterCounts
	// A row created only to hold the metadata check cursor has zero counts and
	// no refresh date; treat it as "no snapshot yet" so the status bar does not
	// show a bogus 0/0.
	if chapterStatsHasSnapshot(v.chapterStats) {
		counts = &chapterCounts{
			Total:         v.chapterStats.Total,
			Downloaded:    v.chapterStats.Downloaded,
			NotDownloaded: v.chapterStats.NotDownloaded,
			LastRefresh:   v.chapterStats.LastRefresh,
		}
	}
	v.statusBar.ShowManga(site, counts)
}

// onMangaSelected rebuilds the chapter list for the newly selected manga from
// the chapters that exist on disk merged with any remote chapters previously
// fetched for this manga via the Refresh button. It does NOT contact the target
// site; remote chapters are only populated when the user clicks Refresh. The
// cached remote chapters persist for the lifetime of the application.
func (v *ChapterListView) onMangaSelected(id int) {
	v.loadGeneration++
	v.refreshing = false

	// Selecting a different manga always exits the MangaDex info pane.
	v.restoreChapterChrome()

	manga := v.state.GetSelectedManga()
	if manga == nil {
		v.showNoSelection()
		return
	}

	v.selectedMangaLabel.SetText(manga.Title)
	v.downloadAllButton.Disable()
	v.refreshButton.Disable()
	v.chapters = []*ChapterItem{}
	v.chapterList.Refresh()
	v.startLoading()

	v.chapterStats = nil
	v.presentChapters(manga)
	v.loadChapterStats(manga)

	v.refreshAfterTaskChange()
	v.updateRefreshButton(manga)
	v.stopLoading()

	v.updateStatusBar()
}

// presentChapters builds the displayed chapter list for the selected manga from
// its on-disk chapters merged with the manga's cached remote chapters.
func (v *ChapterListView) presentChapters(manga *config.Bookmarks) {
	items := buildChapterItems(localChapterNames(manga), v.remoteChapters[mangaSourceKey(manga)])

	v.presentChapterItems(items)
}

func (v *ChapterListView) presentChapterItems(items []*ChapterItem) {
	v.chapters = items
	if len(items) == 0 {
		v.contentContainer.Objects = []fyne.CanvasObject{
			widget.NewLabel("No chapters found for this manga"),
		}
	} else {
		v.contentContainer.Objects = []fyne.CanvasObject{v.chapterList}
	}
	v.contentContainer.Refresh()
	v.chapterList.Refresh()
}

// localChapterNames lists the chapter CBZ files for the manga that exist on
// disk, sorted by name.
func readLocalChapterNames(manga *config.Bookmarks) ([]string, error) {
	if manga == nil || manga.Location == "" {
		return nil, nil
	}
	names, err := parser.LocalChapterList(manga.Location)
	if err != nil {
		log.Printf("[UI] Failed to list local chapters for %s: %v", manga.Title, err)
		return nil, err
	}
	sort.Strings(names)
	return names, nil
}

func localChapterNames(manga *config.Bookmarks) []string {
	names, _ := readLocalChapterNames(manga)
	return names
}

// buildChapterItems merges the on-disk chapters with the cached remote chapters
// into the ChapterItems shown in the chapter list. On-disk chapters are marked
// as downloaded; remote chapters that are not on disk keep their download URL
// so the user can start them.
func buildChapterItems(localNames []string, remote map[string]string) []*ChapterItem {
	downloaded := make(map[string]bool, len(localNames))
	for _, name := range localNames {
		downloaded[name] = true
	}

	names := make([]string, 0, len(localNames)+len(remote))
	seen := make(map[string]bool, len(localNames)+len(remote))
	for _, name := range localNames {
		if !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
	}
	for name := range remote {
		if !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
	}
	sort.Strings(names)

	items := make([]*ChapterItem, 0, len(names))
	for _, name := range names {
		item := &ChapterItem{Name: name, Downloaded: downloaded[name]}
		if url, ok := remote[name]; ok {
			item.URL = url
		}
		if item.Downloaded {
			item.State = chapterDownloaded
			item.Progress = 1.0
		} else {
			item.State = chapterNotDownloaded
		}
		items = append(items, item)
	}
	return items
}

// refreshAttemptTimeout bounds a single chapter-list scrape attempt. The
// refresh pool owns retries and backoff; it also grows this deadline by
// refreshAttemptTimeoutStep after every failed attempt on the site (adaptive
// timeout) and resets it back here after a success.
const refreshAttemptTimeout = 90 * time.Second

// refreshAttemptTimeoutStep is added to the site's attempt deadline after
// every failed scrape of that site.
const refreshAttemptTimeoutStep = 10 * time.Second

// onRefreshClicked submits a chapter-list refresh job to the dedicated
// refresh worker pool (refreshpool) instead of spawning its own goroutine.
// The pool serializes scrapes per site, caps global parallelism and applies
// exponential backoff with retries, so rate-limited or slow sites are handled
// without blocking downloads or the UI.
func (v *ChapterListView) onRefreshClicked() {
	if v.refreshing {
		return
	}
	manga := v.state.GetSelectedManga()
	if manga == nil {
		return
	}

	if models.IsLocalSite(manga.Site) {
		dialog.ShowInformation(
			"Local title",
			fmt.Sprintf("%q is a local-only title. Kansho reads its chapters from disk and does not refresh them from a website.\n\nUse the (i) MangaDex button to update metadata.", manga.Title),
			v.state.Window,
		)
		return
	}

	site := sites.GetSitePlugin(manga.Site)
	if site == nil || manga.Url == "" {
		log.Printf("[UI] No site plugin or URL for %s - nothing to refresh", manga.Title)
		dialog.ShowInformation(
			"No scraping source",
			fmt.Sprintf("%q has no usable site/URL source. Add a supported site and URL to refresh chapters.", manga.Title),
			v.state.Window,
		)
		return
	}

	v.refreshing = true
	v.refreshButton.Disable()
	v.startLoading()

	gen := v.loadGeneration
	bookmark := *manga
	title, siteName, targetURL := bookmark.Title, bookmark.Site, bookmark.Url
	var remote map[string]string

	submitted := refreshpool.Get().Submit(&refreshpool.Task{
		Site: siteName,
		Desc: title,
		// Reject duplicate submissions while this manga's fetch is already
		// pending or running somewhere in the pool.
		DedupeKey: "chapters:" + targetURL,
		// A CF challenge waits for the user to import bypass data; retrying
		// would just keep reopening the browser, so fail immediately and let
		// OnError show the import dialog.
		NoRetry: func(err error) bool {
			var cfErr *cf.CfChallengeError
			return errors.As(err, &cfErr)
		},
		// Adaptive attempt timeout: starts at refreshAttemptTimeout and grows
		// by TimeoutStep after every failed attempt until a scrape succeeds.
		AttemptTimeout: refreshAttemptTimeout,
		TimeoutStep:    refreshAttemptTimeoutStep,
		Run: func(ctx context.Context) error {
			fetched, err := downloader.FetchChapterURLsSingle(ctx, targetURL, site)
			if err != nil {
				return err
			}
			remote = fetched
			return nil
		},
		OnSuccess: func() {
			fyne.Do(func() {
				v.applyRefreshedChapters(&bookmark, remote, gen)
				v.finishRefresh(gen, "")
			})
		},
		OnError: func(err error) {
			var cfErr *cf.CfChallengeError
			if errors.As(err, &cfErr) {
				url := cfErr.URL
				fyne.Do(func() { v.finishRefresh(gen, url) })
				return
			}
			log.Printf("[UI] Failed to fetch remote chapters for %s: %v", title, err)
			fyne.Do(func() { v.finishRefresh(gen, "") })
		},
	})
	if !submitted {
		// Either this manga's fetch is already pending in the pool or the
		// submission was rejected - either way restore the button immediately.
		log.Printf("[UI] Refresh for %s not submitted (duplicate or rejected)", title)
		v.finishRefresh(gen, "")
	}
}

// finishRefresh ends a refresh run: restores the refresh button and loading
// indicator, and shows the CF import dialog when the failure was a Cloudflare
// challenge (re-triggering the refresh once fresh CF data is imported).
// Must be called on the UI goroutine; does nothing when gen is stale.
func (v *ChapterListView) finishRefresh(gen int, cfURL string) {
	if v.loadGeneration != gen {
		return
	}
	v.refreshing = false
	v.updateRefreshButton(v.state.GetSelectedManga())
	v.stopLoading()
	if cfURL != "" {
		ShowcfDialog(v.state.Window, cfURL, func() {
			v.onRefreshClicked()
		})
	}
}

func (v *ChapterListView) updateRefreshButton(manga *config.Bookmarks) {
	if manga == nil || models.IsLocalSite(manga.Site) {
		v.refreshButton.Disable()
		return
	}
	v.refreshButton.Enable()
}

func (v *ChapterListView) cacheRemoteChapters(key string, remote map[string]string) {
	cached := v.remoteChapters[key]
	if cached == nil {
		cached = make(map[string]string)
		v.remoteChapters[key] = cached
	}
	for name, chapterURL := range remote {
		cached[name] = chapterURL
	}
}

func (v *ChapterListView) applyRefreshedChapters(manga *config.Bookmarks, remote map[string]string, gen int) {
	key := mangaSourceKey(manga)
	v.cacheRemoteChapters(key, remote)
	localNames, localErr := readLocalChapterNames(manga)
	items := buildChapterItems(localNames, v.remoteChapters[key])

	selected := v.state.GetSelectedManga()
	isSelected := selected != nil && mangaSourceKey(selected) == key
	if v.loadGeneration == gen && isSelected {
		v.presentChapterItems(items)
		v.refreshAfterTaskChange()
	}

	if localErr == nil {
		stats := chapterStatsFromItems(manga, items)
		stats.LastRefresh = parser.CurrentDate()
		saved, err := v.saveChapterStats(manga, stats)
		if err != nil {
			log.Printf("[UI] Failed to store chapter counts for %s: %v", manga.Title, err)
		} else if saved != nil && isSelected {
			v.chapterStats = saved
		}
	}

	// Prompt to link MangaDex metadata if not already linked
	if !v.disableMetadataPrompt && v.loadGeneration == gen && isSelected {
		go v.promptForMangaDexMetadataIfNeeded(manga)
	}

	if v.loadGeneration != gen || !isSelected {
		return
	}
	v.updateStatusBar()
}

func (v *ChapterListView) promptForMangaDexMetadataIfNeeded(manga *config.Bookmarks) {
	if manga == nil {
		return
	}
	store, err := mangadex.GetStore()
	if err != nil {
		return
	}
	key := mangaSourceKey(manga)
	allowed, err := store.GetMetadataPromptAllowed(key)
	if err != nil || !allowed {
		return
	}
	info, _ := metadata.GetMangaInfoForBookmark(*manga)
	if info != nil {
		return
	}
	if id, parseErr := mangadex.ExtractID(manga.Url); parseErr == nil {
		local, _ := store.LookupByID(id)
		if local != nil {
			return
		}
	}
	fyne.Do(func() {
		cbox := widget.NewCheck("Don't ask again for this title", func(bool) {})
		dlg := dialog.NewCustomConfirm("Search MangaDex for title?", "Yes", "No", container.NewVBox(
			widget.NewLabel("This allows metadata to be added to the chapter file"),
			cbox,
		), func(yes bool) {
			if !yes {
				if cbox.Checked {
					_ = store.SetMetadataPromptAllowed(key, false)
				}
				return
			}
			if cbox.Checked {
				_ = store.SetMetadataPromptAllowed(key, false)
			}
			if v.state.Window == nil {
				return
			}
			ui := v.state
			ShowMangaTitleInfo(*manga, ui.Window, func(info *mangadex.MangaInfo, bookmarkTitle string) {
				if v == nil {
					return
				}
				v.ShowMangaInfo(info, bookmarkTitle)
			})
		}, v.state.Window)
		dlg.Show()
	})
}

// createChapterRow builds the template object for a chapter list row. It is
// split into three panes: chapter name, progress bar, and a right-aligned
// column of controls (green tick, download button, red X button).
func (v *ChapterListView) createChapterRow() fyne.CanvasObject {
	label := widget.NewLabel("template")
	label.Truncation = fyne.TextTruncateEllipsis

	progressBar := widget.NewProgressBar()
	progressBar.Min = 0
	progressBar.Max = 1

	// Green tick indicator for downloaded chapters. widget.Icon has no button
	// chrome and no hover highlight.
	tickIcon := widget.NewIcon(greenTickResource)
	tickIcon.Hide()

	// Download arrow icon for chapters that are not downloaded. It is a plain
	// tappable icon (no button chrome, no hover highlight) so the row controls
	// stay visually quiet, especially while a download is running.
	downloadButton := newIconButton(theme.DownloadIcon())

	// Red circle-with-slash icon: cancels an active download or deletes the
	// local chapter file (with confirmation). Like the download arrow it is a
	// plain tappable icon with no hover highlight.
	xButton := newIconButton(redNoEntryResource)

	rightColumn := container.NewHBox(tickIcon, downloadButton, xButton)
	// The Border places the control column on the far right of its grid cell.
	rightCell := container.NewBorder(nil, nil, nil, rightColumn)

	return container.NewGridWithColumns(3, label, progressBar, rightCell)
}

// updateChapterRow sets the contents and controls of a chapter list row based
// on the chapter's download state and any task in the download queue.
func (v *ChapterListView) updateChapterRow(id widget.ListItemID, item fyne.CanvasObject) {
	if int(id) >= len(v.chapters) {
		return
	}
	ch := v.chapters[id]

	grid := item.(*fyne.Container)
	label := grid.Objects[0].(*widget.Label)
	progressBar := grid.Objects[1].(*widget.ProgressBar)
	rightCell := grid.Objects[2].(*fyne.Container)
	rightColumn := rightCell.Objects[0].(*fyne.Container)
	tickIcon := rightColumn.Objects[0].(*widget.Icon)
	downloadButton := rightColumn.Objects[1].(*iconButton)
	xButton := rightColumn.Objects[2].(*iconButton)

	label.SetText(ch.Name)
	rowID := int(id)

	switch {
	case ch.Downloaded:
		// Downloaded: green tick indicator, X deletes the local file.
		progressBar.SetValue(1.0)
		tickIcon.Show()
		tickIcon.Refresh()
		downloadButton.Hide()
		xButton.Enable()
		xButton.OnTapped = func() {
			v.deleteChapterFile(rowID)
		}
	case ch.State == chapterQueued || ch.State == chapterDownloading || ch.State == chapterWaitingCF:
		// Active download: progress in the middle pane, X cancels it.
		progressBar.SetValue(ch.Progress)
		tickIcon.Hide()
		downloadButton.Disable()
		xButton.Enable()
		xButton.OnTapped = func() {
			v.cancelChapterTask(rowID)
		}
	default:
		// Not downloaded and idle: download button starts the download.
		progressBar.SetValue(0)
		tickIcon.Hide()
		downloadButton.Show()
		downloadButton.Enable()
		downloadButton.OnTapped = func() {
			v.startChapterDownload(rowID)
		}
		xButton.Disable()
	}
}

// isActiveTaskStatus returns true if the task status represents a download
// that is currently active (queued, downloading, waiting on a CF challenge, or
// skipped because no CF data was provided). Stale (finished) statuses are the
// only ones a chapter re-download may remove from the queue.
func isActiveTaskStatus(status string) bool {
	return status == "queued" || status == "downloading" || status == "waiting_cf" || status == "skipped_cf"
}

// startChapterDownload queues a single chapter for download via the download
// arrow button.
func (v *ChapterListView) startChapterDownload(id int) {
	if id < 0 || id >= len(v.chapters) {
		return
	}
	ch := v.chapters[id]
	manga := v.state.GetSelectedManga()
	if manga == nil {
		return
	}
	if ch.Downloaded {
		return
	}
	if ch.URL == "" {
		dialog.ShowInformation("Cannot Download", fmt.Sprintf("No download URL is available for '%s'", ch.Name), v.state.Window)
		return
	}

	queue := config.GetDownloadQueue()

	// If a stale (non-active) task still exists for this chapter, drop it so
	// the chapter can be re-queued.
	if task := queue.GetTaskForChapter(manga.Title, ch.Name); task != nil && !isActiveTaskStatus(task.Status) {
		if err := queue.RemoveTask(task.ID); err != nil {
			log.Printf("[UI] Failed to remove stale task %s: %v", task.ID, err)
		}
	}

	if _, err := queue.AddChapterTask(manga, ch.Name, ch.URL); err != nil {
		dialog.ShowError(err, v.state.Window)
		return
	}

	log.Printf("[UI] Queued chapter download: %s - %s", manga.Title, ch.Name)
	// Intentionally NO "added to download queue" dialog.
}

// cancelChapterTask cancels the active download task for a chapter.
func (v *ChapterListView) cancelChapterTask(id int) {
	if id < 0 || id >= len(v.chapters) {
		return
	}
	ch := v.chapters[id]
	manga := v.state.GetSelectedManga()
	if manga == nil {
		return
	}

	queue := config.GetDownloadQueue()
	task := queue.GetTaskForChapter(manga.Title, ch.Name)
	if task == nil {
		return
	}

	if err := queue.CancelTask(task.ID); err != nil {
		dialog.ShowError(err, v.state.Window)
		return
	}
	log.Printf("[UI] Cancelled chapter download: %s - %s", manga.Title, ch.Name)
}

// deleteChapterFile asks the user to confirm deletion of the local CBZ file
// for a chapter before removing it from disk.
func (v *ChapterListView) deleteChapterFile(id int) {
	if id < 0 || id >= len(v.chapters) {
		return
	}
	ch := v.chapters[id]
	manga := v.state.GetSelectedManga()
	if manga == nil || manga.Location == "" {
		return
	}

	dialog.ShowConfirm(
		"Delete Chapter",
		fmt.Sprintf("Delete '%s' from disk?\nThis cannot be undone.", ch.Name),
		func(confirmed bool) {
			if !confirmed {
				return
			}
			if err := deleteChapterFileOnDisk(manga.Location, ch.Name); err != nil {
				dialog.ShowError(err, v.state.Window)
				return
			}

			// Drop any stale (non-active) task for this chapter so its
			// completed/cancelled status does not re-mark the file as
			// downloaded on the next refresh.
			queue := config.GetDownloadQueue()
			if task := queue.GetTaskForChapter(manga.Title, ch.Name); task != nil && !isActiveTaskStatus(task.Status) {
				if err := queue.RemoveTask(task.ID); err != nil {
					log.Printf("[UI] Failed to remove stale task %s: %v", task.ID, err)
				}
			}

			log.Printf("[UI] Deleted chapter file: %s - %s", manga.Title, ch.Name)
			v.onMangaSelected(v.state.SelectedMangaID)
		},
		v.state.Window,
	)
}

// deleteChapterFileOnDisk removes a chapter CBZ file from the manga's local
// directory. Missing files are treated as success so the UI can reload.
func deleteChapterFileOnDisk(location, name string) error {
	expanded, err := parser.ExpandPath(location)
	if err != nil {
		return err
	}
	path := filepath.Join(expanded, name)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// onDownloadAllClicked adds all missing chapters for the currently selected
// manga to the download queue.
func (v *ChapterListView) onDownloadAllClicked() {
	manga := v.state.GetSelectedManga()
	if manga == nil {
		return
	}

	queue := config.GetDownloadQueue()
	added := 0
	for _, ch := range v.chapters {
		if ch.Downloaded || ch.URL == "" {
			continue
		}
		if queue.ChapterQueued(manga.Title, ch.Name) {
			continue
		}
		if _, err := queue.AddChapterTask(manga, ch.Name, ch.URL); err != nil {
			log.Printf("[UI] Failed to queue %s for %s: %v", ch.Name, manga.Title, err)
			continue
		}
		added++
	}

	log.Printf("[UI] Queued %d missing chapters for %s", added, manga.Title)
}

// refreshAfterTaskChange reconciles the chapter list with the current state of
// the download queue and updates the queue summary button.
func (v *ChapterListView) refreshAfterTaskChange() {
	if v.downloadQueueButton != nil {
		v.downloadQueueButton.Refresh()
	}

	if v.state.SelectedMangaID < 0 {
		return
	}

	// Re-read the on-disk chapters for the selected manga. A completed chapter
	// task is removed from the queue as soon as its download finishes, which can
	// happen before the UI processes the "completed" update, so the queue alone
	// cannot be relied on to know that a download succeeded. The disk is the
	// source of truth for whether a chapter has been downloaded.
	if v.reconcileDownloadedChapters() {
		v.syncSelectedChapterStats()
	}

	// Reset to the on-disk truth
	for _, ch := range v.chapters {
		if ch.Downloaded {
			ch.State = chapterDownloaded
			ch.Progress = 1.0
		} else {
			ch.State = chapterNotDownloaded
			ch.Progress = 0
		}
	}

	// Overlay active queue state
	for _, task := range config.GetDownloadQueue().GetTasks() {
		ch := v.findChapter(task.Manga.Title, task.Chapter)
		if ch == nil {
			continue
		}
		switch task.Status {
		case "queued":
			ch.State = chapterQueued
		case "downloading":
			ch.State = chapterDownloading
			ch.Progress = task.Progress
		case "waiting_cf", "skipped_cf":
			ch.State = chapterWaitingCF
		case "failed":
			ch.State = chapterFailed
		case "cancelled":
			ch.State = chapterCancelled
		case "completed":
			ch.Downloaded = true
			ch.State = chapterDownloaded
			ch.Progress = 1.0
		}
	}

	v.chapterList.Refresh()
	v.updateDownloadAllButton()
	v.updateStatusBar()
}

// reconcileDownloadedChapters marks every chapter in the list as downloaded when
// its CBZ file currently exists on disk for the selected manga. The on-disk
// state is the source of truth for whether a chapter has been downloaded: a
// chapter's completed queue task is removed from the queue as soon as it
// finishes, so the UI cannot rely on seeing the task to know the download
// succeeded.
func (v *ChapterListView) reconcileDownloadedChapters() bool {
	manga := v.state.GetSelectedManga()
	if manga == nil {
		return false
	}
	onDisk := make(map[string]bool)
	localNames, err := readLocalChapterNames(manga)
	if err != nil {
		return false
	}
	for _, name := range localNames {
		onDisk[name] = true
	}
	for _, ch := range v.chapters {
		ch.Downloaded = onDisk[ch.Name]
	}
	return true
}

// findChapter returns the chapter item for the given manga title and chapter,
// but only if the manga is the currently selected one.
func (v *ChapterListView) findChapter(mangaTitle, chapterName string) *ChapterItem {
	manga := v.state.GetSelectedManga()
	if manga == nil || manga.Title != mangaTitle {
		return nil
	}
	for _, ch := range v.chapters {
		if ch.Name == chapterName {
			return ch
		}
	}
	return nil
}

// updateDownloadAllButton enables "Download All Missing" only when there is at
// least one missing chapter that can still be added to the queue.
func (v *ChapterListView) updateDownloadAllButton() {
	hasMissing := false
	for _, ch := range v.chapters {
		if !ch.Downloaded && ch.URL != "" && ch.State != chapterQueued && ch.State != chapterDownloading {
			hasMissing = true
			break
		}
	}

	if hasMissing {
		v.downloadAllButton.Enable()
	} else {
		v.downloadAllButton.Disable()
	}
}

// showCFDialog displays the Cloudflare challenge dialog for a waiting task.
func (v *ChapterListView) showCFDialog(task *config.DownloadTask) {
	cfErr, ok := task.Error.(*cf.CfChallengeError)
	if !ok {
		return
	}

	ShowcfDialog(v.state.Window, cfErr.URL, func() {
		delete(v.cfDialogShown, task.ID)
		// Resume every CF-blocked task (including this one) whose bypass data
		// is now available, so downloads that were paused on a CF challenge
		// start again automatically after the data is imported.
		config.GetDownloadQueue().ResumeCfTasks()
	})
}

func (v *ChapterListView) startLoading() {
	v.loadingIndicator.Show()
	v.loadingIndicator.Start()
}

func (v *ChapterListView) stopLoading() {
	v.loadingIndicator.Stop()
	v.loadingIndicator.Hide()
}

func (v *ChapterListView) showNoSelection() {
	v.loadGeneration++
	v.refreshing = false

	// A cleared selection (e.g. the selected manga was deleted) also exits the
	// MangaDex info pane.
	v.restoreChapterChrome()

	v.chapters = []*ChapterItem{}
	v.chapterStats = nil
	v.downloadAllButton.Disable()
	v.refreshButton.Disable()
	v.selectedMangaLabel.SetText("")
	v.contentContainer.Objects = []fyne.CanvasObject{
		widget.NewLabel(""),
	}
	v.contentContainer.Refresh()
	v.stopLoading()
	v.updateStatusBar()
}

// RefreshChapterList triggers a chapter refresh (used by other UI components).
func (v *ChapterListView) RefreshChapterList() {
	v.onRefreshClicked()
}
