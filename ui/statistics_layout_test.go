package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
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
	panelGrid := findStatisticsPanelGrid(view.content)
	if panelGrid == nil {
		t.Fatal("statistics view is missing its two-column panel grid")
	}
	leftWidth := panelGrid.Objects[0].Size().Width
	rightWidth := panelGrid.Objects[1].Size().Width
	if leftWidth > rightWidth+1 || rightWidth > leftWidth+1 {
		t.Errorf("statistics panels are not split evenly: left=%v right=%v", leftWidth, rightWidth)
	}
	rightGrid := findStatisticsRightGrid(view.content)
	if rightGrid == nil {
		t.Fatal("statistics view is missing its history/log grid")
	}
	historyHeight := rightGrid.Objects[0].Size().Height
	logHeight := rightGrid.Objects[1].Size().Height
	if historyHeight > logHeight+1 || logHeight > historyHeight+1 {
		t.Errorf("history and logs are not split evenly: history=%v logs=%v",
			historyHeight, logHeight)
	}

	row := view.leftList.CreateItem()
	view.rows = []statRow{{label: "Short title", value: "12 failed file(s)"}}
	view.leftList.UpdateItem(0, row)
	shortRowWidth := row.MinSize().Width
	view.rows = []statRow{{label: strings.Repeat("Long failed verification title ", 20), value: "12 failed file(s)"}}
	view.leftList.UpdateItem(0, row)
	view.leftList.Refresh()
	if longRowWidth := row.MinSize().Width; longRowWidth > shortRowWidth {
		t.Errorf("long statistics title widened its row from %v to %v", shortRowWidth, longRowWidth)
	}
	rowLayout := row.(*fyne.Container).Objects[1].(*fyne.Container)
	titleLabel := rowLayout.Objects[0].(*widget.Label)
	valueLabel := rowLayout.Objects[1].(*widget.Label)
	if titleLabel.Truncation != fyne.TextTruncateEllipsis {
		t.Error("statistics title column should truncate with an ellipsis")
	}
	if valueLabel.Truncation != fyne.TextTruncateOff {
		t.Error("statistics value column should remain untruncated")
	}
	if got := valueLabel.Text; got != "12 failed file(s)" {
		t.Errorf("statistics value was obscured by title: got %q", got)
	}

	back := findStatisticsButton(view.content, "Back to Library")
	refresh := findStatisticsButton(view.content, "Refresh")
	check := findStatisticsButton(view.content, "Check metadata")
	checkAll := findStatisticsButton(view.content, "Full check (ignore previous)")
	repair := findStatisticsButton(view.content, "Repair all Failed")
	stop := findStatisticsButton(view.content, "Stop")
	export := findStatisticsButton(view.content, "Export List")
	if back == nil || refresh == nil || check == nil || checkAll == nil || repair == nil || stop == nil || export == nil {
		t.Fatal("statistics view is missing a header button")
	}
	for _, button := range []*widget.Button{back, refresh} {
		if got, want := button.Size().Height, check.Size().Height; got != want {
			t.Errorf("%q height = %v, want standard button height %v", button.Text, got, want)
		}
	}
	for _, button := range []*widget.Button{checkAll, repair, stop, export, back} {
		if got, want := button.Size().Width, check.Size().Width; got != want {
			t.Errorf("%q width = %v, want shared header button width %v", button.Text, got, want)
		}
	}
	buttonY := func(button *widget.Button) float32 {
		return app.Driver().AbsolutePositionForObject(button).Y
	}
	if !(buttonY(check) < buttonY(checkAll) && buttonY(checkAll) < buttonY(repair)) {
		t.Errorf("left header buttons are not stacked vertically: check=%v full=%v repair=%v",
			buttonY(check), buttonY(checkAll), buttonY(repair))
	}
	if !(buttonY(stop) < buttonY(export)) {
		t.Errorf("right header buttons are not stacked vertically: stop=%v export=%v",
			buttonY(stop), buttonY(export))
	}
	statsLabel := findStatisticsLabel(view.content, "Statistics")
	scopeLabel := findStatisticsLabel(view.content, "Scope:")
	pageTitle := findStatisticsCanvasText(view.content, "鑑賞 kansho")
	pageSubtitle := findStatisticsCanvasText(view.content, "Statistics")
	if statsLabel == nil || scopeLabel == nil || pageTitle == nil || pageSubtitle == nil {
		t.Fatal("statistics column header is missing a label")
	}
	objectY := func(obj fyne.CanvasObject) float32 {
		return app.Driver().AbsolutePositionForObject(obj).Y
	}
	if !(objectY(pageTitle) < objectY(pageSubtitle) && objectY(pageSubtitle) < objectY(view.repairStatus)) {
		t.Errorf("page header is not ordered Kansho, Statistics, repair status: %v, %v, %v",
			objectY(pageTitle), objectY(pageSubtitle), objectY(view.repairStatus))
	}
	if objectY(statsLabel) != objectY(scopeLabel) {
		t.Errorf("Statistics and Scope are not on the panel header line: %v, %v",
			objectY(statsLabel), objectY(scopeLabel))
	}
	refreshX := app.Driver().AbsolutePositionForObject(refresh).X
	leftPanel := panelGrid.Objects[0]
	leftPanelX := app.Driver().AbsolutePositionForObject(leftPanel).X
	panelCenter := leftPanelX + leftPanel.Size().Width/2
	refreshCenter := refreshX + refresh.Size().Width/2
	if refreshCenter < panelCenter-1 || refreshCenter > panelCenter+1 {
		t.Errorf("Refresh is not centered in the Statistics panel: x=%v center=%v",
			refreshX, panelCenter)
	}
	panelY := app.Driver().AbsolutePositionForObject(leftPanel).Y
	panelBottom := panelY + leftPanel.Size().Height
	refreshBottom := buttonY(refresh) + refresh.Size().Height
	if refreshBottom < panelBottom-80 {
		t.Errorf("Refresh is not at the bottom of the Statistics panel: button bottom=%v panel bottom=%v",
			refreshBottom, panelBottom)
	}
	repairX := app.Driver().AbsolutePositionForObject(repair).X
	stopX := app.Driver().AbsolutePositionForObject(stop).X
	if stopX <= repairX+repair.Size().Width {
		t.Errorf("right header actions do not follow the left header group: repair=%v stop=%v",
			repairX, stopX)
	}
	exportY := buttonY(export)
	if buttonY(back) <= exportY+export.Size().Height {
		t.Errorf("Back to Library is not below Export List: export y=%v back y=%v",
			exportY, buttonY(back))
	}
	longRepairStatus := strings.Repeat("Repair data ready: 120 failed files in 45 titles. ", 2)
	view.repairStatus.Text = longRepairStatus
	view.repairStatus.Refresh()
	if findStatisticsCanvasText(view.content, longRepairStatus) != view.repairStatus {
		t.Error("repair status is not fully visible in the page header")
	}
	leftScroll := panelGrid.Objects[0].(*container.Scroll)
	if findStatisticsCanvasText(leftScroll.Content, longRepairStatus) != nil {
		t.Error("repair status should not be in the Statistics panel")
	}
	if contentWidth := leftScroll.Content.MinSize().Width; contentWidth > leftScroll.Size().Width {
		t.Errorf("statistics panel content requires horizontal scrolling: content=%v panel=%v",
			contentWidth, leftScroll.Size().Width)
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
	case *container.Split:
		if button := findStatisticsButton(obj.Leading, text); button != nil {
			return button
		}
		return findStatisticsButton(obj.Trailing, text)
	}
	return nil
}

func findStatisticsPanelGrid(root fyne.CanvasObject) *fyne.Container {
	switch obj := root.(type) {
	case *fyne.Container:
		if len(obj.Objects) == 2 &&
			containsStatisticsLabel(obj.Objects[0], "Statistics") &&
			containsStatisticsLabel(obj.Objects[1], "Download History") {
			return obj
		}
		for _, child := range obj.Objects {
			if grid := findStatisticsPanelGrid(child); grid != nil {
				return grid
			}
		}
	case *container.Scroll:
		return findStatisticsPanelGrid(obj.Content)
	case *container.Split:
		if grid := findStatisticsPanelGrid(obj.Leading); grid != nil {
			return grid
		}
		return findStatisticsPanelGrid(obj.Trailing)
	}
	return nil
}

func findStatisticsRightGrid(root fyne.CanvasObject) *fyne.Container {
	switch obj := root.(type) {
	case *fyne.Container:
		if len(obj.Objects) == 2 &&
			containsStatisticsLabel(obj.Objects[0], "Download History") &&
			containsStatisticsLabel(obj.Objects[1], "Metadata Activity Logs") {
			return obj
		}
		for _, child := range obj.Objects {
			if grid := findStatisticsRightGrid(child); grid != nil {
				return grid
			}
		}
	case *container.Scroll:
		return findStatisticsRightGrid(obj.Content)
	case *container.Split:
		if grid := findStatisticsRightGrid(obj.Leading); grid != nil {
			return grid
		}
		return findStatisticsRightGrid(obj.Trailing)
	}
	return nil
}

func findStatisticsLabel(root fyne.CanvasObject, text string) *widget.Label {
	switch obj := root.(type) {
	case *widget.Label:
		if obj.Text == text {
			return obj
		}
	case *fyne.Container:
		for _, child := range obj.Objects {
			if label := findStatisticsLabel(child, text); label != nil {
				return label
			}
		}
	case *container.Scroll:
		return findStatisticsLabel(obj.Content, text)
	case *container.Split:
		if label := findStatisticsLabel(obj.Leading, text); label != nil {
			return label
		}
		return findStatisticsLabel(obj.Trailing, text)
	}
	return nil
}

func findStatisticsCanvasText(root fyne.CanvasObject, text string) *canvas.Text {
	switch obj := root.(type) {
	case *canvas.Text:
		if obj.Text == text {
			return obj
		}
	case *fyne.Container:
		for _, child := range obj.Objects {
			if found := findStatisticsCanvasText(child, text); found != nil {
				return found
			}
		}
	case *container.Scroll:
		return findStatisticsCanvasText(obj.Content, text)
	case *container.Split:
		if found := findStatisticsCanvasText(obj.Leading, text); found != nil {
			return found
		}
		return findStatisticsCanvasText(obj.Trailing, text)
	}
	return nil
}

func containsStatisticsLabel(root fyne.CanvasObject, text string) bool {
	switch obj := root.(type) {
	case *widget.Label:
		return obj.Text == text
	case *fyne.Container:
		for _, child := range obj.Objects {
			if containsStatisticsLabel(child, text) {
				return true
			}
		}
	case *container.Scroll:
		return containsStatisticsLabel(obj.Content, text)
	case *container.Split:
		return containsStatisticsLabel(obj.Leading, text) ||
			containsStatisticsLabel(obj.Trailing, text)
	}
	return false
}
