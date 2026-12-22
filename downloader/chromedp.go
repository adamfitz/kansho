package downloader

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	neturl "net/url"
	"os"
	"strings"
	"sync"
	"time"

	"kansho/cf"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// BrowserSession manages a chromedp browser context with CF bypass support
type BrowserSession struct {
	ctx        context.Context
	cancel     context.CancelFunc
	domain     string
	needsCF    bool
	bypassData *cf.BypassData
}

// NewBrowserSession creates a new browser session with optional CF bypass
func NewBrowserSession(ctx context.Context, domain string, needsCF bool) (*BrowserSession, error) {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", "new"),
		chromedp.Flag("disable-blink-features", "AutomationControlled"),
		chromedp.Flag("disable-gpu", true),
		chromedp.Flag("no-sandbox", true),
		chromedp.Flag("disable-dev-shm-usage", true),
	)

	var bypassData *cf.BypassData
	if needsCF {
		data, err := cf.LoadFromFile(domain)
		if err != nil {
			log.Printf("[Browser:%s] No CF bypass data found", domain)
		} else {
			bypassData = data
			log.Printf("[Browser:%s] ✓ Loaded CF bypass data", domain)

			if ua := strings.TrimSpace(data.Entropy.UserAgent); ua != "" {
				opts = append(opts, chromedp.UserAgent(ua))
				log.Printf("[Browser:%s] Using captured User-Agent: %s", domain, ua)
			} else {
				log.Printf("[Browser:%s] WARNING: bypass data has empty User-Agent, falling back to default", domain)
				opts = append(opts,
					chromedp.UserAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36"),
				)
			}
		}
	} else {
		opts = append(opts,
			chromedp.UserAgent("Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/115.0.0.0 Safari/537.36"),
		)
	}

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(ctx, opts...)
	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)

	session := &BrowserSession{
		ctx:        browserCtx,
		cancel:     func() { cancelBrowser(); cancelAlloc() },
		domain:     domain,
		needsCF:    needsCF,
		bypassData: bypassData,
	}

	return session, nil
}

// normalizeDomain ensures cookie domain is valid for Chromium
func normalizeDomain(d string) string {
	if d == "" {
		return ""
	}
	if !strings.HasPrefix(d, ".") {
		return "." + d
	}
	return d
}

// injectCookies builds and injects cookies into the browser
func (bs *BrowserSession) injectCookies(tasks *[]chromedp.Action) int {
	if bs.bypassData == nil {
		return 0
	}

	injected := 0
	var cookies []*network.CookieParam

	if bs.bypassData.CfClearanceStruct != nil {
		domain := normalizeDomain(bs.bypassData.CfClearanceStruct.Domain)
		path := bs.bypassData.CfClearanceStruct.Path
		if path == "" {
			path = "/"
		}

		cookie := &network.CookieParam{
			Name:     bs.bypassData.CfClearanceStruct.Name,
			Value:    bs.bypassData.CfClearanceStruct.Value,
			Domain:   domain,
			Path:     path,
			Secure:   bs.bypassData.CfClearanceStruct.Secure,
			HTTPOnly: bs.bypassData.CfClearanceStruct.HttpOnly,
		}

		cookies = append(cookies, cookie)
		injected++
	}

	for _, ck := range bs.bypassData.AllCookies {
		if ck.Name == "" {
			continue
		}

		domain := normalizeDomain(ck.Domain)
		path := ck.Path
		if path == "" {
			path = "/"
		}

		cookie := &network.CookieParam{
			Name:   ck.Name,
			Value:  ck.Value,
			Domain: domain,
			Path:   path,
			Secure: ck.Secure,
		}

		cookies = append(cookies, cookie)
		injected++
	}

	cf.LogCFBrowserAction("InjectCookies", bs.domain, len(cookies), true, nil)

	*tasks = append(*tasks, chromedp.ActionFunc(func(ctx context.Context) error {
		return network.SetCookies(cookies).Do(ctx)
	}))

	return injected
}

// dumpBrowserCookies logs all cookies currently in Chromium
func dumpBrowserCookies(ctx context.Context, domain string) {
	var cookies []*network.Cookie

	err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		var err error
		cookies, err = network.GetCookies().Do(ctx)
		return err
	}))

	if err != nil {
		cf.LogCFError("DumpBrowserCookies", domain, err)
		return
	}

	for _, ck := range cookies {
		cf.LogCFBrowserAction("BrowserCookie", domain, 1, true, nil)
		cf.LogCFError("BrowserCookie",
			domain,
			fmt.Errorf("%s=%s domain=%s path=%s",
				ck.Name, ck.Value, ck.Domain, ck.Path,
			),
		)
	}
}

// NavigateOptions controls how a page is navigated and evaluated during
// browser-based extraction. JavaScript expressions must be plain
// (non-promise) and return an array of items.
type NavigateOptions struct {
	// WaitSelector, if set, is waited for (visible) before extraction.
	WaitSelector string

	// JavaScript returns one batch of results from the current DOM state.
	JavaScript string

	// NextPageJS, if set, is a plain expression that clicks the "next page"
	// control and returns true when it did (false on the last page). When set,
	// extraction repeats page by page and unique results are accumulated. This
	// replaces the old async/promise IIFE pagination approach: the loop runs in
	// Go, so the page rendering is never blocked by a script.
	NextPageJS string

	// ScrollToLoad scrolls the page incrementally before extraction so
	// lazy-loaded content (e.g. reader images) is actually fetched. The
	// scrolling runs browser-side step by step, giving the page time to fire
	// intersection observers — no JS promises involved.
	ScrollToLoad bool

	// Timeout for the whole operation. Zero means 60s.
	Timeout time.Duration
}

// scrollToLoad scrolls the page one viewport at a time so lazy-loaded content
// (e.g. reader images) is fetched. It runs entirely browser-side: each step
// scrolls down a viewport and sleeps between steps, giving the browser time to
// fire intersection observers and load images — no JS promises required.
func scrollToLoad(ctx context.Context) error {
	const delay = 80 * time.Millisecond

	var step int
	if err := chromedp.Run(ctx, chromedp.Evaluate("window.innerHeight", &step)); err != nil {
		return err
	}
	if step <= 0 {
		step = 800
	}

	y := 0
	for i := 0; i < 2000; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		var height int
		if err := chromedp.Run(ctx,
			chromedp.Evaluate(fmt.Sprintf("window.scrollTo(0, %d)", y), nil),
			chromedp.Evaluate("document.body.scrollHeight", &height),
		); err != nil {
			return err
		}

		if y >= height {
			break
		}
		y += step
		time.Sleep(delay)
	}

	// Final scroll to the very bottom, then let the last batch of images load.
	if err := chromedp.Run(ctx, chromedp.Evaluate("window.scrollTo(0, document.body.scrollHeight)", nil)); err != nil {
		return err
	}
	time.Sleep(600 * time.Millisecond)
	return nil
}

// NavigateScrollPaginateAndEvaluate navigates, waits, then repeatedly scrolls
// (if ScrollToLoad), evaluates JavaScript, and clicks through pages (if
// NextPageJS) until no more pages exist or no new results appear. Results from
// every batch are accumulated and unmarshalled into result, which must be a
// pointer to a slice (e.g. *[]map[string]string or *[]string).
func (bs *BrowserSession) NavigateScrollPaginateAndEvaluate(url string, opts NavigateOptions, result interface{}) error {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	ctx, cancel := context.WithTimeout(bs.ctx, timeout)
	defer cancel()

	var tasks []chromedp.Action

	injected := bs.injectCookies(&tasks)

	tasks = append(tasks, network.Enable())
	// Block known popunder/redirect domains (best-effort).
	tasks = append(tasks, chromedp.ActionFunc(func(ctx context.Context) error {
		return network.SetBlockedURLs([]string{
			"*trafficroutehub.com*",
			"*://trafficroutehub.com/*",
			"*ct38l3k.php*",
			"*ct38l3k*",
			"*onclicka.com/*",
			"*://onclicka.com/*",
			"*popunder*",
			"*://*/ct38l3k.php*",
			"*doubleclick.net/*",
		}).Do(ctx)
	}))
	// Allow only expected-domain top-level navigations (plus CF challenge pages).
	tasks = append(tasks, chromedp.ActionFunc(func(ctx context.Context) error {
		chromedp.ListenTarget(ctx, func(ev interface{}) {
			e, ok := ev.(*fetch.EventRequestPaused)
			if !ok {
				return
			}
			reqURL := e.Request.URL
			blocked := false
			if e.ResourceType == network.ResourceTypeDocument {
				if p, err := neturl.Parse(reqURL); err == nil {
					h := strings.ToLower(p.Hostname())
					exp := strings.ToLower(strings.TrimPrefix(bs.domain, "www."))
					hb := strings.ToLower(strings.TrimPrefix(h, "www."))
					allowed := exp == "" || hb == exp || strings.HasSuffix(hb, "."+exp) || strings.Contains(hb, "challenges.cloudflare.com") || h == "" || strings.EqualFold(p.Scheme, "about") || strings.EqualFold(p.Scheme, "data") || strings.EqualFold(p.Scheme, "blob")
					if !allowed {
						blocked = true
						log.Printf("[Browser:%s] Blocked unexpected %s navigation to %s", bs.domain, e.ResourceType, reqURL)
					}
				}
			}
			go func() {
				execCtx := cdp.WithExecutor(context.Background(), chromedp.FromContext(ctx).Target)
				if blocked {
					_ = fetch.FailRequest(e.RequestID, network.ErrorReasonBlockedByClient).Do(execCtx)
					return
				}
				_ = fetch.ContinueRequest(e.RequestID).Do(execCtx)
			}()
		})
		return fetch.Enable().WithPatterns([]*fetch.RequestPattern{
			{URLPattern: "*", ResourceType: network.ResourceTypeDocument, RequestStage: fetch.RequestStageRequest},
		}).Do(ctx)
	}))
	tasks = append(tasks, chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`(function(){
  const bad=(u)=>/trafficroutehub|ct38l3k\.php|onclicka|popunder|doubleclick|propellerads/i.test(String(u||''));
  try{ Object.defineProperty(window,'open',{configurable:true,writable:true,value:function(u){ if(bad(u)) return null; return null; }});}catch(e){ window.open=function(u){ if(bad(u)) return null; return null; }; }
  const blockNav=(u)=>{ if(bad(u)) { throw new Error('blocked nav'); } };
  try{ const _a=location.assign.bind(location); location.assign=function(u){ if(bad(u)) return; return _a(u); }; }catch(e){}
  try{ const _r=location.replace.bind(location); location.replace=function(u){ if(bad(u)) return; return _r(u); }; }catch(e){}
  try{ const _ps=history.pushState.bind(history); history.pushState=function(){ return _ps.apply(history, arguments); }; }catch(e){}
  document.addEventListener('click',function(e){ const a=e.target&&e.target.closest?e.target.closest('a[href],area[href]'):null; if(a&&bad(a.href)){ e.preventDefault(); e.stopImmediatePropagation(); } }, true);
  window.addEventListener('beforeunload', function(){ /* noop */ }, true);
})();`).Do(ctx)
		return err
	}))
	tasks = append(tasks, chromedp.Navigate(url))
	tasks = append(tasks, chromedp.WaitReady("body"))

	err := chromedp.Run(ctx, tasks...)
	if err != nil {
		cf.LogCFError("NavigateScrollPaginateAndEvaluate-Navigation", bs.domain, err)
		return fmt.Errorf("navigation failed: %w", err)
	}

	dumpBrowserCookies(ctx, bs.domain)

	html, htmlErr := bs.GetHTML()
	if htmlErr == nil {
		fakeResp := &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(bytes.NewReader([]byte(html))),
			Header:     make(http.Header),
		}

		isCF, cfInfo, cfErr := cf.DetectcfForDomain(fakeResp, bs.domain)
		if cfErr != nil {
			cf.LogCFError("DetectCF", bs.domain, cfErr)
		}

		if isCF {
			cf.LogCFBrowserAction("CFChallengeDetected", url, injected, false, nil)

			challengeURL := cf.GetChallengeURL(cfInfo, url)

			if bs.bypassData != nil {
				// Stored bypass data failed (stale/bad). Discard it, then open browser
				// so user can solve challenge and import fresh data.
				cf.MarkCookieAsFailed(bs.domain)
				cf.DeleteDomain(bs.domain)
			}
			if err := cf.OpenInBrowser(challengeURL); err != nil {
				log.Printf("[Browser:%s] Failed to open browser for CF challenge: %v", bs.domain, err)
			} else {
				log.Printf("[Browser:%s] Opened browser for CF challenge: %s", bs.domain, challengeURL)
			}

			return &cf.CfChallengeError{
				URL:        challengeURL,
				StatusCode: cfInfo.StatusCode,
				Indicators: cfInfo.Indicators,
			}
		}
	}

	dismissOverlay := `(function(){
  const bad=(u)=>/trafficroutehub|ct38l3k\.php|onclicka|popunder|doubleclick/i.test(String(u||''));
  const clickIf = (el)=>{ if(!el) return false; try{ el.click(); return true; }catch(e){ return false; } };
  const sels = ['button[aria-label*="close" i]','[aria-label*="close" i]','[class*="close" i]','[id*="close" i]','button.close','.close','[data-dismiss]','.pum-close','.popmake-close'];
  for (const s of sels) { for (const el of document.querySelectorAll(s)) { const r=el.getBoundingClientRect?.()||{width:1,height:1}; if(r.width>=0&&r.height>=0 && clickIf(el)) return true; } }
  for (const el of document.querySelectorAll('button,a,div,span')) {
    const t=(el.textContent||'').trim().toLowerCase();
    if (t==='x' || t==='×' || t==='close' || t==='no thanks' || t==='continue' || t==='✕' || t==='✖') { if (clickIf(el)) return true; }
  }
  for (const el of document.querySelectorAll('iframe')) {
    const src=el.getAttribute('src')||'';
    const r=el.getBoundingClientRect();
    if (bad(src) || (r.width>150 && r.height>150)) { try{el.remove();}catch(e){} }
  }
  for (const el of document.querySelectorAll('[class*="overlay" i],[class*="popup" i],[id*="overlay" i],[id*="popup" i],[class*="modal" i],[class*="backdrop" i]')) {
    const r=el.getBoundingClientRect();
    const st=getComputedStyle(el);
    if ((parseInt(st.zIndex||'0',10)>10 || st.position==='fixed') && r.width>100 && r.height>100) { try{el.remove();}catch(e){} }
  }
  document.documentElement.style.overflow='auto'; if(document.body){document.body.style.overflow='auto';}
  return false;
})();`
	isExpectedLocation := func() (bool, string) {
		cur, _ := bs.Location()
		if cur == "" {
			return false, cur
		}
		p, err := neturl.Parse(cur)
		if err != nil {
			return false, cur
		}
		if strings.EqualFold(p.Scheme, "chrome-error") || strings.EqualFold(p.Hostname(), "chromewebdata") {
			return false, cur
		}
		h := strings.ToLower(p.Hostname())
		exp := strings.ToLower(strings.TrimPrefix(bs.domain, "www."))
		hb := strings.ToLower(strings.TrimPrefix(h, "www."))
		if exp == "" || hb == exp || strings.HasSuffix(hb, "."+exp) {
			return true, cur
		}
		return false, cur
	}
	recoverToTarget := func() {
		_ = chromedp.Run(ctx, chromedp.Stop())
		_ = chromedp.Run(ctx, chromedp.Navigate(url))
		_ = chromedp.Run(ctx, chromedp.WaitReady("body"))
		_ = chromedp.Run(ctx, chromedp.Sleep(900*time.Millisecond))
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		ok, badURL := isExpectedLocation()
		if !ok {
			log.Printf("[Browser:%s] Redirected to %s, recovering to %s", bs.domain, badURL, url)
			recoverToTarget()
			_ = chromedp.Run(ctx, chromedp.Sleep(900*time.Millisecond))
			ok, badURL = isExpectedLocation()
			if !ok {
				// Blocked navigation may leave chrome-error page; keep recovering until
				// context timeout instead of hard-failing.
				_ = chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
				continue
			}
		}
		_ = chromedp.Run(ctx, chromedp.Evaluate(dismissOverlay, nil))
		_ = chromedp.Run(ctx, chromedp.Sleep(500*time.Millisecond))
		baseHref := ""
		_ = chromedp.Run(ctx, chromedp.Evaluate(`(document.querySelector("base") && document.querySelector("base").href) || ""`, &baseHref))
		bodySnippet := ""
		_ = chromedp.Run(ctx, chromedp.Evaluate(`(document.body && document.body.innerText || "").slice(0,200)`, &bodySnippet))
		looksInterstitial := strings.Contains(baseHref, "landers/") || strings.Contains(strings.ToLower(bodySnippet), "trafficroutehub")
		if looksInterstitial {
			log.Printf("[Browser:%s] Interstitial detected, recovering to %s", bs.domain, url)
			recoverToTarget()
			_ = chromedp.Run(ctx, chromedp.Sleep(700*time.Millisecond))
			continue
		}
		if ok2, _ := isExpectedLocation(); ok2 {
			break
		}
	}

	if opts.WaitSelector != "" {
		if err := chromedp.Run(ctx, chromedp.WaitVisible(opts.WaitSelector, chromedp.ByQuery)); err != nil {
			currentURL, _ := bs.Location()
			title := ""
			_ = chromedp.Run(ctx, chromedp.Title(&title))
			bodySnippet := ""
			_ = chromedp.Run(ctx, chromedp.Evaluate(`(document.body && document.body.innerText || "").slice(0,200)`, &bodySnippet))
			baseHref := ""
			_ = chromedp.Run(ctx, chromedp.Evaluate(`(document.querySelector("base") && document.querySelector("base").href) || ""`, &baseHref))
			if strings.Contains(baseHref, "landers/") || strings.Contains(strings.ToLower(bodySnippet), "trafficroutehub") {
				return fmt.Errorf("landed on interstitial/redirect page at %s (title=%q) - not the manga site", currentURL, title)
			}
			cf.LogCFError("NavigateScrollPaginateAndEvaluate-Wait", bs.domain, fmt.Errorf("%w (url=%s title=%q)", err, currentURL, title))
			return fmt.Errorf("wait for %q failed at %s (title=%q): %w", opts.WaitSelector, currentURL, title, err)
		}
	}

	var all []json.RawMessage
	var prev json.RawMessage
	stale := 0

	for page := 0; page < 300; page++ {
		if opts.ScrollToLoad {
			if err := scrollToLoad(ctx); err != nil {
				cf.LogCFError("NavigateScrollPaginateAndEvaluate-Scroll", bs.domain, err)
				return fmt.Errorf("scroll to load failed: %w", err)
			}
		}

		var batch json.RawMessage
		if err := chromedp.Run(ctx, chromedp.Evaluate(opts.JavaScript, &batch)); err != nil {
			cf.LogCFError("NavigateScrollPaginateAndEvaluate-Eval", bs.domain, err)
			return fmt.Errorf("evaluation failed: %w", err)
		}

		if len(batch) > 0 && string(batch) != "null" {
			var items []json.RawMessage
			if err := json.Unmarshal(batch, &items); err != nil {
				return fmt.Errorf("decode batch as array: %w", err)
			}
			all = append(all, items...)
		}

		if opts.NextPageJS == "" {
			break
		}

		// If the batch is unchanged from the previous one, the page did not
		// advance — give it one more try, then stop paginating.
		if bytes.Equal(batch, prev) {
			stale++
			if stale >= 2 {
				break
			}
		} else {
			stale = 0
		}
		prev = batch

		var hasNext bool
		if err := chromedp.Run(ctx, chromedp.Evaluate(opts.NextPageJS, &hasNext)); err != nil {
			cf.LogCFError("NavigateScrollPaginateAndEvaluate-Next", bs.domain, err)
			return fmt.Errorf("next page evaluation failed: %w", err)
		}
		if !hasNext {
			break
		}

		if err := chromedp.Run(ctx, chromedp.Sleep(1200*time.Millisecond)); err != nil {
			return err
		}
	}

	data, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, result)
}

// Navigate navigates to a URL and waits for page load
func (bs *BrowserSession) Navigate(url string, waitSelector string) error {
	timeout := 30 * time.Second
	ctx, cancel := context.WithTimeout(bs.ctx, timeout)
	defer cancel()

	var tasks []chromedp.Action

	injected := bs.injectCookies(&tasks)

	tasks = append(tasks, chromedp.Navigate(url))

	if waitSelector != "" {
		tasks = append(tasks, chromedp.WaitVisible(waitSelector, chromedp.ByQuery))
	} else {
		tasks = append(tasks, chromedp.WaitReady("body"))
	}

	err := chromedp.Run(ctx, tasks...)
	if err != nil {
		cf.LogCFError("Navigate-Navigation", bs.domain, err)
		return fmt.Errorf("navigation failed: %w", err)
	}

	dumpBrowserCookies(ctx, bs.domain)

	html, htmlErr := bs.GetHTML()
	if htmlErr != nil {
		cf.LogCFError("Navigate-GetHTML", bs.domain, htmlErr)
		return nil
	}

	fakeResp := &http.Response{
		StatusCode: 200,
		Body:       io.NopCloser(bytes.NewReader([]byte(html))),
		Header:     make(http.Header),
	}

	isCF, cfInfo, cfErr := cf.DetectcfForDomain(fakeResp, bs.domain)
	if cfErr != nil {
		cf.LogCFError("Navigate-DetectCF", bs.domain, cfErr)
	}

	if isCF {
		cf.LogCFBrowserAction("CFChallengeDetected", url, injected, false, nil)

		challengeURL := cf.GetChallengeURL(cfInfo, url)

		if bs.bypassData != nil {
			// Tried stored bypass data and still hit CF: discard stale/bad data.
			// Do not reopen browser to avoid challenge-open loop after user imports.
			cf.MarkCookieAsFailed(bs.domain)
			cf.DeleteDomain(bs.domain)
		} else {
			cf.OpenInBrowser(challengeURL)
		}

		return &cf.CfChallengeError{
			URL:        challengeURL,
			StatusCode: cfInfo.StatusCode,
			Indicators: cfInfo.Indicators,
		}
	}

	return nil
}

// Evaluate runs JavaScript and returns the result
func (bs *BrowserSession) Location() (string, error) {
	ctx, cancel := context.WithTimeout(bs.ctx, 5*time.Second)
	defer cancel()
	var loc string
	err := chromedp.Run(ctx, chromedp.Location(&loc))
	return loc, err
}

func (bs *BrowserSession) Evaluate(js string, res interface{}) error {
	timeout := 30 * time.Second
	ctx, cancel := context.WithTimeout(bs.ctx, timeout)
	defer cancel()

	err := chromedp.Run(ctx, chromedp.Evaluate(js, res))
	if err != nil {
		cf.LogCFError("Evaluate", bs.domain, err)
	}
	return err
}

// GetHTML returns the page HTML
func (bs *BrowserSession) GetHTML() (string, error) {
	timeout := 10 * time.Second
	ctx, cancel := context.WithTimeout(bs.ctx, timeout)
	defer cancel()

	var html string
	err := chromedp.Run(ctx, chromedp.OuterHTML("html", &html))
	if err != nil {
		cf.LogCFError("GetHTML", bs.domain, err)
	}
	return html, err
}

// ImageTransformFunc is called on each raw image byte slice fetched from the
// network. It transforms (decrypts, descrambles, etc.) the data and returns the
// clean image bytes. If nil, raw data is returned as-is.
type ImageTransformFunc func(chapterKey []byte, gridSize int, pageIndex int, rawURL string, encryptedData []byte) ([]byte, error)

// DownloadCanvasImages navigates to a chapter page and extracts images using a
// two-phase approach:
//
//  1. Browser phase: navigate to the page, wait for React to render canvas
//     elements, then extract image URLs and chapter metadata from the React
//     fiber tree via JS evaluation.
//  2. HTTP phase: fetch page decryption keys from the API, then fetch each
//     encrypted image via plain HTTP. If a transform function is provided, it
//     is called on each image to decrypt/descramble before returning.
//
// This replaces the old canvas-based approach where a Web Worker was expected
// to boot and decrypt images into <canvas> elements (which failed because the
// worker never started in headless Chrome).
func (bs *BrowserSession) DownloadCanvasImages(chapterURL, waitSelector string, transform ImageTransformFunc) (*ChapterImages, error) {
	log.Printf("[Browser:%s] DownloadCanvasImages starting for: %s", bs.domain, chapterURL)

	timeout := 120 * time.Second
	ctx, cancel := context.WithTimeout(bs.ctx, timeout)
	defer cancel()

	// Phase 1: Navigate and wait for React to render
	var tasks []chromedp.Action
	bs.injectCookies(&tasks)
	tasks = append(tasks,
		chromedp.Navigate(chapterURL),
		chromedp.WaitReady("body"),
	)
	if waitSelector != "" {
		tasks = append(tasks, chromedp.WaitVisible(waitSelector, chromedp.ByQuery))
	}

	if err := chromedp.Run(ctx, tasks...); err != nil {
		return nil, fmt.Errorf("navigation failed: %w", err)
	}

	// Wait for canvas elements to appear in the DOM (React renders them even
	// though the worker may not decrypt into them).
	log.Printf("[Browser:%s] Waiting for canvas elements to appear", bs.domain)

	pollJS := `(function() {
		var canvases = document.querySelectorAll('.page-wrap canvas, #pages-container canvas');
		return canvases.length;
	})()`

	var canvasCount int
	for i := 0; i < 30; i++ {
		if err := chromedp.Run(ctx, chromedp.Evaluate(pollJS, &canvasCount)); err != nil {
			return nil, fmt.Errorf("canvas poll failed: %w", err)
		}
		if canvasCount > 0 {
			break
		}
		time.Sleep(1 * time.Second)
	}

	if canvasCount == 0 {
		return nil, fmt.Errorf("no canvas elements found on chapter page")
	}

	log.Printf("[Browser:%s] Found %d canvas elements, extracting metadata from React fiber", bs.domain, canvasCount)

	// Extract image URLs and chapterId from React fiber tree.
	// Each canvas has __reactFiber$... which walks up to memoizedProps.src (the URL).
	// The chapterId is found in a nearby __reactProps$... element.
	extractFiberJS := `(function() {
		var canvases = document.querySelectorAll('.page-wrap canvas, #pages-container canvas');
		var results = {urls: [], chapterId: null};

		for (var i = 0; i < canvases.length; i++) {
			var c = canvases[i];
			var fiberKey = Object.keys(c).find(function(k) { return k.startsWith('__reactFiber'); });
			if (!fiberKey) continue;

			var fiber = c[fiberKey];
			var node = fiber;
			// Walk up the fiber tree to find memoizedProps.src
			for (var j = 0; j < 10 && node; j++) {
				if (node.memoizedProps && node.memoizedProps.src) {
					results.urls.push(node.memoizedProps.src);
					break;
				}
				node = node.return;
			}
		}

		// Extract chapterId from __reactProps on .page-wrap elements
		var pages = document.querySelectorAll('.page-wrap');
		for (var i = 0; i < pages.length; i++) {
			var propsKey = Object.keys(pages[i]).find(function(k) { return k.startsWith('__reactProps'); });
			if (!propsKey) continue;
			var props = pages[i][propsKey];
			if (props && props.children && props.children.props && props.children.props.chapterId) {
				results.chapterId = props.children.props.chapterId;
				break;
			}
		}

		return results;
	})()`

	var fiberData struct {
		URLs      []string `json:"urls"`
		ChapterID *int     `json:"chapterId"`
	}
	if err := chromedp.Run(ctx, chromedp.Evaluate(extractFiberJS, &fiberData)); err != nil {
		return nil, fmt.Errorf("fiber extraction failed: %w", err)
	}

	if len(fiberData.URLs) == 0 {
		return nil, fmt.Errorf("no image URLs extracted from React fiber")
	}

	log.Printf("[Browser:%s] Extracted %d image URLs from fiber, chapterId=%v",
		bs.domain, len(fiberData.URLs), fiberData.ChapterID)

	// Close browser — we no longer need it
	bs.Close()

	// Phase 2: Fetch page keys via HTTP API
	if fiberData.ChapterID == nil {
		return nil, fmt.Errorf("chapterId not found in React fiber data")
	}

	pageKeys, err := bs.fetchPageKeys(*fiberData.ChapterID)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch page keys: %w", err)
	}

	// Decode the chapter key from base64
	chapterKey, err := base64.StdEncoding.DecodeString(pageKeys.ChapterKeyB64)
	if err != nil {
		return nil, fmt.Errorf("failed to decode chapter key: %w", err)
	}

	log.Printf("[Browser:%s] Page keys: gridSize=%d, scrambled=%v, key=%d bytes",
		bs.domain, pageKeys.GridSize, pageKeys.Scrambled, len(chapterKey))

	// Phase 3: Fetch each encrypted image via HTTP and optionally transform
	result := &ChapterImages{
		URLs: make([]string, len(fiberData.URLs)),
		Data: make(map[string][]byte, len(fiberData.URLs)),
	}

	for i, rawURL := range fiberData.URLs {
		// Ensure URLs are absolute (the fiber tree contains relative paths like /api/media/...)
		absURL := rawURL
		if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
			absURL = "https://" + bs.domain + rawURL
		}
		key := rawURL
		result.URLs[i] = key

		// Fetch encrypted image via HTTP
		encryptedData, err := httpGet(absURL)
		if err != nil {
			log.Printf("[Browser:%s] Failed to fetch image %d: %v", bs.domain, i, err)
			continue
		}

		log.Printf("[Browser:%s] Fetched image %d: %d bytes", bs.domain, i, len(encryptedData))

		// Apply transform if provided
		var imageData []byte
		if transform != nil {
			imageData, err = transform(chapterKey, pageKeys.GridSize, i, rawURL, encryptedData)
			if err != nil {
				log.Printf("[Browser:%s] Transform failed for image %d: %v", bs.domain, i, err)
				continue
			}
		} else {
			imageData = encryptedData
		}

		result.Data[key] = imageData
	}

	log.Printf("[Browser:%s] DownloadCanvasImages complete: %d/%d images",
		bs.domain, len(result.Data), len(fiberData.URLs))

	return result, nil
}

// pageKeys holds the decryption parameters returned by the PhiliaScans API.
type pageKeys struct {
	ChapterKeyB64 string `json:"chapterKeyB64"`
	GridSize      int    `json:"gridSize"`
	Scrambled     bool   `json:"scrambled"`
}

// fetchPageKeys fetches the decryption keys for a chapter from the API.
func (bs *BrowserSession) fetchPageKeys(chapterID int) (*pageKeys, error) {
	url := fmt.Sprintf("https://%s/api/chapters/%d/page-keys", bs.domain, chapterID)
	log.Printf("[Browser:%s] Fetching page keys: %s", bs.domain, url)

	body, err := httpGet(url)
	if err != nil {
		return nil, fmt.Errorf("page keys request failed: %w", err)
	}

	var keys pageKeys
	if err := json.Unmarshal(body, &keys); err != nil {
		return nil, fmt.Errorf("decode page keys failed: %w", err)
	}

	return &keys, nil
}

// httpGet fetches a URL and returns the response body.
func httpGet(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}

	return io.ReadAll(resp.Body)
}

// decodeBase64 decodes a base64 string into raw bytes.
func decodeBase64(s string) ([]byte, error) {
	return base64.StdEncoding.DecodeString(s)
}

// Ctx returns the underlying browser context, for callers that need to run
// raw chromedp actions against the session's browser.
func (bs *BrowserSession) Ctx() context.Context {
	return bs.ctx
}

// Close closes the browser session
func (bs *BrowserSession) Close() {
	if bs.cancel != nil {
		bs.cancel()
	}
}

// FetchHTML fetches a URL using chromedp and returns the HTML
func FetchHTML(ctx context.Context, url, domain string, needsCF bool, waitSelector string) (string, error) {
	session, err := NewBrowserSession(ctx, domain, needsCF)
	if err != nil {
		return "", fmt.Errorf("failed to create browser session: %w", err)
	}
	defer session.Close()

	if err := session.Navigate(url, waitSelector); err != nil {
		return "", err
	}

	html, err := session.GetHTML()
	if err != nil {
		return "", fmt.Errorf("failed to get HTML: %w", err)
	}

	return html, nil
}

// FetchHTMLBatched fetches a URL using chromedp and returns the full rendered HTML.
// Unlike FetchHTML, it batches navigate + WaitReady + OuterHTML into a single
// chromedp.Run call with one generous timeout. This avoids the sequential context
// cancellation issue where Navigate exhausts the parent context before GetHTML runs.
// Use this for JS-rendered pages (e.g. Next.js/React) where HTTP gives a shell page.
//
// Pass the site's Debugger to enable HTML saving for inspection. In your site code:
//
//	func (a *MySite) Debugger() *downloader.Debugger {
//	    return &downloader.Debugger{
//	        SaveHTML: true,               // flip to true to enable
//	        HTMLPath: "/tmp/debug.html",  // path to write the rendered HTML
//	    }
//	}
func FetchHTMLBatched(ctx context.Context, url, domain string, needsCF bool, dbg *Debugger) (string, error) {
	log.Printf("[Browser:%s] FetchHTMLBatched starting for: %s", domain, url)

	session, err := NewBrowserSession(ctx, domain, needsCF)
	if err != nil {
		return "", fmt.Errorf("failed to create browser session: %w", err)
	}
	defer session.Close()

	// Single generous timeout covering cold Chrome start + navigation + HTML extraction
	timeout := 60 * time.Second
	runCtx, cancel := context.WithTimeout(session.ctx, timeout)
	defer cancel()

	var tasks []chromedp.Action

	// Inject CF cookies if available
	session.injectCookies(&tasks)

	// Batch: navigate → wait for body → extract HTML — all in one Run call
	var html string
	tasks = append(tasks,
		chromedp.Navigate(url),
		chromedp.WaitReady("body"),
		chromedp.OuterHTML("html", &html),
	)

	if err := chromedp.Run(runCtx, tasks...); err != nil {
		return "", fmt.Errorf("browser fetch failed: %w", err)
	}

	if html == "" {
		return "", fmt.Errorf("browser returned empty HTML for: %s", url)
	}

	log.Printf("[Browser:%s] FetchHTMLBatched complete, HTML length: %d", domain, len(html))

	// Save rendered HTML to disk if the site has debugging enabled
	if dbg != nil && dbg.SaveHTML && dbg.HTMLPath != "" {
		if err := os.WriteFile(dbg.HTMLPath, []byte(html), 0644); err != nil {
			log.Printf("[Browser:%s] Failed to save debug HTML to %s: %v", domain, dbg.HTMLPath, err)
		} else {
			log.Printf("[Browser:%s] Saved debug HTML (%d bytes) to: %s", domain, len(html), dbg.HTMLPath)
		}
	}

	return html, nil
}

// ChapterImages holds the result of a browser-based image download.
type ChapterImages struct {
	// URLs is the ordered list of image URLs as returned by the JS evaluation.
	URLs []string
	// Data maps each URL to its downloaded bytes.
	Data map[string][]byte
}

// DownloadChapterImages navigates to a chapter page in the browser, waits for
// the images to fully load, captures them via the browser's network stack, and
// returns a ChapterImages containing both the ordered URL list and the image
// bytes. This bypasses Cloudflare's TLS fingerprint checks because requests
// originate from a real Chrome browser.
func (bs *BrowserSession) DownloadChapterImages(chapterURL, waitSelector, javascript, cdnPattern string) (*ChapterImages, error) {
	log.Printf("[Browser:%s] DownloadChapterImages starting for: %s", bs.domain, chapterURL)

	timeout := 90 * time.Second
	ctx, cancel := context.WithTimeout(bs.ctx, timeout)
	defer cancel()

	// Collect image responses
	var mu sync.Mutex
	type imgResp struct {
		reqID network.RequestID
		url   string
	}
	var imageResponses []imgResp

	chromedp.ListenTarget(ctx, func(ev interface{}) {
		switch ev := ev.(type) {
		case *network.EventResponseReceived:
			url := ev.Response.URL
			if ev.Response.Status == 200 && (cdnPattern == "" || strings.Contains(url, cdnPattern)) {
				mu.Lock()
				imageResponses = append(imageResponses, imgResp{ev.RequestID, url})
				mu.Unlock()
			}
		}
	})

	// Batch: enable network → inject cookies → navigate → wait → evaluate JS
	var imageURLs []string
	tasks := []chromedp.Action{network.Enable()}
	bs.injectCookies(&tasks)
	tasks = append(tasks,
		chromedp.Navigate(chapterURL),
		chromedp.WaitReady("body"),
	)
	if waitSelector != "" {
		tasks = append(tasks, chromedp.WaitVisible(waitSelector, chromedp.ByQuery))
	}
	tasks = append(tasks, chromedp.Evaluate(javascript, &imageURLs))

	if err := chromedp.Run(ctx, tasks...); err != nil {
		return nil, fmt.Errorf("navigation and JS evaluation failed: %w", err)
	}

	log.Printf("[Browser:%s] JS returned %d image URLs, network captured %d responses",
		bs.domain, len(imageURLs), len(imageResponses))

	// Lock and copy the collected responses
	mu.Lock()
	respCopy := make([]imgResp, len(imageResponses))
	copy(respCopy, imageResponses)
	mu.Unlock()

	// Build a set of image URLs we care about (from JS evaluation)
	want := make(map[string]bool, len(imageURLs))
	for _, u := range imageURLs {
		want[u] = true
	}

	// Fetch the response body for each matched image
	result := &ChapterImages{
		URLs: imageURLs,
		Data: make(map[string][]byte, len(respCopy)),
	}
	for _, ir := range respCopy {
		if !want[ir.url] {
			continue
		}

		var body []byte
		if err := chromedp.Run(ctx, chromedp.ActionFunc(func(ctx context.Context) error {
			var err error
			body, err = network.GetResponseBody(ir.reqID).Do(ctx)
			return err
		})); err != nil {
			log.Printf("[Browser:%s] Failed to get response body for %s: %v", bs.domain, ir.url, err)
			continue
		}

		result.Data[ir.url] = body
	}

	log.Printf("[Browser:%s] DownloadChapterImages complete: %d/%d images downloaded",
		bs.domain, len(result.Data), len(imageURLs))

	return result, nil
}
