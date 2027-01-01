package ui

import (
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"kansho/mangadex"
)

func TestStatisticsViewPreservesWindowAndButtonLayout(t *testing.T) {
	app := test.NewApp()
	window := test.NewWindow(widget.NewLabel("library"))
	window.Resize(fyne.NewSize(1000, 650))
	t.Cleanup(func() {
		window.Close()
		app.Quit()
	})

	store, err := mangadex.OpenPath(filepath.Join(t.TempDir(), "statistics.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	original := window.Content()
	originalSize := window.Canvas().Size()
	view := newStatisticsView(window, store, original)
	if min := view.content.MinSize(); min.Width > originalSize.Width || min.Height > originalSize.Height {
		t.Fatalf("statistics minimum size %v exceeds initial size %v", min, originalSize)
	}
	window.SetContent(view.content)
	if got := window.Canvas().Size(); got != originalSize {
		t.Fatalf("statistics view changed window size to %v, want %v", got, originalSize)
	}

	back := findStatisticsButton(view.content, "Back to Library")
	refresh := findStatisticsButton(view.content, "Refresh")
	check := findStatisticsButton(view.content, "Check metadata")
	repair := findStatisticsButton(view.content, "Repair all Failed")
	stop := findStatisticsButton(view.content, "Stop")
	export := findStatisticsButton(view.content, "Export List")
	if back == nil || refresh == nil || check == nil || repair == nil || stop == nil || export == nil {
		t.Fatal("statistics view is missing a header button")
	}
	for _, button := range []*widget.Button{back, refresh} {
		if got, want := button.Size().Height, check.Size().Height; got != want {
			t.Errorf("%q height = %v, want standard button height %v", button.Text, got, want)
		}
	}
	repairX := app.Driver().AbsolutePositionForObject(repair).X
	stopX := app.Driver().AbsolutePositionForObject(stop).X
	exportX := app.Driver().AbsolutePositionForObject(export).X
	if stopX <= repairX+repair.Size().Width || exportX <= stopX {
		t.Errorf("header actions are not separated left-to-right: repair=%v stop=%v export=%v",
			repairX, stopX, exportX)
	}
	test.Tap(back)
	if window.Content() != original {
		t.Fatal("Back to Library did not restore the original content")
	}
	if got := window.Canvas().Size(); got != originalSize {
		t.Fatalf("returning to the library changed window size to %v, want %v", got, originalSize)
	}
}

func findStatisticsButton(root fyne.CanvasObject, text string) *widget.Button {
	switch obj := root.(type) {
	case *widget.Button:
		if obj.Text == text {
			return obj
		}
	case *fyne.Container:
		for _, child := range obj.Objects {
			if button := findStatisticsButton(child, text); button != nil {
				return button
			}
		}
	case *container.Scroll:
		return findStatisticsButton(obj.Content, text)
	}
	return nil
}
