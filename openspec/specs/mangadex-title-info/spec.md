# mangadex-title-info Specification

## Purpose
This flow also supports optional, bookmark-scoped manual metadata. Manual records are the active source when present and never modify MangaDex title records.
Provide MangaDex title information (title, alt titles, description, author, artist, status, demographic, year, tags, cover, URL) for any bookmarked manga through an info (i) button on each manga list row. Title info is fetched from the MangaDex API, stored in a local SQLite database, and displayed in the main window's chapter list pane (in place of the chapter list) with copyable fields, a clickable MangaDex URL, and a language selector. The same SQLite file also stores per-source manga chapter-count snapshots for all supported sites; remote chapter URLs and chapter rows remain separate from these aggregates.

## Requirements

### Requirement: Info Button
The manga list SHALL show an info (i) button to the right of each manga title row.

#### Scenario: Info button on every row
- GIVEN the user views the manga list
- WHEN the info (i) icon on a row is clicked
- THEN Kansho SHALL open the MangaDex title information flow for that manga
- AND the info icon SHALL be rendered without button chrome (mirroring the per-chapter action icons)

### Requirement: Local Title Database
MangaDex title information and generic per-manga chapter-count snapshots SHALL be persisted in a SQLite database stored in the kansho config directory (`~/.config/kansho/kansho.db`).

#### Scenario: Database location and schema
- GIVEN the user invokes the info button
- WHEN the database does not exist yet
- THEN the database SHALL be created on first use with `manga_title`, `manga_title_lookup`, and `manga_chapter_stats` tables
- AND `manga_chapter_stats` SHALL key records by a stable manga source identity and store title, site, URL, total chapters, downloaded chapters, not-downloaded chapters, the last-refresh date, the last-checked chapter number, the last-checked volume number and the update timestamp
- AND the database SHALL also contain separate Linux and Windows bookmark tables
- AND the former `bookmarks` table SHALL remain available for compatibility during migration

#### Scenario: Detail fields stored
- GIVEN a MangaDex title is fetched
- WHEN the dashboard is saved locally
- THEN the stored record SHALL include at least: MangaDex ID, title (all languages), alt titles (all languages), description (all languages), original language, publication demographic, year, content rating, status, tags (all languages), author, artist, cover URL and MangaDex URL
- AND records SHALL be keyed on the unique MangaDex ID so re-fetching updates rather than duplicates

#### Scenario: Manual metadata storage
- GIVEN a bookmark has manually entered metadata
- WHEN the metadata is saved
- THEN the full localized record SHALL be stored in `manga_manual_metadata`, keyed by the bookmark's stable source identity
- AND the MangaDex title tables and records SHALL remain unchanged

### Requirement: Lookup Sequence
The user SHALL be shown local database content when available, and a lookup dialog otherwise.

#### Scenario: Local information exists
- GIVEN a manga title exists in the local Kansho database
- WHEN the info button is clicked for that title
- THEN the information pane SHALL open directly from local database content in the chapter list card
- AND no MangaDex network request SHALL be required to open the pane

#### Scenario: MangaDex ID or URL known on the bookmark
- GIVEN the selected manga bookmark stores a MangaDex ID, or its URL contains a `/title/<id>` segment
- WHEN the info button is clicked and no local record exists
- THEN Kansho SHALL fetch that ID directly from MangaDex
- AND SHALL NOT show the title lookup dialog
- AND this SHALL work for Local titles whose site is `local`

#### Scenario: Local title metadata
- GIVEN a Local title stores a MangaDex ID or MangaDex URL
- WHEN Kansho resolves metadata for its volumes or chapters
- THEN it SHALL use the stored MangaDex ID or URL before falling back to a title lookup
- AND it SHALL NOT require a scraping site
- AND a successful MangaDex fetch SHALL be stored in the local database

#### Scenario: No local information
- GIVEN a bookmarked manga has no local MangaDex information and its URL is not a MangaDex title URL
- WHEN the info button is clicked
- THEN a MangaDex title lookup dialog SHALL appear
- AND the dialog SHALL be pre-filled with the bookmarked manga title as the search query

### Requirement: Persistence
Every completed lookup outcome SHALL be written to the local database so the title can be served locally from then on.

#### Scenario: Manual URL lookup is saved
- GIVEN the user enters a MangaDex URL or title ID and the lookup succeeds
- WHEN the title information is shown
- THEN the fetched title SHALL be stored in the database
- AND the bookmarked manga title SHALL be mapped to the fetched MangaDex title ID
- AND the current OS bookmark row SHALL store that confirmed MangaDex ID for cross-platform sync

#### Scenario: Search result selection is saved
- GIVEN the user selects a title from the search results
- WHEN the title information is shown
- THEN the fetched title SHALL be stored in the database
- AND the bookmarked manga title SHALL be mapped to the selected MangaDex title ID
- AND the current OS bookmark row SHALL store that confirmed MangaDex ID for cross-platform sync

#### Scenario: MangaDex title has no English title
- GIVEN a MangaDex title has no English title
- WHEN Kansho stores or refreshes metadata for a bookmark
- THEN the bookmark's current title SHALL be used as the ComicInfo series title
- AND the information pane and metadata updates SHALL remain available

#### Scenario: Local lookup afterwards
- GIVEN a bookmarked title has already been resolved to a MangaDex title once
- WHEN the info button is clicked again for the same bookmark
- THEN Kansho SHALL serve the information from the local database (via the stored title mapping)
- AND SHALL NOT show the lookup dialog again
- AND SHALL NOT require a MangaDex network request to open the window

### Requirement: Title Lookup Dialog
The lookup dialog SHALL let the user pick the correct MangaDex title for a bookmark.

#### Scenario: Search results
- GIVEN the user searches MangaDex titles
- WHEN results are returned
- THEN the first page SHALL show up to 50 matching titles
- AND each result row SHALL display the English title (with the Japanese title in parentheses when available)

#### Scenario: Infinite scroll pagination
- GIVEN a search returns more than one page of results
- WHEN the user scrolls near the bottom of the result list
- THEN the next page SHALL be loaded in the background and appended
- AND a status label SHALL report how many matching titles have been shown

#### Scenario: Selecting a result
- GIVEN the user taps a search result row
- WHEN the row is clicked
- THEN the corresponding MangaDex title SHALL be fetched, stored locally, and shown in the information pane

#### Scenario: Manual URL / title ID field
- GIVEN the user enters a MangaDex URL (`https://mangadex.org/title/<id>`) or a bare title ID in the manual field
- WHEN the fetch action is triggered
- THEN Kansho SHALL fetch that title directly, ignoring the search results
- AND a manual entry SHALL take precedence over any tapped search result until it is cleared

#### Scenario: Manual entry
- GIVEN the MangaDex title lookup dialog is open
- WHEN the user selects `Manual Entry`
- THEN the dialog SHALL show editable fields for every title metadata field except the MangaDex-only ID
- AND localized title, alternative title, description and tag values SHALL be editable by language
- AND every field SHALL be optional
- AND `Cancel` SHALL return to the MangaDex search dialog without saving
- WHEN the user selects `Save`
- THEN the manual metadata SHALL be stored for that bookmark and shown in the information pane
- AND no MangaDex title record or mapping SHALL be changed

#### Scenario: Manual metadata update
- GIVEN the information pane is open
- WHEN the user selects `Manual Update`
- THEN an existing manual record SHALL be loaded for editing, or a MangaDex-backed title SHALL start with empty fields
- AND saving SHALL make manual metadata the active source for that bookmark
- AND the MangaDex metadata cache SHALL remain unchanged
- WHEN the user selects a MangaDex result for that bookmark
- THEN its manual metadata SHALL be removed and the MangaDex result SHALL become the active source

#### Scenario: Manual metadata for chapter downloads
- GIVEN a bookmark has manual metadata
- WHEN a chapter is downloaded or repaired
- THEN Kansho SHALL use only the manual metadata for its ComicInfo data

### Requirement: Information Pane
The information pane SHALL display every stored detail for a MangaDex title inside the main window's chapter list card.

#### Scenario: Pane display
- GIVEN the information pane replaces the chapter list in the chapter list card
- THEN it SHALL show the title, MangaDex ID, original language, status, demographic, year, authors, artists, content rating, tags, alt titles, description, and the MangaDex URL
- AND the chapter list header/footer SHALL be replaced by an info header with a "Back to Chapter List" button so the user can return to the chapters

#### Scenario: Back to chapter list
- GIVEN the information pane is open
- WHEN the user clicks the "Back to Chapter List" button
- THEN the chapter list SHALL be shown again with the previous manga selection and its chapters restored

#### Scenario: Selecting a manga leaves the pane
- GIVEN the information pane is open
- WHEN the user selects a different manga in the manga list
- THEN the pane SHALL close and the chapter list for the newly selected manga SHALL be shown

#### Scenario: Copyable fields
- GIVEN the information pane is open
- WHEN the user interacts with any field
- THEN every field SHALL be highlightable and copyable (drag-select, Ctrl+C, right-click Copy)

#### Scenario: Clickable MangaDex link
- GIVEN the information pane is open
- WHEN the user clicks the MangaDex URL itself
- THEN the MangaDex title page SHALL open in the default browser
- AND a Copy button SHALL copy the full raw URL to the clipboard

#### Scenario: Refresh button
- GIVEN the information pane is open
- WHEN the user clicks the Refresh button
- THEN Kansho SHALL re-query MangaDex for the title ID
- AND SHALL show a notice that the title is being refreshed
- AND SHALL store the fresh record in the database
- AND SHALL redraw the pane with the refreshed title data
- AND the current language selection SHALL be preserved

#### Scenario: Refresh with no MangaDex result
- GIVEN the user clicks the Refresh button
- WHEN the MangaDex query fails or returns nothing
- THEN Kansho SHALL prompt the user to enter a MangaDex URL or title ID
- WHEN the user enters a valid URL or title ID
- THEN Kansho SHALL fetch that title
- AND SHALL store it in the database (updating the title mapping)
- AND SHALL redraw the pane with the fetched title data
- WHEN the entered value is not a valid MangaDex URL or the fetch fails
- THEN Kansho SHALL show the error inside the prompt and keep it open

### Requirement: Metadata Check and Repair
The information pane SHALL provide `Check` and `Repair` actions for the selected title's local CBZ files. Both actions SHALL run through the single metadata queue and SHALL operate one archive at a time. The former `Generate` action SHALL NOT be shown.

#### Scenario: Quick Check
- GIVEN the information pane is open for a title with local CBZ files
- WHEN the user clicks `Check`
- THEN Kansho SHALL list the CBZ files by parsed chapter number, then volume-only files by parsed volume number
- AND SHALL queue only chapters above the stored last-checked chapter, only volume-only archives above the stored last-checked volume, plus any file without a parsed number
- AND SHALL recognise volume names containing `Vol`, `Volume`, `V`, or `v` case-insensitively
- AND SHALL treat a file with both a chapter and volume number as a chapter file
- AND for each file SHALL only confirm that `ComicInfo.xml` exists and is non-empty
- AND SHALL NOT parse, rewrite or compare the metadata contents
- AND a file that fails Check SHALL be reported and left unchanged

#### Scenario: Result summary names each type
- GIVEN a Check or Repair run included chapters and volume-only archives
- WHEN the run finishes
- THEN the result summary SHALL report chapter and volume counts separately
- AND SHALL identify whether each failure was a chapter or a volume
- AND each metadata queue row SHALL label the job as a chapter, a volume, or a file

#### Scenario: Check cursor persistence
- GIVEN a chapter-count refresh updates `manga_chapter_stats`
- WHEN the row is upserted
- THEN the stored last-checked chapter and volume SHALL be preserved

#### Scenario: Cursor advancement
- GIVEN a Check run processes chapters in ascending order
- WHEN a chapter passes and no earlier chapter in the run has failed
- THEN `manga_chapter_stats.last_checked_chapter` SHALL advance to that chapter number, never moving backwards
- AND when a volume-only archive passes, `manga_chapter_stats.last_checked_volume` SHALL advance to that volume number, never moving backwards
- AND a volume number SHALL NOT advance or be covered by the chapter cursor
- AND if the title has no chapter stats row yet, one SHALL be created with zero counts and no refresh date so the cursors can persist
- AND a cursor-only row SHALL NOT be treated as a chapter-count snapshot in the status bar
- WHEN a chapter or volume fails
- THEN its cursor SHALL NOT advance past that failure for the rest of the run

#### Scenario: Repair
- GIVEN the information pane is open for a title with local CBZ files
- WHEN the user clicks `Repair`
- THEN Kansho SHALL queue every local CBZ file
- AND SHALL compare the existing metadata against every field Repair would write, including the per-file chapter, volume and title fields
- AND SHALL rewrite only files whose metadata is missing, corrupt, or differs in any compared field
- AND a file whose metadata matches in every field SHALL be left untouched, avoiding an unnecessary recompress
- AND after a successful Repair the cursor SHALL advance through the highest repaired or already-correct chapter, and the volume cursor through the highest repaired or already-correct volume

#### Scenario: Fully checked tick
- GIVEN a title has at least one local CBZ file and stored check cursors
- WHEN every local chapter has a parsed chapter number at or below the chapter cursor and every volume-only archive has a parsed volume number at or below the volume cursor
- THEN the MangaDex information pane title SHALL show a green tick
- AND the tick SHALL NOT appear in the manga list

#### Scenario: No local files
- GIVEN the information pane is open for a title with no local CBZ files
- WHEN the user clicks `Check` or `Repair`
- THEN Kansho SHALL report that no CBZ files were found
- AND SHALL NOT advance the cursor

### Requirement: Language Selection
The information pane SHALL default to English and let the user choose from any language the MangaDex title is actually published in.

#### Scenario: English by default
- GIVEN the information pane opens
- THEN English SHALL be the initially displayed language when English data is available

#### Scenario: Language dropdown
- GIVEN the information pane is open
- WHEN the user opens the language dropdown
- THEN the options SHALL be derived from the languages MangaDex publishes for the title (the union of title / alt-title / description / tag languages)

#### Scenario: Language switch
- GIVEN the user picks a different language from the dropdown
- THEN Kansho SHALL inform the user that the requested language is being queried
- AND SHALL re-query MangaDex for the title
- AND SHALL redraw the pane fields in that language
- AND SHALL persist the fetched record to the local database

### Requirement: Database Menu
The application menu bar SHALL include a "Database" menu next to Bookmarks with Backup, Restore, and Compact options for the local database containing MangaDex title information and manga chapter-count snapshots.

#### Scenario: Backup database
- GIVEN the user selects Database → Backup
- WHEN a destination file is chosen
- THEN a consistent VACUUM snapshot of the database SHALL be written to the chosen path

#### Scenario: Restore database
- GIVEN the user selects Database → Restore and picks a backup file
- WHEN the file passes schema validation and an integrity check
- THEN the current database SHALL be replaced by the chosen file
- AND the previous database SHALL be preserved as `kansho.pre-restore.db` before the swap
- WHEN the file does not validate (missing schema or failed integrity check)
- THEN the restore SHALL be rejected

#### Scenario: Compact database
- GIVEN the user selects Database → Compact
- WHEN compression executes
- THEN the database SHALL be optimised (`PRAGMA optimize`) and shrunk (`VACUUM`)
- AND an integrity check SHALL be run afterwards