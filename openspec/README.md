# OpenSpec — kansho Specification Index

This directory contains Gherkin-style specifications for the kansho manga download manager. Each spec describes the behavior of a major component.

## Specs

| Spec | File | Covers |
|------|------|--------|
| [Overview](specs/kansho-overview/spec.md) | `specs/kansho-overview/spec.md` | Application entrypoint, window, menus, keyboard shortcuts |
| [Site Plugin System](specs/site-plugin-system/spec.md) | `specs/site-plugin-system/spec.md` | Plugin interface, extraction methods (JS/selector/custom/api), Go-driven pagination (NextPageJS), scroll-to-load images, custom extraction timeouts, site registry, config, filename normalization, CF bypass support, API client User-Agent, filtering of non-chapter assets from image lists, full server-rendered chapter list on manga pages (arenascan), chapter images inside a noscript fallback (arenascan) |
| [Download Manager](specs/download-manager/spec.md) | `specs/download-manager/spec.md` | Download lifecycle, chapter/image fetch orchestration, CBZ creation, auto metadata check after download, per-site retry policy (RetryPolicySite / SiteRetryPolicy) covering chapter, image, and fetch-level retries, decaying backoff that steps down on success instead of resetting (skip CF challenges), Referer-protected image downloads (comix), context cancellation including in-flight image requests |
| [Download Queue](specs/download-queue/spec.md) | `specs/download-queue/spec.md` | FIFO queue singleton, single-chapter tasks, task states (incl. waiting_cf / skipped_cf), cancellation (single + all + per-manga queued-only), CF challenge handling (queue pause, single browser window, wait-for-data timeout, skip CF tasks, auto-resume via ResumeCfTasks), retry (failed/cancelled/CF-blocked/skipped), UI callbacks, thread-safe task snapshots |
| [HTTP Client](specs/http-client/spec.md) | `specs/http-client/spec.md` | Unified HTTP client, CF bypass headers, timeout-based retry, decompression (gzip/brotli/deflate), CF challenge detection, debug HTML saving |
| [Request Executor](specs/request-executor/spec.md) | `specs/request-executor/spec.md` | HTTP-first with browser fallback strategy, CF challenge handling, domain resolution |
| [Browser Automation](specs/browser-automation/spec.md) | `specs/browser-automation/spec.md` | Chromedp session management, JS evaluation, Go-driven pagination and scroll-to-load, extraction timeouts, CF cookie injection, CF challenge detection, batched HTML fetching |
| [User Interface](specs/user-interface/spec.md) | `specs/user-interface/spec.md` | Fyne layout (2-column, gradient), centralized state with observer callbacks, 3-pane chapter list with per-chapter progress and green-tick/download-arrow/red-X controls, local-only chapter loading with manual remote refresh, SQLite-backed total/downloaded/not-downloaded chapter counts plus saved `last_refresh` dates shown in the main status bar, adjacent metadata queue readout and dialog, download queue summary pop-up with "Currently Downloading" split view (chapter + live progress + Stop) and per-task Start/Retry + per-manga Cancel Queue, CF dialog + auto-resume of blocked downloads after data import, menus, keyboard shortcuts, views |
| [Manga Bookmarks](specs/manga-bookmarks/spec.md) | `specs/manga-bookmarks/spec.md` | Bookmark CRUD in separate Linux/Windows SQLite tables, Manga/Webtoon roots, local backups, MangaDex-ID sync, config directory, import/export, CSV/YAML bulk title import format, log file setup |
| [Image Processing](specs/image-processing/spec.md) | `specs/image-processing/spec.md` | Image download, WebP/PNG/GIF→JPEG conversion, CBZ archive creation, 1500ms rate limiting, context-aware sleep, shared keep-alive clients, Referer-based image download |
| [MangaDex](specs/mangadex/spec.md) | `specs/mangadex/spec.md` | MangaDex API integration, non-spoofed User-Agent policy, chapter/image endpoints, URL parsing, chapter filtering |
| [MangaDex Title Info](specs/mangadex-title-info/spec.md) | `specs/mangadex-title-info/spec.md` | Per-manga info (i) button, MangaDex title lookup dialog (50-result pages + infinite scroll + manual URL/ID), info pane in the chapter list card with copyable fields and clickable link, language dropdown with English default, metadata Check/Repair with persisted last-checked cursor and green tick, local SQLite database shared with bookmarks and per-manga chapter-count snapshots, Database menu (Backup/Restore/Compact/Sync) |
| [Metadata Queue](specs/metadata-queue/spec.md) | `specs/metadata-queue/spec.md` | Single-worker serialized Check/Repair queue, dedupe, status bar readout, live metadata dialog, logging |
| [Validation](specs/validation/spec.md) | `specs/validation/spec.md` | Add-manga input validation against site required fields |

## Site Plugin Documentation

Each implemented site plugin has a dedicated document describing exactly how it works end-to-end — extraction method (custom HTML / browser JavaScript / API), what it scrapes, how and why, the full flow from initial chapter-list scrape to per-chapter download, and its retry/backoff policy.

The full list lives in the [Site Plugin Index](specs/sites/README.md). Individual docs:

| Site | Doc |
|------|-----|
| arenascan | [specs/sites/arenascan.md](specs/sites/arenascan.md) |
| asurascans | [specs/sites/asurascans.md](specs/sites/asurascans.md) |
| comix | [specs/sites/comix.md](specs/sites/comix.md) |
| cubari | [specs/sites/cubari.md](specs/sites/cubari.md) |
| flamecomics | [specs/sites/flamecomics.md](specs/sites/flamecomics.md) |
| kingofshojo | [specs/sites/kingofshojo.md](specs/sites/kingofshojo.md) |
| kunmanga | [specs/sites/kunmanga.md](specs/sites/kunmanga.md) |
| mangadex | [specs/sites/mangadex.md](specs/sites/mangadex.md) |
| manhwaread | [specs/sites/manhwaread.md](specs/sites/manhwaread.md) |
| mangaread | [specs/sites/mangaread.md](specs/sites/mangaread.md) |
| mangakatana | [specs/sites/mangakatana.md](specs/sites/mangakatana.md) |
| manhuaus | [specs/sites/manhuaus.md](specs/sites/manhuaus.md) |
| mgeko | [specs/sites/mgeko.md](specs/sites/mgeko.md) |
| philiascans | [specs/sites/philiascans.md](specs/sites/philiascans.md) |
| vortexscans | [specs/sites/vortexscans.md](specs/sites/vortexscans.md) |
| roliascans | [specs/sites/roliascans.md](specs/sites/roliascans.md) |
| stonescape | [specs/sites/stonescape.md](specs/sites/stonescape.md) |
| thunderscans | [specs/sites/thunderscans.md](specs/sites/thunderscans.md) |
| valirscans | [specs/sites/valirscans.md](specs/sites/valirscans.md) |
| weebcentral | [specs/sites/weebcentral.md](specs/sites/weebcentral.md) |

## Format

Each spec follows: **Purpose** → **Requirements** → **Scenarios** (Given/When/Then with `SHALL`).

## Keeping Specs in Sync

When changing behavior, update both the code and its spec. Cross-reference specs from code comments using the path `openspec/specs/<name>/spec.md`.
