# Database Access Inventory

Inventory covers the local SQLite database (`mangadex.Store`), its callers, and tests. MangaDex HTTP API calls and preferences JSON are excluded. Download history stores title, chapter number, timestamp, and a normalized title key; it does not store chapter paths.

The lock column refers to Kansho's advisory database lock (`kansho_locks`), acquired and released by `withWriteTx`. `withWrite` uses only an in-process mutex. Backup counts as a write because it creates a database file.

| Filename | Function name | Read-only? | Write action? | Transaction lock taken/released? |
|---|---|---:|---:|---|
| [store.go](./mangadex/store.go) | `GetStore`, `ReopenDefault`, `Open` | No | Yes—initialization/migration may write | Conditional—`Open` runs lock-protected bookmark sync |
| [store.go](./mangadex/store.go) | `OpenPath`, `openPathForPlatform`, `EnsureSchema`, `migrateLegacyDatabase` | No | Yes—schema/migration | No |
| [store.go](./mangadex/store.go) | `LookupByTitle`, `LookupByID`, `LookupManualMetadata`, `LookupChapterStats`, `Count`, `IntegrityCheck`, `GetMetadataPromptAllowed`, `GetCoverCache`, `ListCoverCache`, `scanRow` | Yes | No | No |
| [store.go](./mangadex/store.go) | `SetTitleAlias`, `UpsertManualMetadata`, `DeleteManualMetadata`, `Upsert`, `UpsertChapterStats`, `SetMetadataPromptAllowed`, `SetCoverCache` | No | Yes | Yes—via `withWriteTx` |
| [store.go](./mangadex/store.go) | `AdvanceChapterCheck`, `AdvanceVolumeCheck` | No | Yes | No—process mutex only |
| [download_history.go](../mangadex/download_history.go) | `RecordChapterDownload` | No | Yes—atomic insert/update | No—process mutex and SQLite busy timeout |
| [download_history.go](../mangadex/download_history.go) | `ListDownloadTitles`, `ListChapterDownloads` | Yes | No | No |
| [store.go](./mangadex/store.go) | `Backup` | No | Yes—writes backup DB file | No |
| [store.go](./mangadex/store.go) | `Compact`, `Restore` | No | Yes—modifies/replaces DB | No |
| [store.go](./mangadex/store.go) | `ValidateSchema` | Yes | No | No |
| [store.go](./mangadex/store.go) | `Close` | No | No—closes connection | No |
| [bookmarks.go](./mangadex/bookmarks.go) | `LoadBookmarks`, `LoadPlatformBookmarks`, `BookmarkStatuses`, `titleStatusesByID`, `titleStatusesByTitle`, `LoadBookmarkTypeEntries`, `getMeta`, `readPlatformBookmarkRows` | Yes | No | No directly; `readPlatformBookmarkRows` may run inside a caller's transaction |
| [bookmarks.go](./mangadex/bookmarks.go) | `ApplyBookmarkTypeUpdates`, `ImportBookmarks`, `SaveBookmarks`, `ApplyRootToBookmarks`, `ApplyBookmarkRootUpdates`, `SyncPlatformBookmarks`, `syncPlatformBookmarksTx`, `deduplicatePlatformBookmarks`, `SetBookmarkMangaDexID`, `migrateLegacyBookmarksToPlatform`, `migrateLegacyBookmarks`, `insertMissingBookmarks`, `setMeta` | No | Yes | Yes—transaction helpers acquire/release it |
| [locks.go](./mangadex/locks.go) | `withWriteTx` | No | Yes | Yes—acquires and releases |
| [locks.go](./mangadex/locks.go) | `withWrite` | No | Yes, through callback | No—process mutex only |
| [locks.go](./mangadex/locks.go) | `acquireWriteLock`, `releaseWriteLock`, `ClearLocks`, `checkpoint` | No | Yes | Acquire/release helpers manage the lock row; `ClearLocks` clears rows without acquiring; checkpoint does not acquire |
| [locks.go](./mangadex/locks.go) | `currentLock`, `LockCount` | Yes | No | No |
| [migrate.go](./mangadex/migrate.go) | `CompareWith`, `comparisonSpecs`, `sourceTableExists` | Yes | No | No |
| [migrate.go](./mangadex/migrate.go) | `MergeMissingFrom` | No | Yes—merges rows | Yes—acquires/releases |
| [migrate.go](./mangadex/migrate.go) | `attachSource`, `detachSource` | Yes—connection attachment only | No | No |
| [verification_failures.go](./mangadex/verification_failures.go) | `ListMetadataVerificationFailures` | Yes | No | No |
| [verification_failures.go](./mangadex/verification_failures.go) | `UpsertMetadataVerificationFailure`, `DeleteMetadataVerificationFailure`, `ClearMetadataVerificationFailures` | No | Yes | Yes—via `withWriteTx` |
| [statistics.go](./mangadex/statistics.go) | `CollectStatistics`, `manualMetadataKeys`, `linkedMangaDexKeys` | Yes | No | No |
| [bookmarksImport.go](./ui/bookmarksImport.go) | `ShowImportBookmarksDialog` | No—loads then saves | Yes | Yes—save uses a lock-protected transaction |
| [mangaInfo.go](./ui/mangaInfo.go) | `ShowMangaTitleInfo` | Yes | No directly | No |
| [mangaInfo.go](./ui/mangaInfo.go) | `storeFetchedInfo`, `displayWithEnglishTitle`, `fetchAndShow` | No—lookup plus save | Yes | Yes—save uses lock-protected store methods |
| [mangaInfo.go](./ui/mangaInfo.go) | `ShowMangaTitleLookup`, `buildMangaInfoContent` | No—reads and may write | Yes | Yes—conditional, through store methods |
| [titlesImport.go](./ui/titlesImport.go) | `startTitleImport`, `addImportedTitles`, `storeImportedMangaDex` | No—imports and may look up | Yes | Yes—writes use lock-protected store methods |
| [statistics.go](./ui/statistics.go) | `refresh`, `updateRepairStatus`, `bookmarksForScope` | Yes | No | No |
| [statistics_history.go](../ui/statistics_history.go) | `reloadHistory`, `loadHistory`, `exportHistory` | Yes—queries history and exports CSV | No | No |
| [bookmarkTypes.go](./ui/bookmarkTypes.go) | `ShowBookmarkTypeView`, `showBookmarkTypeView` | Yes | No | No |
| [bookmarkTypes.go](./ui/bookmarkTypes.go) | `editor.apply` | No | Yes | Yes—via `ApplyBookmarkTypeUpdates` |
| [mangaLookup.go](./ui/mangaLookup.go) | `openManualEntry` | No | Yes | Yes—via `UpsertManualMetadata` |
| [exportCovers.go](./ui/exportCovers.go) | `ShowExportCoversDialog` | Yes | No | No |
| [exportCovers.go](./ui/exportCovers.go) | `resolveExportCover` | No—reads and may cache | Yes—conditional | Yes—conditional cache/title writes |
| [bookmarksWindow.go](./ui/bookmarksWindow.go) | `ShowBookmarksWindow` | Yes | No | No |
| [preferencesDialog.go](./ui/preferencesDialog.go) | `applyPreferences`, `applyRootUpdatesToStore` | No—backup then update | Yes | Yes—root updates use a transaction lock |
| [preferencesDialog.go](./ui/preferencesDialog.go) | `backupDatabaseWithoutOverwrite`, `copyDatabaseAndSwitch`, `switchToDatabase` | No | Yes—copies/reopens DB | No directly; reopening may run lock-protected migrations/sync |
| [uiState.go](./ui/uiState.go) | `NewKanshoAppState` | Yes | No | No |
| [uiState.go](./ui/uiState.go) | `saveBookmarksToStore`, `AddManga`, `DeleteManga` | No | Yes | Yes—save uses a transaction lock |
| [statistics_actions.go](./ui/statistics_actions.go) | `runCheck`, `runRepair` | No—reads and writes | Yes | Yes for failure records; cursor updates use only the process mutex |
| [statistics_actions.go](./ui/statistics_actions.go) | `resolveMetadataForBookmark` | No—reads and may save fetched data | Yes—conditional | Yes—conditional |
| [databaseMenu.go](./ui/databaseMenu.go) | `ShowDatabaseBackupDialog` | No | Yes—writes backup DB | No |
| [databaseMenu.go](./ui/databaseMenu.go) | `ShowSyncBookmarksView` | No—reads and syncs | Yes | Yes—sync uses a transaction lock |
| [databaseMenu.go](./ui/databaseMenu.go) | `ShowDatabaseRestoreDialog`, `doRestore` | No—validates/reads and restores | Yes | No |
| [databaseMenu.go](./ui/databaseMenu.go) | `ShowDatabaseCompactDialog` | No | Yes—compacts DB | No |
| [databaseMenu.go](./ui/databaseMenu.go) | `ShowClearTransactionLocksDialog` | No—counts then clears | Yes—deletes lock rows | No—clears existing locks; does not acquire one |
| [viewsMangaList.go](./ui/viewsMangaList.go) | `applyFilter` | Yes | No | No |
| [viewsChapterList.go](./ui/viewsChapterList.go) | `getChapterStatsStore`, `loadChapterStats` | Yes | No | No |
| [viewsChapterList.go](./ui/viewsChapterList.go) | `saveChapterStats`, `syncSelectedChapterStats`, `updateStoredDownloadedCount` | No—reads and saves | Yes | Yes—via `UpsertChapterStats` |
| [viewsChapterList.go](./ui/viewsChapterList.go) | `promptForMangaDexMetadataIfNeeded` | No—reads and may save preference | Yes—conditional | Yes—conditional |
| [bookmarksExport.go](./ui/bookmarksExport.go) | `ShowExportBookmarksDialog` | Yes | No—exports to JSON | No |
| [metadataActions.go](./ui/metadataActions.go) | `metadataRun.runFile` | No—reads/writes failures and cursors | Yes | Yes for failure records; cursor updates use only process mutex |
| [comicinfo.go](./metadata/comicinfo.go) | `getCoverBytes`, `GetCoverBytes` | No—reads and may cache | Yes—conditional | Yes—conditional cache write |
| [comicinfo.go](./metadata/comicinfo.go) | `RepairCBZ`, `VerifyForDirectory`, `ApplyToCBZ` | No—may read/cache cover | Yes—conditional cache write | Yes—conditional |
| [comicinfo.go](./metadata/comicinfo.go) | `GetMangaInfoForBookmark`, `mangaInfoForBookmark` | No—reads and may save fetched info | Yes—conditional | Yes—conditional |
| [manager.go](../downloader/manager.go) | `downloadChapter` | No—reads and may write metadata/cache/cursors/history | Yes | Conditional—cache/failure writes lock; cursor/history writes use process mutex |
| [store_test.go](./mangadex/store_test.go) | `tempStore` and DB-backed `Test*` cases for store, bookmarks, migrations, backup/restore, locks, and concurrent writes | No—suite includes reads and writes | Yes | Yes—tests exercise lock-taking paths |
| [comicinfo_test.go](./metadata/comicinfo_test.go) | `TestManualMetadataOverridesMangaDexBookmarkMetadata` | No | Yes | Yes—uses lock-protected store writes |
| [preferencesDialog_test.go](./ui/preferencesDialog_test.go) | `TestBackupDatabaseWithoutOverwrite` | No | Yes—writes backup DB | No |
