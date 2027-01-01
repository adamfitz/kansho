# user-interface Specification

## Purpose
Provide a graphical desktop interface for managing manga bookmarks, initiating downloads, and monitoring progress.

## Requirements

### Requirement: Main Layout
The system SHALL display a two-column layout with a gradient background.

#### Scenario: Main layout structure
- GIVEN the application is running
- WHEN the main window is displayed
- THEN a purple gradient background (45 degrees, RGB 115/103/240 to 136/84/208) SHALL fill the window
- AND a header SHALL appear at the top with the application title
- AND a left column SHALL contain the manga list (top 50%) and edit/add manga form (bottom 50%)
- AND a right column SHALL contain the chapter list (100% height)
- AND a footer SHALL appear at the bottom with attribution text

### Requirement: Application State
The system SHALL use a centralized state object to coordinate UI components.

#### Scenario: Centralized state
- GIVEN the application initializes
- WHEN `NewKanshoAppState` is created
- THEN it SHALL load bookmarks from the local SQLite database
- AND initialize with no manga selected (SelectedMangaID = -1)
- AND provide observer-style callbacks for manga selection, addition, and deletion

#### Scenario: Select manga triggers callbacks
- GIVEN a user clicks on a manga in the list
- WHEN `SelectManga(id)` is called
- THEN the selected manga ID SHALL be updated
- AND all registered OnMangaSelected callbacks SHALL be invoked

#### Scenario: Delete manga
- GIVEN a manga is selected in the list
- WHEN the user clicks "Delete Manga"
- THEN the manga SHALL be removed from the in-memory bookmarks
- AND the updated bookmarks SHALL be persisted to the database immediately
- AND if the deleted manga was selected, the selection SHALL be cleared
- AND all registered OnMangaDeleted callbacks SHALL be invoked

### Requirement: Manga List View
The system SHALL display all bookmarked manga in a scrollable list.

#### Scenario: Display manga list
- GIVEN the user has bookmarked manga titles
- WHEN the manga list view is rendered
- THEN each manga SHALL display its title and site name
- AND clicking a manga SHALL select it and trigger the chapter list update
- AND "Edit Manga" and "Delete Manga" buttons SHALL be available per entry

### Requirement: Add/Edit Manga Form
The system SHALL provide a form for adding new manga or editing existing ones.

#### Scenario: Dynamic form fields
- GIVEN the user selects a site from the dropdown
- WHEN the site selection changes
- THEN the form SHALL dynamically show or hide fields based on the selected site's RequiredFields config
- AND validation SHALL check that all required fields for the selected site are filled

#### Scenario: Add manga to bookmarks
- GIVEN all required fields are filled for the selected site
- WHEN the user clicks "Add Manga"
- THEN the manga SHALL be added to the bookmarks data
- AND persisted to the database immediately
- AND the manga list view SHALL refresh to show the new entry

#### Scenario: Add or edit a Local title
- GIVEN the user selects "Local" or leaves the site empty
- WHEN the user provides a title, bookmark type, and location
- THEN the bookmark SHALL be saved with site `local`
- AND the URL SHALL be optional, and MAY be a MangaDex title URL
- AND the same bookmark SHALL load with "Local" selected when edited
- AND the title SHALL remain editable and saveable without a site
- AND chapter refresh SHALL report that Local titles are read from disk and are not scraped
- AND website opening SHALL report that the Local title has no website URL when its URL is empty
- AND the MangaDex info (i) button SHALL remain available to fetch and update metadata

### Requirement: Chapter List View
The system SHALL display the chapters of the currently selected manga with per-chapter download state and controls.

#### Scenario: Show local chapters for selected manga
- GIVEN a manga is selected in the manga list
- WHEN the chapter list view receives a selection callback
- THEN it SHALL list all locally downloaded CBZ files for that manga
- AND it SHALL list any remote chapters previously fetched for that manga via the "Refresh" button
- AND it SHALL NOT contact the target site
- AND remote chapters SHALL NOT be loaded automatically

#### Scenario: Remote chapters persist across manga switches
- GIVEN the user has clicked "Refresh" for a manga at least once while the application is open
- WHEN the user selects a different manga and then selects the original manga again
- THEN the remote chapters for the original manga SHALL still be listed
- AND remote chapters for a manga that was never refreshed SHALL NOT be listed

#### Scenario: Manually refresh remote chapters
- GIVEN a manga is selected and its local chapters are listed
- WHEN the user clicks the "Refresh" button at the bottom of the chapter pane
- THEN the system SHALL query the target site for the manga's available chapters
- AND SHALL merge new (not yet downloaded) chapters into the list
- AND SHALL cache the fetched chapters for that manga so they persist for the lifetime of the application
- AND SHALL save the displayed total, downloaded, and not-downloaded chapter counts for that manga in the local SQLite database
- AND SHALL store the refresh date as `last_refresh` alongside the chapter-count snapshot so the UI can show when the data was last updated
- AND SHALL calculate and store `last_refresh` only after chapter retrieval and chapter-list update complete
- AND new chapters SHALL NOT be downloaded automatically
- AND the "Refresh" button SHALL be disabled while the fetch is in progress

#### Scenario: Chapter counts reload from the database
- GIVEN a manga has a complete chapter-count snapshot in the local SQLite database
- WHEN the user selects that manga, including after switching away and back or restarting Kansho
- THEN the main status bar SHALL load and display that snapshot
- AND it SHALL display downloaded chapters out of the total chapters plus the not-downloaded chapter count
- AND the displayed values SHALL come from the database rather than from only the currently loaded chapter rows

#### Scenario: Main status bar shows saved refresh date
- GIVEN a manga has a chapter-count snapshot with a non-empty `last_refresh` value stored in SQLite
- WHEN the main status bar renders that manga
- THEN it SHALL append the saved refresh date to the counts line as `Last Refresh: YYYY-MM-DD`
- AND it SHALL use that stored value rather than falling back to the current time when the last refresh is not fresh

#### Scenario: Missing refresh date stays empty
- GIVEN a manga has a chapter-count snapshot with an empty `last_refresh` value stored in SQLite
- WHEN the user selects that manga
- THEN the status bar SHALL not calculate or display a refresh date
- AND selecting the manga SHALL not update the database

#### Scenario: Metadata queue readout
- GIVEN the main window is open
- WHEN the metadata queue changes state
- THEN the status bar SHALL show `⟳ Metadata Refresh: idle` when it has no work
- AND `Metadata Refresh: N running · M queued` with an animated spinner while Check or Repair work is in flight
- AND the metadata readout SHALL be clickable while busy to open a dialog listing the action, title and chapter of each job
- AND the dialog SHALL close automatically when the queue becomes idle
- AND the metadata readout SHALL keep a visible gap from the chapter refresh readout
- AND the readout group SHALL keep a visible inset from the right edge of the status bar when both queues are idle

#### Scenario: Metadata tick in the info pane
- GIVEN every local chapter for a title has passed a metadata Check
- WHEN the MangaDex information pane is open
- THEN a green tick SHALL appear next to the pane title

#### Scenario: Chapter counts are hidden until first refresh
- GIVEN a manga has no complete chapter-count snapshot in the local SQLite database
- WHEN the manga is selected
- THEN the main status bar SHALL show the manga's site
- AND it SHALL NOT display downloaded, total, or not-downloaded chapter numbers
- AND local or remotely cached chapter rows alone SHALL NOT create a displayed snapshot

#### Scenario: Failed refresh preserves saved counts
- GIVEN a manga already has chapter counts in the local SQLite database
- WHEN a later chapter-list refresh fails
- THEN the previously saved total, downloaded, and not-downloaded counts SHALL remain unchanged

#### Scenario: Local chapter changes update known counts
- GIVEN a manga already has a complete chapter-count snapshot in the local SQLite database
- WHEN a chapter finishes downloading or a downloaded chapter is deleted
- THEN the downloaded and not-downloaded counts SHALL be recalculated from the local CBZ files and saved in the database
- AND the total SHALL remain the known total unless a successful chapter-list refresh supplies a new snapshot

#### Scenario: Chapter list layout
- GIVEN the chapter list is rendered
- WHEN the user views a chapter row
- THEN each row SHALL be split into three panes:
  - left: chapter name
  - middle: a per-chapter progress bar
  - right: a green tick, a download arrow button, and a red circle-with-slash button, right-aligned
- AND a green tick SHALL be shown for chapters already downloaded on disk
- AND the green tick SHALL have no button chrome and no hover highlight
- AND a download arrow button SHALL be shown for chapters that are not downloaded and idle
- AND a "Download All Missing" button and a "Refresh" button SHALL appear at the bottom-right of the chapter pane for the currently selected manga only

#### Scenario: Load feedback
- GIVEN a manga is selected or the user clicks "Refresh"
- WHEN the chapter list is loading chapters from disk or the site
- THEN a bash-style loading spinner SHALL be displayed at the bottom-left of the chapter pane
- AND the spinner SHALL cycle the same "|/-\" frames and tick rate as the main window status bar's refresh pool spinner
- AND the spinner SHALL be cleared once loading completes

#### Scenario: Start a single chapter download
- GIVEN a chapter is not downloaded, idle, and has a download URL
- WHEN the user clicks the download arrow button on its row
- THEN the chapter SHALL be added to the download queue as a single-chapter task
- AND its row SHALL switch to a queued/downloading state with live progress in the middle pane
- AND NO "added to download queue" dialog SHALL be shown

#### Scenario: Cancel a chapter download
- GIVEN a chapter is queued or currently downloading
- WHEN the user clicks the red circle-with-slash button on its row
- THEN the corresponding queue task SHALL be cancelled
- AND the row SHALL return to its previous (not downloaded) state

#### Scenario: Delete a downloaded chapter
- GIVEN a chapter is downloaded on disk
- WHEN the user clicks the red circle-with-slash button on its row
- THEN an OK/Cancel confirmation dialog SHALL be shown
- AND the local CBZ file SHALL be deleted only if the user confirms
- AND the chapter list SHALL reload from disk after deletion

#### Scenario: Download all missing chapters
- GIVEN a manga is selected
- WHEN the user clicks "Download All Missing"
- THEN a single-chapter queue task SHALL be created for every chapter that is not downloaded and not already queued
- AND NO "added to download queue" dialog SHALL be shown

#### Scenario: Cloudflare challenge in chapter list
- GIVEN the remote chapter list refresh encounters a CF challenge
- WHEN the challenge is detected
- THEN the refresh SHALL stop
- AND a CF dialog SHALL be shown so the user can solve the challenge and import cf data
- AND on success the chapter list SHALL be reloaded

### Requirement: Download Queue Button
The system SHALL display an overall download progress summary instead of a dedicated queue screen.

#### Scenario: Download queue summary button
- GIVEN there are active or queued chapter downloads
- WHEN the header is rendered
- THEN a "Download Queue" button SHALL be shown in the header
- AND its text SHALL summarize overall progress as: number of manga titles, completed/total chapters, and overall percentage
- AND when there are no tasks it SHALL read "Download Queue"
- AND its height SHALL match standard application buttons

#### Scenario: Download queue summary pop-up
- GIVEN the user clicks the download queue button
- WHEN the queue is not empty
- THEN a modal pop-up window (not a dialog) SHALL open
- AND it SHALL fill the size of the main Kansho window
- AND it SHALL block interaction with the application windows beneath it, so it must be closed with the "Close Queue" button to return to them
- AND it SHALL group the tasks by manga title, each group showing a per-manga "Cancel Queue" button
- AND it SHALL show the overall manga and chapter counts remaining in the queue
- AND it SHALL list each manga title, the chapter currently being processed for it, and its status
- AND each task row SHALL show its chapter name on a single line, truncating with an ellipsis if it does not fit
- AND when a chapter is actively downloading, a prominent "Currently Downloading" section SHALL be shown at the top of the pop-up
- AND that section SHALL be split in two halves: the left half SHALL show the chapter currently being downloaded, and the right half SHALL show a live progress bar for that chapter next to a "Stop" button
- AND clicking "Stop" SHALL cancel the active download while leaving the task in the queue so it can be started again
- AND the remaining queue tasks SHALL be listed below the "Currently Downloading" section
- AND the list SHALL be constrained to the pop-up size and SHALL show a scrollbar when the queue is too long to fit
- AND a global "Cancel All" button SHALL be shown in the pop-up header that cancels every queued/downloading task
- AND the "Clear Retries", "Cancel All", and "Close Queue" buttons SHALL match standard application button height
- AND a "Clear Retries" button SHALL be shown in the pop-up header that removes failed, cancelled, and CF-blocked tasks without affecting active or queued tasks
- AND clicking "Clear Retries" SHALL prompt the user with an OK/Cancel confirmation dialog before tasks are removed
- AND the pop-up SHALL stay live, updating as the queue changes
- AND it SHALL close automatically when the queue becomes empty
- AND a live status bar SHALL be pinned to the bottom of the pop-up
- AND the status bar SHALL show a badge with the name of the site being downloaded from plus a state glyph (downloading, stalled, backoff, packaging)
- AND the status bar SHALL show the manga title (truncated to a fixed length with an ellipsis for long titles) followed by the current download's status message
- AND the status bar SHALL show an idle state ("⏸ Idle") when nothing is downloading

#### Scenario: Remove finished chapters from the queue
- GIVEN a chapter task finishes downloading successfully
- WHEN the download completes
- THEN the task SHALL be removed from the queue immediately
- AND the manga title SHALL be removed from the queue once all of its queued chapters have finished successfully

#### Scenario: Start or retry unfinished chapters
- GIVEN a chapter task did not finish downloading (failed, cancelled, waiting on a CF challenge, or skipped because no CF data was provided)
- WHEN the task remains in the queue
- THEN the task SHALL stay in the queue
- AND a "Start" button SHALL be shown next to a chapter the user stopped or cancelled
- AND a "Retry" button SHALL be shown next to a chapter that failed, is waiting on a CF challenge, or was skipped for want of CF data
- AND clicking "Start" or "Retry" SHALL re-queue the chapter for download

#### Scenario: Cloudflare challenge during download
- GIVEN a chapter download is blocked by a Cloudflare challenge
- WHEN the challenge is detected
- THEN the queue SHALL pause so no other queued chapter starts
- AND a single browser window SHALL be opened for solving the challenge
- AND a CF dialog SHALL be shown so the user can solve the challenge and import cf data
- AND if no data is imported within the wait timeout, chapters that do not need Cloudflare SHALL continue downloading while CF-protected chapters stay blocked (shown with a lock icon and a "Retry" button)
- AND when the user imports cf data, every blocked chapter whose data is now available SHALL resume downloading automatically

#### Scenario: Cancel all downloads for a manga
- GIVEN the download queue pop-up is open
- WHEN the user clicks a manga group's "Cancel Queue" button
- THEN every queued or CF-skipped task for that manga title SHALL be cancelled and remain in the queue with a "Start" button
- AND the task currently downloading for that manga title SHALL continue running (it SHALL NOT be cancelled)
- AND tasks for other manga SHALL be left untouched

#### Scenario: Empty download queue
- GIVEN the queue is empty
- WHEN the user clicks the download queue button
- THEN an informational dialog SHALL be shown stating that there are no downloads in queue

### Requirement: Preferences
The system SHALL provide a Preferences dialog for the database directory and optional platform-specific bookmark roots.

#### Scenario: Open preferences
- GIVEN the application menu is visible
- WHEN the user selects File → Preferences
- THEN a dialog SHALL show the current database directory
- AND a directory picker SHALL let the user choose a different directory
- AND the dialog SHALL show the path of `kansho.conf`
- AND the dialog SHALL allow optional Linux and Windows roots for manga and webtoons
- AND each root SHALL have an option to apply it to matching OS/type bookmark rows
- AND an Apply Selected Roots button SHALL immediately rebase checked rows and reload the library
- AND applying roots SHALL create a database backup in `<database-dir>/backup/` first

#### Scenario: Sync platform bookmarks
- GIVEN the database menu is visible
- WHEN the user selects "Sync Linux/Windows Bookmarks"
- THEN Kansho SHALL replace the main content with a bookmark comparison view
- AND a Back to Library control SHALL restore the previous main content
- AND the right side SHALL show Windows and Linux bookmark details in separate columns
- WHEN the user selects Sync Title Data in that window
- THEN Kansho SHALL synchronize title metadata in both OS tables while preserving each platform's location
- AND SHALL match titles by MangaDex ID, source URL, or site/title
- AND SHALL report inserted and updated rows for each platform

#### Scenario: Change the database directory
- GIVEN the user chooses a directory that does not contain a database
- WHEN the user saves the preferences
- THEN Kansho SHALL copy the current database to the new directory when one exists
- AND Kansho SHALL leave the database in the previous directory
- AND Kansho SHALL save the new directory to `kansho.conf`
- AND Kansho SHALL reopen the database at the new location
- AND Kansho SHALL reload the main interface

#### Scenario: Target directory already contains a database
- GIVEN the selected directory already contains a `kansho.db`
- WHEN the user saves the preferences
- THEN Kansho SHALL open the existing target database as-is
- AND Kansho SHALL NOT merge, overwrite, or delete either database
- AND Kansho SHALL save the target directory to `kansho.conf`
- AND Kansho SHALL leave the previous database untouched

#### Scenario: Cancel preferences
- GIVEN the user clicks Cancel
- THEN no files SHALL be copied or deleted
- AND the database location SHALL remain unchanged

### Requirement: Database Maintenance Menu
The system SHALL provide database maintenance actions in the Database menu.

#### Scenario: Clear transaction locks
- GIVEN the user selects Database → Clear Transaction Locks
- WHEN the confirmation dialog opens
- THEN it SHALL warn that clearing a lock that is in use can allow two writers
- AND it SHALL show how many stored transaction locks exist
- AND the locks SHALL be cleared only if the user confirms

### Requirement: Keyboard Shortcuts and Menus
The system SHALL provide menus and keyboard shortcuts for common operations.

#### Scenario: Menu items
- GIVEN the application menu is visible
- WHEN the user opens the File menu
- THEN "Preferences" SHALL open the preferences dialog
- AND "Logs" SHALL open the log display window
- WHEN the user opens the Bookmarks menu
- THEN "Bookmarks" SHALL open the bookmarks window
- AND "Export Bookmarks" SHALL open a save dialog
- AND "Import Bookmarks" SHALL open a file picker
- WHEN the user opens the Database menu
- THEN "Backup", "Restore", and "Compact" SHALL act on the local database
- AND "Clear Transaction Locks" SHALL open the lock-clearing confirmation dialog
- WHEN the user opens the Help menu
- THEN "About" SHALL show an about dialog with version information

#### Scenario: Config window
- GIVEN the user presses Ctrl+Shift+C
- WHEN the config window opens
- THEN it SHALL display application configuration including version, git commit, build time, and rlv (rlv companion tool) version

### Requirement: Concurrency Discipline
The UI SHALL read download state only through queue snapshots and SHALL mutate widgets only on the Fyne UI thread.

#### Scenario: Queue callbacks read snapshots
- GIVEN a download worker updates a task
- WHEN an onTaskAdded or onTaskUpdated callback runs
- THEN the callback SHALL use the `DownloadTask` snapshot it receives
- AND it SHALL NOT retain that pointer as live queue state
- AND it SHALL defer widget changes with `fyne.Do`

#### Scenario: Background metadata prompt in tests
- GIVEN a UI test constructs a chapter list view
- WHEN the test does not exercise the MangaDex metadata prompt
- THEN the test fixture SHALL disable the background metadata prompt
- AND the test SHALL NOT leave a prompt goroutine running after the test app closes

### Requirement: Statistics View
The system SHALL show statistics without changing the main application window size.

#### Scenario: Preserve statistics window geometry
- GIVEN the user opens Statistics
- WHEN the statistics view replaces the library
- THEN the application SHALL remain at its original size
- AND the Statistics panel and the combined right-hand column SHALL each use half the window width
- AND Download History and Metadata Activity Logs SHALL split the right-hand column evenly
- AND these panel sizes SHALL not be user-adjustable
- AND "Back to Library" and "Refresh" SHALL use the standard application button height
- AND the page header SHALL show "Kansho", "Statistics", and repair information on three centered lines, in that order
- AND the Statistics panel's header line SHALL show "Statistics" on the left and Scope with its selector on the right
- AND "Refresh" SHALL be centered at the bottom of the Statistics panel
- AND only labels in the Statistics panel's title column SHALL truncate with an ellipsis; repair information and right-aligned values SHALL remain untruncated
- AND "Check metadata", "Full check", and "Repair all Failed" SHALL be stacked vertically on the left side of the page header
- AND "Stop", "Export List", and "Back to Library" SHALL be stacked vertically on the right side of the page header, in that order

### Requirement: Download History
The system SHALL persist chapter download history by title without storing chapter paths.

#### Scenario: Filter download history
- GIVEN the statistics view contains downloaded chapters
- WHEN the user selects a time range or title
- THEN the history SHALL filter by the last 1 day, 7 days, 30 days, or all time
- AND the title filter SHALL show chapters for the selected title
- AND each result SHALL show its title, chapter number, and download time

#### Scenario: Export download history
- GIVEN a history filter is selected
- WHEN the user exports download history
- THEN Kansho SHALL save the matching title, chapter number, and download time as CSV
