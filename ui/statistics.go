package ui

import (
	"context"
	"fmt"
	"image/color"
	"sort"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"kansho/config"
	"kansho/mangadex"
	"kansho/metadata"
	"kansho/metadataqueue"
)

type statsScope string

const (
	statsScopeAll     statsScope = "All"
	statsScopeManga   statsScope = "Manga"
	statsScopeWebtoon statsScope = "Webtoon"
)

type statRow struct {
	heading bool
	label   string
	value   string
}

func ShowStatisticsView(parent fyne.Window) {
	store, err := mangadex.GetStore()
	if err != nil {
		dialog.ShowError(fmt.Errorf("cannot open Kansho database: %w", err), parent)
		return
	}
	original := parent.Content()
	view := newStatisticsView(parent, store, original)
	parent.SetContent(view.content)
	go view.refresh()
}

type statisticsView struct {
	parent   fyne.Window
	store    *mangadex.Store
	original fyne.CanvasObject
	content  fyne.CanvasObject

	scopeSelect  *widget.Select
	repairStatus *canvas.Text
	periodSelect *widget.Select
	titleSelect  *widget.Select

	leftList    *widget.List
	historyList *widget.List
	logText     *widget.Label

	mu          sync.Mutex
	rows        []statRow
	historyMu   sync.Mutex
	historyRows []mangadex.ChapterDownload
	logLines    []string
	logDirty    bool
	logFlush    bool
	lastSummary mangadex.Statistics
	failures    []mangadex.MetadataVerificationFailure

	runMu     sync.Mutex
	runCancel context.CancelFunc
}

func newStatisticsView(parent fyne.Window, store *mangadex.Store, original fyne.CanvasObject) *statisticsView {
	v := &statisticsView{parent: parent, store: store, original: original}
	v.scopeSelect = widget.NewSelect([]string{string(statsScopeAll), string(statsScopeManga), string(statsScopeWebtoon)}, nil)
	v.scopeSelect.SetSelected(string(statsScopeAll))
	v.repairStatus = canvas.NewText("Repair data: checking...", TextColorLight)
	v.repairStatus.TextSize = SubtitleTextSize
	v.repairStatus.Alignment = fyne.TextAlignCenter
	v.scopeSelect.OnChanged = func(string) {
		v.mu.Lock()
		rows := buildStatRows(v.lastSummary, v.failures, v.selectedScope())
		v.rows = rows
		v.mu.Unlock()
		v.leftList.Refresh()
		v.updateRepairStatus()
	}
	checkButton := widget.NewButton("Check metadata", func() { v.runCheck(false) })
	checkAllButton := widget.NewButton("Full check (ignore previous)", func() { v.runCheck(true) })
	repairButton := widget.NewButton("Repair all Failed", func() { v.runRepair() })
	stopButton := widget.NewButton("Stop", func() { v.stopQueue() })
	exportButton := widget.NewButton("Export List", func() { v.exportList() })
	backButton := widget.NewButton("Back to Library", func() {
		parent.SetContent(original)
		parent.RequestFocus()
	})
	refreshButton := widget.NewButton("Refresh", func() { go v.refresh() })
	for _, b := range []*widget.Button{checkButton, checkAllButton, repairButton, stopButton, exportButton, backButton, refreshButton} {
		b.Importance = widget.MediumImportance
	}
	buttonWidth := checkButton.MinSize().Width
	for _, button := range []*widget.Button{checkAllButton, repairButton} {
		buttonWidth = fyne.Max(buttonWidth, button.MinSize().Width)
	}
	buttonCell := func(button *widget.Button) fyne.CanvasObject {
		return container.NewGridWrap(fyne.NewSize(buttonWidth, button.MinSize().Height), button)
	}
	leftButtons := container.NewVBox(buttonCell(checkButton), buttonCell(checkAllButton), buttonCell(repairButton))
	rightButtons := container.NewVBox(buttonCell(stopButton), buttonCell(exportButton), buttonCell(backButton))

	titleText := canvas.NewText("鑑賞 kansho", TextColorLight)
	titleText.TextSize = TitleTextSize
	titleText.TextStyle = fyne.TextStyle{Bold: true}
	titleText.Alignment = fyne.TextAlignCenter
	subtitleText := canvas.NewText("Statistics", TextColorLight)
	subtitleText.TextSize = SubtitleTextSize
	subtitleText.Alignment = fyne.TextAlignCenter
	header := container.NewStack(
		container.NewCenter(container.NewVBox(titleText, subtitleText, v.repairStatus)),
		container.NewBorder(nil, nil,
			container.NewCenter(leftButtons),
			container.NewCenter(rightButtons),
		),
	)

	v.leftList = widget.NewList(
		func() int { v.mu.Lock(); defer v.mu.Unlock(); return len(v.rows) },
		func() fyne.CanvasObject {
			bg := canvas.NewRectangle(CardBackgroundColor)
			label := widget.NewLabel("template")
			label.Truncation = fyne.TextTruncateEllipsis
			value := widget.NewLabel("value")
			value.Alignment = fyne.TextAlignTrailing
			return container.NewStack(bg, container.NewBorder(nil, nil, nil, value, label))
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			v.mu.Lock()
			if int(id) >= len(v.rows) {
				v.mu.Unlock()
				return
			}
			row := v.rows[id]
			v.mu.Unlock()
			stack := obj.(*fyne.Container)
			bg := stack.Objects[0].(*canvas.Rectangle)
			border := stack.Objects[1].(*fyne.Container)
			label := border.Objects[0].(*widget.Label)
			value := border.Objects[1].(*widget.Label)
			label.SetText(row.label)
			value.SetText(row.value)
			if row.heading {
				bg.FillColor = color.RGBA{R: 230, G: 230, B: 245, A: 255}
				label.TextStyle = fyne.TextStyle{Bold: true}
			} else {
				bg.FillColor = CardBackgroundColor
				label.TextStyle = fyne.TextStyle{}
			}
			bg.Refresh()
			label.Refresh()
			value.Refresh()
		},
	)

	v.logText = widget.NewLabel("")
	v.logText.Wrapping = fyne.TextWrapWord

	statsHeader := container.NewBorder(nil, nil,
		NewBoldLabel("Statistics"),
		container.NewVBox(container.NewHBox(widget.NewLabel("Scope:"), v.scopeSelect)),
		nil,
	)
	leftHeader := container.NewVBox(statsHeader, widget.NewSeparator())
	leftFooter := container.NewVBox(widget.NewSeparator(), container.NewCenter(refreshButton))
	leftCard := NewCard(container.NewBorder(leftHeader, leftFooter, nil, nil, v.leftList))

	rightHeader := container.NewBorder(nil, nil, NewBoldLabel("Metadata Activity Logs"), nil, nil)
	rightCard := NewCard(container.NewBorder(container.NewVBox(rightHeader, widget.NewSeparator()), nil, nil, nil, container.NewVScroll(v.logText)))

	rightColumn := container.NewGridWithRows(
		2,
		container.NewScroll(v.buildHistoryCard()),
		container.NewScroll(rightCard),
	)
	contentArea := container.NewGridWithColumns(
		2,
		container.NewScroll(leftCard),
		container.NewScroll(rightColumn),
	)

	statusBar := NewMainStatusBar()
	mainLayout := container.NewBorder(
		container.NewPadded(header),
		container.NewPadded(statusBar.Bar),
		nil, nil,
		contentArea,
	)

	gradient := canvas.NewLinearGradient(GradientStartColor, GradientEndColor, GradientAngle)
	v.content = container.NewStack(gradient, mainLayout)
	return v
}

func (v *statisticsView) startRun() context.Context {
	v.runMu.Lock()
	defer v.runMu.Unlock()
	if v.runCancel != nil {
		v.runCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.runCancel = cancel
	return ctx
}

func (v *statisticsView) finishRun() {
	v.runMu.Lock()
	v.runCancel = nil
	v.runMu.Unlock()
}

func (v *statisticsView) stopQueue() {
	v.runMu.Lock()
	if v.runCancel != nil {
		v.runCancel()
	}
	v.runMu.Unlock()
	metadataqueue.Get().Cancel()
	v.appendLog("Stop requested. Queued metadata tasks canceled; running tasks stop when possible.")
}

func (v *statisticsView) appendLog(line string) {
	const maxLogLines = 400

	v.mu.Lock()
	v.logLines = append(v.logLines, line)
	if len(v.logLines) > maxLogLines {
		v.logLines = append([]string(nil), v.logLines[len(v.logLines)-maxLogLines:]...)
	}
	v.logDirty = true
	if v.logFlush {
		v.mu.Unlock()
		return
	}
	v.logFlush = true
	v.mu.Unlock()

	go func() {
		for {
			time.Sleep(150 * time.Millisecond)

			v.mu.Lock()
			text := strings.Join(v.logLines, "\n")
			v.logDirty = false
			v.mu.Unlock()

			fyne.Do(func() {
				v.logText.SetText(text)
				v.logText.Refresh()
			})

			v.mu.Lock()
			if !v.logDirty {
				v.logFlush = false
				v.mu.Unlock()
				return
			}
			v.mu.Unlock()
		}
	}()
}

func (v *statisticsView) setProgressLog(line string) {
	const maxLogLines = 400

	v.mu.Lock()
	if n := len(v.logLines); n > 0 && strings.HasPrefix(v.logLines[n-1], "Progress:") {
		v.logLines[n-1] = line
	} else {
		v.logLines = append(v.logLines, line)
	}
	if len(v.logLines) > maxLogLines {
		v.logLines = append([]string(nil), v.logLines[len(v.logLines)-maxLogLines:]...)
	}
	v.logDirty = true
	if v.logFlush {
		v.mu.Unlock()
		return
	}
	v.logFlush = true
	v.mu.Unlock()

	go func() {
		for {
			time.Sleep(150 * time.Millisecond)

			v.mu.Lock()
			text := strings.Join(v.logLines, "\n")
			v.logDirty = false
			v.mu.Unlock()

			fyne.Do(func() {
				v.logText.SetText(text)
				v.logText.Refresh()
			})

			v.mu.Lock()
			if !v.logDirty {
				v.logFlush = false
				v.mu.Unlock()
				return
			}
			v.mu.Unlock()
		}
	}()
}

func (v *statisticsView) refresh() {
	v.appendLog("Querying database...")
	stats, err := v.store.CollectStatistics()
	if err != nil {
		v.appendLog(fmt.Sprintf("Cannot load statistics: %v", err))
		v.reloadHistory()
		return
	}
	failures, err := v.store.ListMetadataVerificationFailures(v.store.Platform())
	if err != nil {
		v.appendLog(fmt.Sprintf("Cannot load verification failures: %v", err))
		v.reloadHistory()
		return
	}
	scope := v.selectedScope()
	rows := buildStatRows(stats, failures, scope)
	v.mu.Lock()
	v.lastSummary = stats
	v.failures = failures
	v.rows = rows
	v.mu.Unlock()
	fyne.Do(func() {
		v.leftList.Refresh()
		v.updateRepairStatus()
	})
	v.appendLog("Statistics loaded.")
	v.reloadHistory()
}

func (v *statisticsView) updateRepairStatus() {
	v.mu.Lock()
	failures := append([]mangadex.MetadataVerificationFailure(nil), v.failures...)
	v.mu.Unlock()

	scope := v.selectedScope()
	if scope != statsScopeAll {
		bookmarks, err := v.bookmarksForScope(scope)
		if err == nil {
			allowed := map[string]bool{}
			for _, b := range bookmarks {
				allowed[metadata.MangaSourceKey(b)] = true
			}
			filtered := failures[:0]
			for _, f := range failures {
				if allowed[f.MangaKey] {
					filtered = append(filtered, f)
				}
			}
			failures = filtered
		}
	}
	if len(failures) == 0 {
		v.repairStatus.Text = "Repair data: no failed files saved (run check first)"
		v.repairStatus.Refresh()
		return
	}
	groups := mangadex.GroupMetadataFailures(failures)
	v.repairStatus.Text = fmt.Sprintf("Repair data ready: %d failed file(s) in %d title(s)", len(failures), len(groups))
	v.repairStatus.Refresh()
}

func (v *statisticsView) updateRepairStatusLocked() {
	v.updateRepairStatus()
}

func buildStatRows(stats mangadex.Statistics, failures []mangadex.MetadataVerificationFailure, scope statsScope) []statRow {
	titleLabel := "Titles:"
	titleValue := stats.TotalTitles
	switch scope {
	case statsScopeManga:
		titleLabel = "Manga:"
		titleValue = stats.MangaCount
	case statsScopeWebtoon:
		titleLabel = "Webtoons:"
		titleValue = stats.WebtoonCount
	}
	rows := []statRow{
		{heading: true, label: "Library"},
		{label: titleLabel, value: fmt.Sprint(titleValue)},
		{label: "Manga", value: fmt.Sprint(stats.MangaCount)},
		{label: "Webtoons", value: fmt.Sprint(stats.WebtoonCount)},
		{label: "Other/blank type", value: fmt.Sprint(stats.OtherTypeCount)},
		{heading: true, label: "Status"},
	}
	if len(stats.StatusCounts) == 0 {
		rows = append(rows, statRow{label: "(none)"})
	}
	for _, it := range stats.StatusCounts {
		name := it.Status
		if strings.TrimSpace(name) == "" {
			name = "unknown"
		}
		rows = append(rows, statRow{label: name, value: fmt.Sprint(it.Count)})
	}
	rows = append(rows, statRow{heading: true, label: "Sites"})
	if len(stats.SiteCounts) == 0 {
		rows = append(rows, statRow{label: "(none)"})
	}
	for _, it := range stats.SiteCounts {
		rows = append(rows, statRow{label: it.Name, value: fmt.Sprint(it.Count)})
	}
	rows = append(rows,
		statRow{heading: true, label: "Metadata"},
		statRow{label: "Titles with metadata", value: fmt.Sprint(stats.Metadata.TitlesWithMetadata)},
		statRow{label: "MangaDex metadata", value: fmt.Sprint(stats.Metadata.MangaDex)},
		statRow{label: "Manual metadata", value: fmt.Sprint(stats.Metadata.Manual)},
		statRow{label: "No metadata", value: fmt.Sprint(stats.Metadata.NoMetadata)},
		statRow{heading: true, label: "Failed verification"},
	)
	groups := mangadex.GroupMetadataFailures(failures)
	if len(groups) == 0 {
		rows = append(rows, statRow{label: "No failed verification files"})
	}
	for _, g := range groups {
		rows = append(rows, statRow{label: g.Title, value: fmt.Sprintf("%d failed file(s)", len(g.Failures))})
	}
	return rows
}

func (v *statisticsView) selectedScope() statsScope {
	switch v.scopeSelect.Selected {
	case string(statsScopeManga):
		return statsScopeManga
	case string(statsScopeWebtoon):
		return statsScopeWebtoon
	default:
		return statsScopeAll
	}
}

func (v *statisticsView) bookmarksForScope(scope statsScope) ([]config.Bookmarks, error) {
	data, err := v.store.LoadBookmarks()
	if err != nil {
		return nil, err
	}
	out := make([]config.Bookmarks, 0, len(data.Manga))
	for _, b := range data.Manga {
		typ := strings.ToLower(strings.TrimSpace(b.Type))
		switch scope {
		case statsScopeManga:
			if typ == "manga" {
				out = append(out, b)
			}
		case statsScopeWebtoon:
			if typ == "webtoon" {
				out = append(out, b)
			}
		default:
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title) })
	return out, nil
}
