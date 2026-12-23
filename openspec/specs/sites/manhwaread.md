# manhwaread Site Plugin

- **Site name**: `manhwaread`
- **Domain**: `manhwaread.com`
- **File**: `sites/manhwaread.go`
- **Cloudflare bypass needed**: no
- **Extraction**: `custom` static HTML parsers

## Chapter extraction

The manga page server-renders its full chapter list in `#chaptersList`.
The parser selects `a.chapter-item`, extracts the chapter URL and label, and normalizes them to `chNNN.cbz`.

Examples:

- `chapter-01` → `ch001.cbz`
- `chapter-1.5` → `ch001.5.cbz`
- `chapter-41x5-testimonials` → `ch041x5.cbz`
- `chapter-86-season-2-finale` → `ch086.cbz`

## Image extraction

The chapter page embeds page metadata in `var chapterData = {...};`.
The `data` field is Base64-encoded JSON, and `base` is the CDN base URL.

The parser:

1. Decodes `data` and reads each `src`.
2. Joins relative `src` values with `base`.
3. De-duplicates URLs in page order.
4. Falls back to reading-content image markup if the payload is unavailable.

The standard downloader fetches and packages resulting URLs.

## Retry and backoff

Uses the shared default policy:

| Operation | Total attempts | Backoff |
|-----------|----------------|---------|
| Chapter-list / image-list fetch | 3 | `2^attempt × 1s` |
| Chapter download | 3 | `2^attempt × 1s` |
| Individual image download | 3 | `2^attempt × 1s` |
