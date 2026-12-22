package ui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"kansho/config"
	"kansho/mangadex"
	"kansho/metadata"
	"kansho/metadataqueue"
)

func (v *statisticsView) runCheck(full bool) {
	scope := v.selectedScope()
	ctx := v.startRun()
	go func() {
		defer v.finishRun()
		bookmarks, err := v.bookmarksForScope(scope)
		if err != nil {
			v.appendLog(fmt.Sprintf("Cannot load bookmarks: %v", err))
			return
		}
		mode := "resume"
		if full {
			mode = "full"
		}
		v.appendLog(fmt.Sprintf("Queueing metadata check (%s) for %d %s title(s)...", mode, len(bookmarks), strings.ToLower(string(scope))))

		totalFiles := 0
		queued := 0
		skipped := 0
		var wg sync.WaitGroup
		var progressMu sync.Mutex
		doneCount := 0
		failCount := 0
		platform := v.store.Platform()

		logProgress := func(force bool) {
			progressMu.Lock()
			c := doneCount
			f := failCount
			progressMu.Unlock()
			v.setProgressLog(fmt.Sprintf("Progress: checked %d/%d file(s), failures: %d", c, queued, f))
		}

		for _, bm := range bookmarks {
			if ctx.Err() != nil {
				v.appendLog("Metadata check stopped.")
				return
			}
			bm := bm
			var chapterCursor, volumeCursor float64
			if !full {
				key := metadata.MangaSourceKey(bm)
				stats, err := v.store.LookupChapterStats(key)
				if err == nil && stats != nil {
					chapterCursor = stats.LastCheckedChapter
					volumeCursor = stats.LastCheckedVolume
				}
				if err != nil {
					log.Printf("[Statistics] Could not read check cursor for %s: %v", bm.Title, err)
				}
			}
			files, err := uncheckedChapterFilesForRun(bm.Location, chapterCursor, volumeCursor, full)
			if err != nil || len(files) == 0 {
				continue
			}
			totalFiles += len(files)
			key := metadata.MangaSourceKey(bm)
			for _, file := range files {
				if ctx.Err() != nil {
					v.appendLog("Metadata check stopped while queueing.")
					return
				}
				file := file
				wg.Add(1)
				var doneOnce sync.Once
				done := func(count bool) {
					doneOnce.Do(func() {
						if count {
							progressMu.Lock()
							doneCount++
							progressMu.Unlock()
						}
						wg.Done()
					})
				}
				task := &metadataqueue.Task{
					Action:    metadataActionCheck,
					Title:     bm.Title,
					Chapter:   metadataChapterLabel(file),
					TitleKey:  key,
					DedupeKey: fmt.Sprintf("verify:%s:%s:%s", key, metadataActionCheck, file.Path),
					Run: func(ctx context.Context) error {
						err := metadata.CheckCBZ(file.Path)
						if err != nil {
							if dbErr := v.store.UpsertMetadataVerificationFailure(mangadex.MetadataVerificationFailure{
								MangaKey: key, Title: bm.Title, Type: bm.Type, Site: bm.Site, Location: bm.Location,
								FilePath: file.Path, FileName: file.Name, Error: err.Error(),
							}, platform); dbErr != nil {
								log.Printf("[Statistics] Could not store verification failure for %s: %v", file.Name, dbErr)
							}
							return err
						}
						if dbErr := v.store.DeleteMetadataVerificationFailure(platform, file.Path); dbErr != nil {
							log.Printf("[Statistics] Could not clear verification failure for %s: %v", file.Name, dbErr)
						}
						switch {
						case file.IsVolume:
							if dbErr := v.store.AdvanceVolumeCheck(key, file.VolumeNumber); dbErr != nil {
								log.Printf("[Statistics] Could not save checked volume for %s: %v", file.Name, dbErr)
							}
						case file.HasNumber:
							if dbErr := v.store.AdvanceChapterCheck(key, file.Number); dbErr != nil {
								log.Printf("[Statistics] Could not save checked chapter for %s: %v", file.Name, dbErr)
							}
						}
						return nil
					},
					OnSuccess: func() {
						done(true)
						logProgress(false)
					},
					OnError: func(err error) {
						if errors.Is(err, metadataqueue.ErrCanceled) || errors.Is(err, metadataqueue.ErrClosed) {
							done(false)
							return
						}
						progressMu.Lock()
						failCount++
						progressMu.Unlock()
						done(true)
						logProgress(false)
					},
				}
				if !metadataqueue.Get().Submit(task) {
					skipped++
					done(false)
					continue
				}
				queued++
			}
		}

		if totalFiles == 0 {
			v.appendLog("No CBZ files found for selected scope.")
			return
		}
		v.setProgressLog(fmt.Sprintf("Progress: checked 0/%d file(s), failures: 0", queued))
		v.appendLog(fmt.Sprintf("Checking %d file(s) across %d title(s)...", queued, len(bookmarks)))
		go func() {
			wg.Wait()
			v.refresh()
			logProgress(true)
			v.appendLog(fmt.Sprintf("Metadata check finished. Queued %d file(s), skipped %d already queued, failures: %d.", queued, skipped, failCount))
		}()
	}()
}

func (v *statisticsView) runRepair() {
	ctx := v.startRun()
	go func() {
		defer v.finishRun()
		platform := v.store.Platform()
		failures, err := v.store.ListMetadataVerificationFailures(platform)
		if err != nil {
			v.appendLog(fmt.Sprintf("Cannot load failures: %v", err))
			return
		}
		scope := v.selectedScope()
		if scope != statsScopeAll {
			bookmarks, err := v.bookmarksForScope(scope)
			if err != nil {
				v.appendLog(fmt.Sprintf("Cannot load bookmarks: %v", err))
				return
			}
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
		if len(failures) == 0 {
			v.appendLog("No failed verification files to repair.")
			return
		}

		bookmarks, _ := v.store.LoadBookmarks()
		byKey := map[string]config.Bookmarks{}
		for _, b := range bookmarks.Manga {
			byKey[metadata.MangaSourceKey(b)] = b
		}

		var wg sync.WaitGroup
		queued := 0
		skipped := 0
		noSource := 0
		var progressMu sync.Mutex
		doneCount := 0
		failCount := 0

		logProgress := func(force bool) {
			progressMu.Lock()
			c := doneCount
			f := failCount
			progressMu.Unlock()
			v.setProgressLog(fmt.Sprintf("Progress: repaired %d/%d file(s), failures: %d", c, queued, f))
		}

		for _, f := range failures {
			if ctx.Err() != nil {
				v.appendLog("Repair stopped.")
				return
			}
			f := f
			bm, ok := byKey[f.MangaKey]
			if !ok {
				for _, b := range bookmarks.Manga {
					if strings.EqualFold(strings.TrimSpace(b.Title), strings.TrimSpace(f.Title)) && strings.TrimSpace(b.Location) == strings.TrimSpace(f.Location) {
						bm = b
						ok = true
						break
					}
				}
			}
			if !ok {
				noSource++
				continue
			}
			info, sourceErr := resolveMetadataForBookmark(v.store, bm)
			if sourceErr != nil || info == nil {
				noSource++
				log.Printf("[Statistics] No metadata source for %s (%s): %v", bm.Title, f.FileName, sourceErr)
				continue
			}

			wg.Add(1)
			var doneOnce sync.Once
			done := func() {
				doneOnce.Do(func() {
					progressMu.Lock()
					doneCount++
					progressMu.Unlock()
					wg.Done()
				})
			}
			task := &metadataqueue.Task{
				Action:    metadataActionRepair,
				Title:     bm.Title,
				Chapter:   f.FileName,
				TitleKey:  f.MangaKey,
				DedupeKey: fmt.Sprintf("repair:%s:%s", f.MangaKey, f.FilePath),
				Run: func(ctx context.Context) error {
					_, err := metadata.RepairCBZ(v.store, info, f.FilePath)
					if err != nil {
						_ = v.store.UpsertMetadataVerificationFailure(mangadex.MetadataVerificationFailure{
							MangaKey: f.MangaKey, Title: bm.Title, Type: bm.Type, Site: bm.Site, Location: bm.Location,
							FilePath: f.FilePath, FileName: f.FileName, Error: err.Error(),
						}, platform)
						return err
					}
					_ = v.store.DeleteMetadataVerificationFailure(platform, f.FilePath)
					return nil
				},
				OnSuccess: func() {
					done()
					logProgress(false)
				},
				OnError: func(err error) {
					if errors.Is(err, metadataqueue.ErrCanceled) || errors.Is(err, metadataqueue.ErrClosed) {
						done()
						return
					}
					progressMu.Lock()
					failCount++
					progressMu.Unlock()
					done()
					logProgress(false)
				},
			}
			if !metadataqueue.Get().Submit(task) {
				skipped++
				done()
				continue
			}
			queued++
		}

		if queued == 0 {
			v.appendLog(fmt.Sprintf("No repairable files queued. No metadata source: %d. Skipped: %d.", noSource, skipped))
			go v.refresh()
			return
		}
		v.setProgressLog(fmt.Sprintf("Progress: repaired 0/%d file(s), failures: 0", queued))
		v.appendLog(fmt.Sprintf("Repairing %d failed file(s)... no metadata source: %d, skipped: %d", queued, noSource, skipped))
		go func() {
			wg.Wait()
			v.refresh()
			logProgress(true)
			v.appendLog(fmt.Sprintf("Repair finished. Queued %d file(s). No metadata source: %d. Skipped: %d. Failures: %d.", queued, noSource, skipped, failCount))
		}()
	}()
}

func uncheckedChapterFilesForRun(dir string, chapterCursor, volumeCursor float64, full bool) ([]metadata.ChapterFile, error) {
	if full {
		return metadata.ListChapterFiles(dir)
	}
	return uncheckedChapterFiles(dir, chapterCursor, volumeCursor)
}

func resolveMetadataForBookmark(store *mangadex.Store, manga config.Bookmarks) (*mangadex.MangaInfo, error) {
	manual, err := store.LookupManualMetadata(metadata.MangaSourceKey(manga))
	if err == nil && manual != nil {
		return manual, nil
	}
	if id := strings.TrimSpace(manga.MangaDexID); id != "" {
		local, err := store.LookupByID(id)
		if err != nil {
			return nil, err
		}
		if local != nil {
			return local, nil
		}
	}
	local, err := store.LookupByTitle(manga.Title)
	if err != nil {
		return nil, err
	}
	return local, nil
}
