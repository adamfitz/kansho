# vortexscans Site Plugin

- **Site name**: `vortexscans` — **Domain**: `vortexscans.org` — **File**: `sites/vortexscans.go`
- **Cloudflare bypass needed**: no (`NeedsCFBypass()` returns `false`).
- **Extraction**: `custom` static HTML parsers for chapters and images (goquery + regex fallback).

## What is scraped, how, and why

- **Chapter list**: series page (`/series/{slug}`) contains chapter links like `/series/{slug}/chapter-{n}`. Why custom HTML: links are server-rendered in static HTML; no browser needed.
- **Chapter images**: chapter page contains `<img>` tags pointing at `https://storage.vortexscans.org/upload/series/...` (WebP). Why custom HTML: image URLs are present in static HTML.

## Chapter-list extraction flow

1. `parseVortexscansChapters` loads series HTML with goquery.
2. It collects `a[href]` links containing `/chapter-`, normalizes to absolute `https://vortexscans.org/...` URLs, and de-duplicates by URL.
3. Chapter number comes from URL (`/chapter-{n}`); filename normalized to `ch%03d[.frac].cbz`.

## Chapter download flow

1. `parseVortexscansImages` scans `<img src|data-src|data-lazy-src>` for `storage.vortexscans.org/.../upload/series/...` URLs, normalizes double slashes, and de-duplicates in order.
2. If no `<img>` match, regex fallback extracts matching storage URLs from raw HTML.
3. Images download via standard downloader, convert to JPEG, and package into CBZ.

## Normalization

- **URL**: relative/protocol-relative paths normalized to `https://vortexscans.org...`.
- **Filename** (`ch%03d[.frac].cbz`): number parsed from URL/text; unparseable falls back to sanitized slug.

## Retry & backoff

Default policy (no `GetRetryPolicy` override):

| Operation | Total attempts | Backoff |
|-----------|----------------|---------|
| Chapter-list / image-list fetch | 3 | `2^attempt × 1s` |
| Chapter download | 3 | `2^attempt × 1s` |
| Image download | 3 | `2^attempt × 1s` (adaptive deadline: 2min base, +10s/fail, 30min cap) |
