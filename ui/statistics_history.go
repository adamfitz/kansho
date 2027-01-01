package ui

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"

	"kansho/mangadex"
)

const (
	historyPeriodDay    = "Last 1 day"
	historyPeriod7Days  = "Last 7 days"
	historyPeriod30Days = "Last 30 days"
	historyPeriodAll    = "All time"
	historyAllTitles    = "All titles"
)

func downloadPeriodSince(period string) int64 {
	now := time.Now().UTC().Unix()
	switch period {
	case historyPeriodDay:
		return now - 24*60*60
	case historyPeriod7Days:
		return now - 7*24*60*60
	case historyPeriod30Days:
		return now - 30*24*60*60
	default:
		return 0
	}
}

func (v *statisticsView) buildHistoryCard() fyne.CanvasObject {
	v.periodSelect = widget.NewSelect(
		[]string{historyPeriodDay, historyPeriod7Days, historyPeriod30Days, historyPeriodAll},
		nil,
	)
	v.periodSelect.SetSelected(historyPeriod7Days)
	v.periodSelect.OnChanged = func(string) { v.reloadHistory() }
	v.titleSelect = widget.NewSelect([]string{historyAllTitles}, nil)
	v.titleSelect.SetSelected(historyAllTitles)
	v.titleSelect.OnChanged = func(string) { v.reloadHistory() }

	exportButton := widget.NewButton("Export History", func() { v.exportHistory() })
	exportButton.Importance = widget.MediumImportance

	v.historyList = widget.NewList(
		func() int {
			v.historyMu.Lock()
			defer v.historyMu.Unlock()
			return len(v.historyRows)
		},
		func() fyne.CanvasObject {
			bg := canvas.NewRectangle(CardBackgroundColor)
			label := widget.NewLabel("template")
			value := widget.NewLabel("value")
			value.Alignment = fyne.TextAlignTrailing
			return container.NewStack(bg, container.NewBorder(nil, nil, nil, value, label))
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			v.historyMu.Lock()
			if int(id) >= len(v.historyRows) {
				v.historyMu.Unlock()
				return
			}
			item := v.historyRows[id]
			v.historyMu.Unlock()
			stack := obj.(*fyne.Container)
			border := stack.Objects[1].(*fyne.Container)
			border.Objects[0].(*widget.Label).SetText(item.Title)
			chapter := "Chapter " + item.ChapterNumber
			if strings.HasPrefix(item.ChapterNumber, "Vol. ") {
				chapter = "Volume " + strings.TrimPrefix(item.ChapterNumber, "Vol. ")
			}
			border.Objects[1].(*widget.Label).SetText(fmt.Sprintf("%s · %s",
				chapter, item.DownloadedAt.Local().Format("2006-01-02 15:04")))
		},
	)

	historyHeader := container.NewBorder(nil, nil,
		NewBoldLabel("Download History"),
		container.NewHBox(v.periodSelect, v.titleSelect, exportButton),
	)
	return NewCard(container.NewBorder(
		container.NewVBox(historyHeader, widget.NewSeparator()),
		nil, nil, nil, v.historyList,
	))
}

func (v *statisticsView) reloadHistory() {
	fyne.Do(func() {
		period := v.periodSelect.Selected
		title := v.titleSelect.Selected
		if title == historyAllTitles {
			title = ""
		}
		go v.loadHistory(period, title)
	})
}

func (v *statisticsView) loadHistory(period, title string) {
	titles, err := v.store.ListDownloadTitles()
	if err != nil {
		v.appendLog(fmt.Sprintf("Cannot load download titles: %v", err))
		return
	}
	rows, err := v.store.ListChapterDownloads(downloadPeriodSince(period), title)
	if err != nil {
		v.appendLog(fmt.Sprintf("Cannot load download history: %v", err))
		return
	}

	options := append([]string{historyAllTitles}, titles...)
	selected := historyAllTitles
	if title != "" {
		for _, candidate := range titles {
			if downloadTitleKey(candidate) == downloadTitleKey(title) {
				selected = candidate
				break
			}
		}
	}
	fyne.Do(func() {
		currentTitle := v.titleSelect.Selected
		if currentTitle == historyAllTitles {
			currentTitle = ""
		}
		if v.periodSelect.Selected != period || downloadTitleKey(currentTitle) != downloadTitleKey(title) {
			return
		}
		v.historyMu.Lock()
		v.historyRows = rows
		v.historyMu.Unlock()
		v.titleSelect.SetOptions(options)
		v.titleSelect.SetSelected(selected)
		v.historyList.Refresh()
	})
}

func downloadTitleKey(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

func (v *statisticsView) exportHistory() {
	v.historyMu.Lock()
	rows := append([]mangadex.ChapterDownload(nil), v.historyRows...)
	v.historyMu.Unlock()

	saveDialog := dialog.NewFileSave(func(writer fyne.URIWriteCloser, err error) {
		if err != nil {
			dialog.ShowError(err, v.parent)
			return
		}
		if writer == nil {
			return
		}
		defer writer.Close()
		if err := writeDownloadHistoryCSV(writer, rows); err != nil {
			dialog.ShowError(fmt.Errorf("write download history CSV: %w", err), v.parent)
			return
		}
		v.appendLog(fmt.Sprintf("Saved %d download history record(s).", len(rows)))
	}, v.parent)
	saveDialog.SetFileName("kansho-download-history.csv")
	saveDialog.SetFilter(storage.NewExtensionFileFilter([]string{".csv"}))
	saveDialog.Show()
}

func writeDownloadHistoryCSV(output io.Writer, rows []mangadex.ChapterDownload) error {
	writer := csv.NewWriter(output)
	if err := writer.Write([]string{"title", "chapter_number", "downloaded_at"}); err != nil {
		return err
	}
	for _, row := range rows {
		if err := writer.Write([]string{
			row.Title,
			row.ChapterNumber,
			row.DownloadedAt.UTC().Format(time.RFC3339),
		}); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}
