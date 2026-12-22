package ui

import (
	"encoding/csv"
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/storage"
	"fyne.io/fyne/v2/widget"

	"kansho/mangadex"
)

func (v *statisticsView) exportList() {
	v.mu.Lock()
	stats := v.lastSummary
	failures := append([]mangadex.MetadataVerificationFailure(nil), v.failures...)
	logLines := append([]string(nil), v.logLines...)
	v.mu.Unlock()

	text := buildStatisticsReport(stats, failures)
	logText := strings.Join(logLines, "\n")
	choice := widget.NewRadioGroup([]string{"Copy to clipboard", "Save as CSV", "Save as text", "Save activity log"}, nil)
	choice.SetSelected("Copy to clipboard")
	content := widget.NewForm(widget.NewFormItem("Format", choice))
	d := dialog.NewCustomConfirm("Export Statistics", "Export", "Cancel", content, func(ok bool) {
		if !ok {
			return
		}
		switch choice.Selected {
		case "Save as CSV":
			v.saveReportCSV(stats, failures)
		case "Save as text":
			v.saveReportText(text, "kansho-statistics.txt")
		case "Save activity log":
			v.saveReportText(logText, "kansho-statistics-log.txt")
		default:
			v.parent.Clipboard().SetContent(text)
			v.appendLog("Statistics copied to clipboard.")
		}
	}, v.parent)
	d.Show()
}

func buildStatisticsReport(stats mangadex.Statistics, failures []mangadex.MetadataVerificationFailure) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Kansho Statistics\nGenerated: %s\n\n", time.Now().Format(time.RFC3339))
	fmt.Fprintf(&b, "Library\nTotal titles: %d\nManga: %d\nWebtoons: %d\nOther/blank type: %d\n\n", stats.TotalTitles, stats.MangaCount, stats.WebtoonCount, stats.OtherTypeCount)
	b.WriteString("Status\n")
	for _, it := range stats.StatusCounts {
		fmt.Fprintf(&b, "%s: %d\n", it.Status, it.Count)
	}
	b.WriteString("\nSites\n")
	for _, it := range stats.SiteCounts {
		fmt.Fprintf(&b, "%s: %d\n", it.Name, it.Count)
	}
	b.WriteString("\nMetadata\n")
	fmt.Fprintf(&b, "Titles with metadata: %d\nMangaDex metadata: %d\nManual metadata: %d\nNo metadata: %d\n", stats.Metadata.TitlesWithMetadata, stats.Metadata.MangaDex, stats.Metadata.Manual, stats.Metadata.NoMetadata)
	b.WriteString("\nFailed verification\n")
	if len(failures) == 0 {
		b.WriteString("No failed verification files.\n")
	} else {
		for _, g := range mangadex.GroupMetadataFailures(failures) {
			fmt.Fprintf(&b, "%s - %d failed file(s)\n", g.Title, len(g.Failures))
			for _, f := range g.Failures {
				fmt.Fprintf(&b, "  - %s\t%s\t%s\n", f.FileName, f.FilePath, f.Error)
			}
		}
	}
	return b.String()
}

func (v *statisticsView) saveReportText(text string, name string) {
	saveDialog := dialog.NewFileSave(func(writer fyne.URIWriteCloser, err error) {
		if err != nil {
			dialog.ShowError(err, v.parent)
			return
		}
		if writer == nil {
			return
		}
		defer writer.Close()
		if _, err := writer.Write([]byte(text)); err != nil {
			dialog.ShowError(err, v.parent)
			return
		}
		v.appendLog("Saved: " + name)
	}, v.parent)
	saveDialog.SetFileName(name)
	saveDialog.SetFilter(storage.NewExtensionFileFilter([]string{".txt"}))
	saveDialog.Show()
}

func (v *statisticsView) saveReportCSV(stats mangadex.Statistics, failures []mangadex.MetadataVerificationFailure) {
	saveDialog := dialog.NewFileSave(func(writer fyne.URIWriteCloser, err error) {
		if err != nil {
			dialog.ShowError(err, v.parent)
			return
		}
		if writer == nil {
			return
		}
		defer writer.Close()
		w := csv.NewWriter(writer)
		_ = w.Write([]string{"section", "name", "value", "extra"})
		_ = w.Write([]string{"library", "total_titles", fmt.Sprint(stats.TotalTitles), ""})
		_ = w.Write([]string{"library", "manga", fmt.Sprint(stats.MangaCount), ""})
		_ = w.Write([]string{"library", "webtoon", fmt.Sprint(stats.WebtoonCount), ""})
		_ = w.Write([]string{"library", "other_type", fmt.Sprint(stats.OtherTypeCount), ""})
		for _, it := range stats.StatusCounts {
			_ = w.Write([]string{"status", it.Status, fmt.Sprint(it.Count), ""})
		}
		for _, it := range stats.SiteCounts {
			_ = w.Write([]string{"site", it.Name, fmt.Sprint(it.Count), ""})
		}
		_ = w.Write([]string{"metadata", "titles_with_metadata", fmt.Sprint(stats.Metadata.TitlesWithMetadata), ""})
		_ = w.Write([]string{"metadata", "mangadex_metadata", fmt.Sprint(stats.Metadata.MangaDex), ""})
		_ = w.Write([]string{"metadata", "manual_metadata", fmt.Sprint(stats.Metadata.Manual), ""})
		_ = w.Write([]string{"metadata", "no_metadata", fmt.Sprint(stats.Metadata.NoMetadata), ""})
		for _, f := range failures {
			_ = w.Write([]string{"failed_verification", f.Title, f.FileName, f.FilePath + " | " + f.Error})
		}
		w.Flush()
		if err := w.Error(); err != nil {
			dialog.ShowError(err, v.parent)
			return
		}
		v.appendLog("Statistics CSV saved.")
	}, v.parent)
	saveDialog.SetFileName("kansho-statistics.csv")
	saveDialog.SetFilter(storage.NewExtensionFileFilter([]string{".csv"}))
	saveDialog.Show()
}
