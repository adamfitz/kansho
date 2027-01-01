package ui

import (
	"fmt"
	"strings"
	"testing"

	"kansho/config"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
)

// TestGroupTasksByManga verifies that tasks are grouped by manga title in
// insertion order.
func TestGroupTasksByManga(t *testing.T) {
	tasks := []*config.DownloadTask{
		{Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "queued"},
		{Manga: config.Bookmarks{Title: "Manga B"}, Chapter: "b1.cbz", Status: "queued"},
		{Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a2.cbz", Status: "downloading"},
	}

	groups := groupTasksByManga(tasks)
	if len(groups) != 2 {
		t.Fatalf("expected 2 manga groups, got %d", len(groups))
	}
	if groups[0].title != "Manga A" || len(groups[0].tasks) != 2 {
		t.Fatalf("unexpected first group: %+v", groups[0])
	}
	if groups[1].title != "Manga B" || len(groups[1].tasks) != 1 {
		t.Fatalf("unexpected second group: %+v", groups[1])
	}
}

// findButton walks a canvas object tree looking for a button whose text
// matches.
func findButton(root fyne.CanvasObject, text string) *widget.Button {
	switch obj := root.(type) {
	case *widget.Button:
		if obj.Text == text {
			return obj
		}
	case *fyne.Container:
		for _, child := range obj.Objects {
			if btn := findButton(child, text); btn != nil {
				return btn
			}
		}
	}
	return nil
}

// findProgressBar walks a canvas object tree looking for a progress bar.
func findProgressBar(root fyne.CanvasObject) (*widget.ProgressBar, bool) {
	switch obj := root.(type) {
	case *widget.ProgressBar:
		return obj, true
	case *fyne.Container:
		for _, child := range obj.Objects {
			if bar, ok := findProgressBar(child); ok {
				return bar, true
			}
		}
	}
	return nil, false
}

// findScroll walks a canvas object tree looking for a scroll container.
func findScroll(root fyne.CanvasObject) (*container.Scroll, bool) {
	switch obj := root.(type) {
	case *container.Scroll:
		return obj, true
	case *fyne.Container:
		for _, child := range obj.Objects {
			if s, ok := findScroll(child); ok {
				return s, true
			}
		}
	}
	return nil, false
}

// findGradient walks a canvas object tree looking for a linear gradient.
func findGradient(root fyne.CanvasObject) (*canvas.LinearGradient, bool) {
	switch obj := root.(type) {
	case *canvas.LinearGradient:
		return obj, true
	case *fyne.Container:
		for _, child := range obj.Objects {
			if g, ok := findGradient(child); ok {
				return g, true
			}
		}
	}
	return nil, false
}

// findAllTexts collects every canvas.Text object in a canvas object tree.
func findAllTexts(root fyne.CanvasObject) []*canvas.Text {
	var texts []*canvas.Text
	switch obj := root.(type) {
	case *canvas.Text:
		texts = append(texts, obj)
	case *fyne.Container:
		for _, child := range obj.Objects {
			texts = append(texts, findAllTexts(child)...)
		}
	}
	return texts
}

// containsObject reports whether the target object is part of the tree rooted
// at root (compared by pointer identity).
func containsObject(root, target fyne.CanvasObject) bool {
	if root == target {
		return true
	}
	if c, ok := root.(*fyne.Container); ok {
		for _, child := range c.Objects {
			if containsObject(child, target) {
				return true
			}
		}
	}
	return false
}

// TestDownloadQueuePopupUsesScrollContainer verifies that the queue pop-up
// contains a scrollable list (so it is constrained and gets a scrollbar when
// too long) and a global "Cancel All" button in the header.
func TestDownloadQueuePopupUsesScrollContainer(t *testing.T) {
	app := test.NewApp()
	w := test.NewWindow(nil)
	t.Cleanup(func() {
		w.Close()
		app.Quit()
	})

	b := NewDownloadQueueButton(&KanshoAppState{Window: w})
	content := b.buildPopup()

	if _, ok := findScroll(content); !ok {
		t.Fatal("popup should contain a scroll container to constrain the queue list")
	}

	if btn := findButton(content, "Cancel All"); btn == nil {
		t.Error("popup header should contain a global 'Cancel All' button")
	} else if btn.Importance != widget.MediumImportance {
		t.Error("'Cancel All' should use the default styling like the main Kansho window buttons")
	}
	if btn := findButton(content, "Clear Retries"); btn == nil {
		t.Error("popup header should contain a 'Clear Retries' button")
	} else if btn.Importance != widget.MediumImportance {
		t.Error("'Clear Retries' should use the default styling like the main Kansho window buttons")
	}

	closeQueue := findButton(content, "Close Queue")
	if closeQueue == nil {
		t.Fatal("popup header should contain a 'Close Queue' button")
	}
	if closeQueue.Importance != widget.MediumImportance {
		t.Error("'Close Queue' button should use the default styling like the main Kansho window buttons")
	}
}

func TestDownloadQueueButtonUsesStandardHeightInHeader(t *testing.T) {
	app := test.NewApp()
	window := test.NewWindow(nil)
	window.Resize(fyne.NewSize(1000, 650))
	t.Cleanup(func() {
		window.Close()
		app.Quit()
	})

	queue := NewDownloadQueueButton(&KanshoAppState{Window: window})
	header, _ := NewHeader(queue.Card)
	window.SetContent(header)

	want := widget.NewButton("Check metadata", nil).MinSize().Height
	if got := queue.button.Size().Height; got != want {
		t.Errorf("download queue button height = %v, want standard button height %v", got, want)
	}
}

func TestDownloadQueuePopupHeaderButtonsUseStandardHeight(t *testing.T) {
	app := test.NewApp()
	window := test.NewWindow(nil)
	t.Cleanup(func() {
		window.Close()
		app.Quit()
	})

	queue := NewDownloadQueueButton(&KanshoAppState{Window: window})
	window.SetContent(queue.buildPopup())
	window.Resize(fyne.NewSize(1000, 650))

	want := queue.button.MinSize().Height
	for _, text := range []string{"Clear Retries", "Cancel All", "Close Queue"} {
		button := findButton(window.Content(), text)
		if button == nil {
			t.Fatalf("popup is missing %q button", text)
		}
		if got := button.Size().Height; got != want {
			t.Errorf("%q button height = %v, want %v", text, got, want)
		}
	}
}

// TestDownloadQueueEmptyOpensPopup verifies that clicking the queue button with
// an empty queue opens the queue pop-up (showing the empty state) rather than
// doing nothing or popping a dialog.
func TestDownloadQueueEmptyOpensPopup(t *testing.T) {
	state, _, w := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)

	overlaysBefore := len(w.Canvas().Overlays().List())
	b.showSummary()
	if len(w.Canvas().Overlays().List()) <= overlaysBefore {
		t.Fatal("expected the queue pop-up to open when the queue is empty")
	}
}

// TestGetStatusIcon verifies a status icon exists for every queue status.
func TestGetStatusIcon(t *testing.T) {
	for _, status := range []string{"queued", "downloading", "waiting_cf", "skipped_cf", "completed", "cancelled", "failed"} {
		if getStatusIcon(status) == "" {
			t.Errorf("missing status icon for %q", status)
		}
	}
}

// TestUnfinishedTaskRowHasActionButton verifies that a task that did not finish
// downloading gets an action button — "Start" for a user-stopped (cancelled)
// task, "Retry" for a failed or CF-blocked one — while active tasks do not.
func TestUnfinishedTaskRowHasActionButton(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)

	task := &config.DownloadTask{ID: "failed", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "failed"}
	if btn := findButton(b.taskSummaryRow(task), "Retry"); btn == nil {
		t.Error("failed task row should have a Retry button")
	}
	task = &config.DownloadTask{ID: "waiting_cf", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "waiting_cf"}
	if btn := findButton(b.taskSummaryRow(task), "Retry"); btn == nil {
		t.Error("waiting_cf task row should have a Retry button")
	}
	task = &config.DownloadTask{ID: "skipped_cf", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "skipped_cf"}
	if btn := findButton(b.taskSummaryRow(task), "Retry"); btn == nil {
		t.Error("skipped_cf task row should have a Retry button")
	}
	task = &config.DownloadTask{ID: "cancelled", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "cancelled"}
	if btn := findButton(b.taskSummaryRow(task), "Start"); btn == nil {
		t.Error("cancelled task row should have a Start button")
	}

	for _, status := range []string{"queued", "downloading", "completed"} {
		task := &config.DownloadTask{ID: status, Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: status}
		if btn := findButton(b.taskSummaryRow(task), "Retry"); btn != nil {
			t.Errorf("%s task row should NOT have a Retry button", status)
		}
		if btn := findButton(b.taskSummaryRow(task), "Start"); btn != nil {
			t.Errorf("%s task row should NOT have a Start button", status)
		}
	}
}

// TestRetryRowLabelIsCentreWithButtonRight verifies that a retryable task row
// lays the chapter label out in the centre (so it gets the remaining width and
// does not wrap/break) with the action button hugging the right edge.
func TestRetryRowLabelIsCentreWithButtonRight(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)

	task := &config.DownloadTask{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "cancelled"}
	row := b.taskSummaryRow(task)

	border, ok := row.(*fyne.Container)
	if !ok {
		t.Fatal("retryable task row should be a container")
	}

	// container.NewBorder stores the centre object first, then the right.
	label, ok := border.Objects[0].(*widget.Label)
	if !ok {
		t.Fatalf("row centre should be the chapter label, got %T", border.Objects[0])
	}
	btn, ok := border.Objects[1].(*widget.Button)
	if !ok || btn.Text != "Start" {
		t.Fatalf("row right element should be the Start button, got %T", border.Objects[1])
	}

	// After laying out the row, the label must occupy most of the width and the
	// button must sit at the right edge.
	row.Resize(fyne.NewSize(500, 30))
	if label.Size().Width <= 0 {
		t.Fatal("label should have a non-zero width in the row layout")
	}
	if btn.Position().X <= label.Position().X {
		t.Error("Start button should be positioned to the right of the label")
	}
	if btn.Position().X+btn.Size().Width > row.Size().Width {
		t.Error("Start button should hug the right edge of the row")
	}
}

// TestActiveDownloadTasks verifies that activeDownloadTasks returns every
// task that is currently downloading (all concurrent downloads) in queue order,
// or nil when nothing is downloading.
func TestActiveDownloadTasks(t *testing.T) {
	tasks := []*config.DownloadTask{
		{Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "queued"},
		{Manga: config.Bookmarks{Title: "Manga B"}, Chapter: "b1.cbz", Status: "downloading"},
		{Manga: config.Bookmarks{Title: "Manga C"}, Chapter: "c1.cbz", Status: "downloading"},
		{Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a2.cbz", Status: "queued"},
	}
	active := activeDownloadTasks(tasks)
	if len(active) != 2 {
		t.Fatalf("expected the two downloading tasks, got %+v", active)
	}
	if active[0].Chapter != "b1.cbz" || active[1].Chapter != "c1.cbz" {
		t.Fatalf("expected queue-order active tasks, got %+v", active)
	}

	if active := activeDownloadTasks([]*config.DownloadTask{
		{Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "queued"},
	}); len(active) != 0 {
		t.Fatalf("expected nil when nothing is downloading, got %+v", active)
	}
}

// TestFirstActiveTask verifies firstActiveTask returns the first concurrent
// download, or nil when idle.
func TestFirstActiveTask(t *testing.T) {
	if got := firstActiveTask([]*config.DownloadTask{
		{Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "queued"},
	}); got != nil {
		t.Fatalf("expected nil when idle, got %+v", got)
	}

	got := firstActiveTask([]*config.DownloadTask{
		{Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "queued"},
		{Manga: config.Bookmarks{Title: "Manga B"}, Chapter: "b1.cbz", Status: "downloading"},
		{Manga: config.Bookmarks{Title: "Manga C"}, Chapter: "c1.cbz", Status: "downloading"},
	})
	if got == nil || got.Chapter != "b1.cbz" {
		t.Fatalf("expected the first downloading task, got %+v", got)
	}
}

// TestActiveTaskRowShowsProgressAndStopButton verifies that the currently
// downloading task row is split into a left chapter pane and a right pane with
// a live progress bar and a Stop button.
func TestActiveTaskRowShowsProgressAndStopButton(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)

	task := &config.DownloadTask{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "downloading", Progress: 0.42}
	row := b.activeTaskRow(task)

	grid, ok := row.(*fyne.Container)
	if !ok {
		t.Fatal("active task row should be a container")
	}
	if grid.Layout == nil || fmt.Sprintf("%T", grid.Layout) != "*layout.gridLayout" {
		t.Fatalf("active task row should split into two columns, got %T", grid.Layout)
	}
	if len(grid.Objects) != 2 {
		t.Fatalf("expected two panes (left chapter, right progress), got %d", len(grid.Objects))
	}

	if btn := findButton(grid.Objects[1], "Stop"); btn == nil {
		t.Error("right pane should contain a Stop button")
	}
	progress, ok := findProgressBar(grid.Objects[1])
	if !ok {
		t.Fatal("right pane should contain a progress bar")
	}
	if progress.Value != 0.42 {
		t.Errorf("progress bar should reflect task progress, got %f", progress.Value)
	}
}

// TestRebuildPopupUsesCancelQueuePerManga verifies that each manga group in the
// queue pop-up has a "Cancel Queue" button (labelled as such, distinct from the
// global "Cancel All" header button) that cancels only the queued chapters of
// that manga, not its currently downloading chapter.
func TestRebuildPopupUsesCancelQueuePerManga(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)
	b.buildPopup()

	tasks := []*config.DownloadTask{
		{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "downloading"},
		{ID: "2", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a2.cbz", Status: "queued"},
		{ID: "3", Manga: config.Bookmarks{Title: "Manga B"}, Chapter: "b1.cbz", Status: "queued"},
	}
	b.rebuildPopup(tasks, activeDownloadTasks(tasks))

	// Each manga group (Manga A with two chapters, Manga B with one) gets its
	// own "Cancel Queue" button — and the list must NOT reuse the global
	// "Cancel All" label, which stays reserved for the header.
	if btn := findButton(b.listBox, "Cancel Queue"); btn == nil {
		t.Error("manga groups should each have a 'Cancel Queue' button")
	} else if btn.Importance != widget.HighImportance {
		t.Error("'Cancel Queue' button should stand out with high importance")
	}
	count := 0
	for _, obj := range b.listBox.Objects {
		if btn := findButton(obj, "Cancel Queue"); btn != nil {
			count++
		}
	}
	if count != 2 {
		t.Errorf("expected one 'Cancel Queue' button per manga group, got %d", count)
	}
	if btn := findButton(b.listBox, "Cancel All"); btn != nil {
		t.Error("'Cancel All' must only appear in the pop-up header, not per manga group")
	}
}

// TestRebuildPopupShowsAllConcurrentDownloads verifies that every concurrent
// download (all tasks with status "downloading") gets its own row with a
// progress bar in the "Currently Downloading" section at the top of the list,
// and that each downloading chapter also gets a progress bar beside its row in
// the manga group.
func TestRebuildPopupShowsAllConcurrentDownloads(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)
	b.buildPopup()

	tasks := []*config.DownloadTask{
		{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "downloading", Progress: 0.2},
		{ID: "2", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a2.cbz", Status: "downloading", Progress: 0.5},
		{ID: "3", Manga: config.Bookmarks{Title: "Manga B"}, Chapter: "b1.cbz", Status: "downloading", Progress: 0.8},
		{ID: "4", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a3.cbz", Status: "queued"},
	}
	b.rebuildPopup(tasks, activeDownloadTasks(tasks))

	// Every active task must be tracked by the in-place widgets map...
	if len(b.activeRows) != 3 {
		t.Fatalf("expected 3 tracked active rows, got %d", len(b.activeRows))
	}
	for _, id := range []string{"1", "2", "3"} {
		if row := b.activeRows[id]; row == nil || row.progress == nil {
			t.Errorf("active row for task %s should be tracked with a progress bar", id)
		}
	}
	// ...and each downloading chapter's manga-group row must track a progress bar.
	if b.summaryRows["1"] == nil || b.summaryRows["2"] == nil || b.summaryRows["3"] == nil {
		t.Error("each downloading chapter should register a progress bar in its manga group row")
	}
	if b.summaryRows["4"] != nil {
		t.Error("a queued task should not get a progress bar")
	}
}

// TestUpdateActiveRowsInPlaceMovesConcurrentBars verifies a progress tick
// updates every concurrent download's progress bar in both places (the
// "Currently Downloading" row and the manga-group row) without a rebuild.
func TestUpdateActiveRowsInPlaceMovesConcurrentBars(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)
	b.buildPopup()

	tasks := []*config.DownloadTask{
		{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "downloading", Progress: 0.2},
		{ID: "2", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a2.cbz", Status: "downloading", Progress: 0.5},
	}
	b.rebuildPopup(tasks, activeDownloadTasks(tasks))

	tasks[0].Progress = 0.9
	tasks[1].Progress = 0.7
	b.updateActiveRowsInPlace(tasks)

	if got := b.activeRows["1"].progress.Value; got != 0.9 {
		t.Errorf("active row 1 progress should be 0.9, got %f", got)
	}
	if got := b.activeRows["2"].progress.Value; got != 0.7 {
		t.Errorf("active row 2 progress should be 0.7, got %f", got)
	}
	if got := b.summaryRows["1"].Value; got != 0.9 {
		t.Errorf("manga-group row 1 progress should be 0.9, got %f", got)
	}
	if got := b.summaryRows["2"].Value; got != 0.7 {
		t.Errorf("manga-group row 2 progress should be 0.7, got %f", got)
	}
}

// TestTaskSummaryRowDownloadingHasProgressBar verifies a downloading chapter's
// summary row shows a live progress bar beside the label.
func TestTaskSummaryRowDownloadingHasProgressBar(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)

	task := &config.DownloadTask{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "downloading", Progress: 0.33}
	row := b.taskSummaryRow(task)

	progress, ok := findProgressBar(row)
	if !ok {
		t.Fatal("downloading task summary row should contain a progress bar")
	}
	if progress.Value != 0.33 {
		t.Errorf("progress bar should reflect task progress, got %f", progress.Value)
	}
	if b.summaryRows["1"] != progress {
		t.Error("downloading task progress bar should be tracked for in-place updates")
	}
	if btn := findButton(row, "Retry"); btn != nil {
		t.Error("downloading task row should NOT have a Retry button")
	}
}

// TestIsRetryableTaskStatus verifies which statuses are retryable.
func TestIsRetryableTaskStatus(t *testing.T) {
	for _, status := range []string{"failed", "cancelled", "waiting_cf", "skipped_cf"} {
		if !isRetryableTaskStatus(status) {
			t.Errorf("%s should be retryable", status)
		}
	}
	for _, status := range []string{"queued", "downloading", "completed"} {
		if isRetryableTaskStatus(status) {
			t.Errorf("%s should NOT be retryable", status)
		}
	}
}

// TestStatusEmojiForMessage verifies the state glyph reflects what the current
// download is doing: downloading, stalled, in backoff, packaging, or starting.
func TestStatusEmojiForMessage(t *testing.T) {
	cases := map[string]string{
		"Chapter 3/19: Downloading image 8/10":                                                "⬇",
		"Chapter 3/19: Downloading image 8/10 (attempt 1/3)":                                  "⬇",
		"Chapter 3/19: Downloading image 8/10 — STALLED (no data received), waiting to retry": "⚠",
		"Chapter 3/19: Downloading image 8/10 — retry 2/3 in 4s (last error: ...)":            "⏳",
		"Chapter 3/19: Creating CBZ file...":                                                  "📦",
		"Found 2 new chapters to download":                                                    "▶",
		"Starting download...":                                                                "▶",
	}
	for msg, want := range cases {
		if got := statusEmojiForMessage(msg); got != want {
			t.Errorf("statusEmojiForMessage(%q) = %q, want %q", msg, got, want)
		}
	}
}

// TestSiteNameForTask verifies the badge site name prefers the bookmark's site
// field and falls back to the URL hostname.
func TestSiteNameForTask(t *testing.T) {
	task := &config.DownloadTask{Manga: config.Bookmarks{Site: "FlameComics", Url: "https://flamecomics.xyz/manga/xyz"}}
	if got := siteNameForTask(task); got != "FlameComics" {
		t.Errorf("expected bookmark site name, got %q", got)
	}

	task = &config.DownloadTask{Manga: config.Bookmarks{Url: "https://www.example.com/manga/xyz"}}
	if got := siteNameForTask(task); got != "example.com" {
		t.Errorf("expected hostname fallback, got %q", got)
	}

	if got := siteNameForTask(nil); got != "" {
		t.Errorf("expected empty for nil task, got %q", got)
	}
}

// TestTruncateMangaTitle verifies long titles are fixed to a specific length
// with an ellipsis, short titles are unchanged, and the truncation is rune-safe.
func TestTruncateMangaTitle(t *testing.T) {
	short := "One Piece"
	if got := truncateMangaTitle(short, 30); got != short {
		t.Errorf("short title should be unchanged, got %q", got)
	}

	long := "The 100 Girlfriends Who Really, Really, Really, Really, REALLY Love You"
	got := truncateMangaTitle(long, 30)
	if len([]rune(got)) != 30 {
		t.Errorf("truncated title should be exactly 30 runes, got %d (%q)", len([]rune(got)), got)
	}
	if runes := []rune(got); runes[len(runes)-1] != '…' {
		t.Errorf("truncated title should end with an ellipsis, got %q", got)
	}

	if got := truncateMangaTitle("日本語の長いタイトルテスト", 5); got != "日本語の…" {
		t.Errorf("rune-safe truncation failed, got %q", got)
	}
}

// TestRefreshPopupThrottlesStructuralRebuilds verifies that a pure progress tick
// on the task currently being displayed updates the active row and status bar in
// place instead of rebuilding the whole list.
func TestRefreshPopupThrottlesStructuralRebuilds(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)
	b.buildPopup()

	task := &config.DownloadTask{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "downloading", Progress: 0.2}
	b.refreshPopup([]*config.DownloadTask{task})
	firstRebuild := b.lastFullRebuild
	if firstRebuild.IsZero() || b.lastStructureKey == "" {
		t.Fatal("first refresh should rebuild and record its structure key")
	}

	// Pure progress tick: same task pointer, same status → in-place update.
	task.Progress = 0.6
	task.StatusMessage = "Chapter 1/1: Downloading image 2/5"
	b.refreshPopup([]*config.DownloadTask{task})

	if !b.lastFullRebuild.Equal(firstRebuild) {
		t.Error("progress tick should not trigger a full list rebuild")
	}
	if b.activeRows[task.ID] == nil || b.activeRows[task.ID].progress.Value != 0.6 {
		t.Errorf("active row progress should update in place, got %+v", b.activeRows[task.ID])
	}
	if !strings.Contains(b.statusMessage.Text, "Downloading image 2/5") {
		t.Errorf("status bar should reflect the progress tick, got %q", b.statusMessage.Text)
	}
}

// TestRefreshPopupCoalescesRapidStructuralChanges verifies that structural
// changes arriving inside the throttle window are coalesced into a scheduled
// rebuild instead of rebuilding the list immediately.
func TestRefreshPopupCoalescesRapidStructuralChanges(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)
	b.buildPopup()

	task := &config.DownloadTask{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "downloading", Progress: 0.2}
	b.refreshPopup([]*config.DownloadTask{task})
	firstRebuild := b.lastFullRebuild

	task.Status = "completed"
	b.refreshPopup([]*config.DownloadTask{task})

	if b.pendingRebuild == nil {
		t.Error("rapid structural change should schedule a coalesced rebuild")
	}
	if !b.lastFullRebuild.Equal(firstRebuild) {
		t.Error("coalesced rebuild should not run immediately")
	}
	if b.pendingRebuild != nil {
		b.pendingRebuild.Stop()
		b.pendingRebuild = nil
	}
}

// TestUpdateStatusBar verifies the footer status bar shows the site in the
// badge and the truncated manga title plus status message, and shows the idle
// state when nothing is downloading.
func TestUpdateStatusBar(t *testing.T) {
	state, _, _ := newChapterListViewTest(t, "")
	b := NewDownloadQueueButton(state)
	b.buildPopup()

	active := &config.DownloadTask{
		ID:            "1",
		Manga:         config.Bookmarks{Title: "The 100 Girlfriends Who Really, Really, Really, Really, REALLY Love You", Site: "FlameComics"},
		Chapter:       "a1.cbz",
		Status:        "downloading",
		StatusMessage: "Chapter 3/19: Downloading image 8/10 — retry 2/3 in 4s",
	}
	b.updateStatusBar([]*config.DownloadTask{active})
	if b.statusBadge.Text != "FlameComics ⏳" {
		t.Errorf("expected badge with site and backoff glyph, got %q", b.statusBadge.Text)
	}
	if !strings.HasPrefix(b.statusMessage.Text, "The 100 Girlfriends Who Reall…") {
		t.Errorf("expected message to start with truncated manga title, got %q", b.statusMessage.Text)
	}
	if !strings.HasSuffix(b.statusMessage.Text, active.StatusMessage) {
		t.Errorf("expected message to contain the status message, got %q", b.statusMessage.Text)
	}

	// With multiple concurrent downloads the status bar must call out how many
	// other downloads are running alongside the first active task.
	b.updateStatusBar([]*config.DownloadTask{
		{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "downloading", StatusMessage: "Chapter 1/1: Downloading image 3/5"},
		{ID: "2", Manga: config.Bookmarks{Title: "Manga B"}, Chapter: "b1.cbz", Status: "downloading", StatusMessage: "Chapter 1/1: Downloading image 1/5"},
	})
	if !strings.Contains(b.statusMessage.Text, "(+1 more concurrent download)") {
		t.Errorf("expected concurrent-download count in status bar, got %q", b.statusMessage.Text)
	}

	b.updateStatusBar([]*config.DownloadTask{
		{Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "queued"},
	})
	if b.statusBadge.Text != "⏸ Idle" {
		t.Errorf("expected Idle badge with no active task, got %q", b.statusBadge.Text)
	}

	b.updateStatusBar(nil)
	if b.statusBadge.Text != "⏸ Idle" || b.statusMessage.Text != "No downloads in queue" {
		t.Errorf("expected empty idle message, got badge=%q message=%q", b.statusBadge.Text, b.statusMessage.Text)
	}
}

// TestDownloadQueuePopupHasStatusBar verifies the pop-up wires the footer
// status badge and message labels into its layout and that the status bar
// reflects the current download.
func TestDownloadQueuePopupHasStatusBar(t *testing.T) {
	app := test.NewApp()
	w := test.NewWindow(nil)
	t.Cleanup(func() {
		w.Close()
		app.Quit()
	})

	b := NewDownloadQueueButton(&KanshoAppState{Window: w})
	content := b.buildPopup()

	if b.statusBadge == nil || b.statusMessage == nil {
		t.Fatal("popup should create the footer status badge and message labels")
	}
	if !containsObject(content, b.statusBadge) || !containsObject(content, b.statusMessage) {
		t.Fatal("status bar labels should be part of the popup layout")
	}

	// The status bar should reflect the current download once the popup refreshes.
	b.updateStatusBar([]*config.DownloadTask{
		{ID: "1", Manga: config.Bookmarks{Title: "Manga A"}, Chapter: "a1.cbz", Status: "downloading", StatusMessage: "Chapter 3/19: Downloading image 8/10"},
	})
	if b.statusBadge.Text == "" || b.statusMessage.Text == "" {
		t.Error("status bar labels should be populated after updateStatusBar")
	}
}

// TestDownloadQueueHeaderMatchesKanshoStyle verifies the pop-up header mirrors
// the main Kansho header: a large, bold, centred "Download Queue" title with an
// initialised overall-counts subtitle and the same purple gradient background
// as the main window.
func TestDownloadQueueHeaderMatchesKanshoStyle(t *testing.T) {
	app := test.NewApp()
	w := test.NewWindow(nil)
	t.Cleanup(func() {
		w.Close()
		app.Quit()
	})

	b := NewDownloadQueueButton(&KanshoAppState{Window: w})
	content := b.buildPopup()

	var title *canvas.Text
	for _, txt := range findAllTexts(content) {
		if txt.Text == "Download Queue" {
			title = txt
			break
		}
	}
	if title == nil {
		t.Fatal("popup header should contain a 'Download Queue' title text")
	}
	if title.TextSize != TitleTextSize {
		t.Errorf("header title should use the main header title size (%d), got %v", TitleTextSize, title.TextSize)
	}
	if !title.TextStyle.Bold {
		t.Error("header title should be bold like the main Kansho header")
	}
	if title.Alignment != fyne.TextAlignCenter {
		t.Error("header title should be centered like the main Kansho header")
	}

	if b.subtitleText == nil || b.subtitleText.Text == "" {
		t.Error("header subtitle with overall queue counts should be initialised")
	} else if b.subtitleText.TextSize != SubtitleTextSize {
		t.Errorf("header subtitle should use the main header subtitle size (%d), got %v", SubtitleTextSize, b.subtitleText.TextSize)
	}

	if _, ok := findGradient(content); !ok {
		t.Error("popup should have the purple gradient background like the main window")
	}
}
