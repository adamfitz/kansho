# mangaread Site Plugin

- **Site name**: `mangaread` — **Domain**: `www.mangaread.org` — **File**: `sites/mangaread.go`
- **Cloudflare bypass needed**: no (`NeedsCFBypass()` returns `false`).
- **Extraction**: `custom` static HTML parsers (WordPress Madara markup).

## What is scraped, how, and why

- **Chapter list**: series page lists chapters as `li.wp-manga-chapter a` links like `/manga/{slug}/chapter-{n}/`. Why custom HTML: server-rendered Madara HTML; no browser needed.
- **Chapter images**: chapter page renders images in `div.reading-content img.wp-manga-chapter-img` with `data-src`/`src` pointing to `/wp-content/uploads/...`. Why custom HTML: static image URLs in page.

## Chapter-list extraction flow

1. `parse` (CustomParser) loads series HTML with goquery.
2. Selects `li.wp-manga-chapter a`, extracts `href` + chapter number from URL/text (`Chapter 54.1` supported).
3. Normalizes URL/filename to `ch%03d[.frac].cbz`.

## Chapter download flow

1. Image parser loads chapter HTML and selects `div.reading-content img`.
2. Uses `data-src` then `src`, skips empty/data URLs, keeps `/wp-content/uploads/` URLs, de-dupes.
3. Standard downloader fetches images, converts to JPEG, packages CBZ.

## Normalization

- **URL**: relative/protocol-relative normalized to `https://www.mangaread.org...`.
- **Filename** (`ch%03d[.frac].cbz`): number from URL or `Chapter X.Y` text; `-` converted to `.` for fractional parts.

## Retry & backoff

Default policy (no `GetRetryPolicy` override):

| Operation | Total attempts | Backoff |
|-----------|----------------|---------|
| Chapter-list / image-list fetch | 3 | `2^attempt × 1s` |
| Chapter download | 3 | `2^attempt × 1s` |
| Image download | 3 | `2^attempt × 1s` (adaptive deadline: 2min base, +10s/fail, 30min cap) |
