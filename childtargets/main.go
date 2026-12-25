// Command childtargets is a chromedp example demonstrating how to change a
// cross-site iframe before Chrome runs it. Chrome runs an iframe from another
// site as a target of its own, so the User-Agent of the tab does not reach it.
// The program opens the same page in two tabs. Both tabs set a User-Agent. The
// second tab also has the option WithChildTargets, which gives the iframe a
// User-Agent before its first script runs. The program then prints what each
// script and each request saw. The page of a.test holds an iframe from b.test,
// and the iframe loads an image and starts a worker. A local server serves both
// sites, and the program needs no internet. The program headless-shell keeps the
// iframe in the process of the tab, so use Chrome or Chromium. Use -v to print
// the protocol messages and -visible to show the browser window and leave it
// open.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
)

const (
	tabAgent    = "tab-agent"
	iframeAgent = "iframe-agent"
)

func main() {
	verbose := flag.Bool("v", false, "print the protocol messages")
	visible := flag.Bool("visible", false, "show the browser window and leave it open")
	flag.Parse()

	// start the server
	s := &server{agents: make(map[string]string)}
	srv := httptest.NewServer(s)
	defer srv.Close()
	_, s.port, _ = net.SplitHostPort(srv.Listener.Addr().String())

	// Every host name that ends in .test is this machine, so that one server
	// can serve pages of two sites.
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("host-resolver-rules", "MAP *.test 127.0.0.1"),
	)
	if *visible {
		opts = append(opts, chromedp.VisibleWindow, chromedp.KeepOpen, remote.WebSocket)
	}
	ctx, cancel := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancel()
	var copts []chromedp.ContextOption
	if *verbose {
		copts = append(copts, chromedp.WithDebugf(log.Printf))
	}
	ctx, cancel = chromedp.NewContext(ctx, copts...)
	defer cancel()
	if *visible {
		defer func() {
			wsURL, dir := chromedp.KeptOpen(ctx)
			fmt.Fprintf(os.Stderr, "browser kept open at %s with profile directory %s\n", wsURL, dir)
		}()
	}

	if err := run(ctx, os.Stdout, s); err != nil {
		log.Fatal(err)
	}
}

// run opens the page in a tab without the option and in a tab with it, and
// writes what the page and the server saw.
func run(ctx context.Context, w io.Writer, s *server) error {
	// Start the browser. The two tabs are children of this context.
	if err := chromedp.Do(ctx); err != nil {
		return fmt.Errorf("starting the browser: %w", err)
	}
	fmt.Fprintln(w, "without WithChildTargets:")
	if err := open(ctx, w, s); err != nil {
		return err
	}
	fmt.Fprintln(w, "with WithChildTargets:")
	return open(ctx, w, s, chromedp.WithChildTargets(prepare(w)))
}

// prepare returns the func for WithChildTargets. chromedp calls it for each
// child target while Chrome holds the child paused. The child starts when the
// func returns.
func prepare(w io.Writer) func(context.Context, *chromedp.Target, *target.Info) error {
	return func(ctx context.Context, t *chromedp.Target, info *target.Info) error {
		// The worker of the iframe is a child too. A worker has no User-Agent
		// of its own. It uses the one of the iframe that started it.
		fmt.Fprintf(w, "  Chrome paused a child of the type %s\n", info.Type)
		if info.Type != "iframe" {
			return nil
		}
		_, err := cdp.Call(ctx, t, emulation.SetUserAgentOverride,
			emulation.SetUserAgentOverrideParams{UserAgent: iframeAgent})
		return err
	}
}

// open opens the page in a new tab with the options, and writes the User-Agent
// that each script and each request had.
func open(ctx context.Context, w io.Writer, s *server, opts ...chromedp.ContextOption) error {
	ctx, cancel := chromedp.NewContext(ctx, opts...)
	defer cancel()
	ctx, cancel = context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	if _, err := chromedp.Call(ctx, emulation.SetUserAgentOverride,
		emulation.SetUserAgentOverrideParams{UserAgent: tabAgent}); err != nil {
		return fmt.Errorf("setting the User-Agent of the tab: %w", err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(s.url("a.test", "/"))); err != nil {
		return fmt.Errorf("opening the page: %w", err)
	}
	// The iframe and its worker send their User-Agent to the page, because the
	// page cannot read an iframe from another site.
	seen, err := chromedp.Run(ctx, chromedp.Poll[map[string]string](`window.seen.iframe && window.seen.worker && window.seen`))
	if err != nil {
		return fmt.Errorf("waiting for the iframe: %w", err)
	}
	for _, row := range []struct{ name, agent string }{
		{"script of the page", seen["page"]},
		{"request for the iframe", s.agent("b.test/frame")},
		{"script of the iframe", seen["iframe"]},
		{"image of the iframe", s.agent("b.test/image.svg")},
		{"worker of the iframe", seen["worker"]},
	} {
		fmt.Fprintf(w, "  %-23s %s\n", row.name+":", row.agent)
	}
	return nil
}

// server serves the two sites, and keeps the User-Agent of the last request for
// each host and path.
type server struct {
	port string

	mu     sync.Mutex
	agents map[string]string
}

func (s *server) url(host, path string) string {
	return "http://" + net.JoinHostPort(host, s.port) + path
}

func (s *server) agent(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.agents[key]
}

// ServeHTTP satisfies the [http.Handler] interface.
func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.Host)
	s.mu.Lock()
	s.agents[host+r.URL.Path] = r.UserAgent()
	s.mu.Unlock()

	// The second tab must load everything again.
	w.Header().Set("Cache-Control", "no-store")
	switch host + r.URL.Path {
	case "a.test/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, pageHTML, s.url("b.test", "/frame"))
	case "b.test/frame":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, frameHTML)
	case "b.test/image.svg":
		w.Header().Set("Content-Type", "image/svg+xml")
		fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="40"><circle cx="20" cy="20" r="18" fill="teal"/></svg>`)
	case "b.test/worker.js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		fmt.Fprint(w, `postMessage(navigator.userAgent)`)
	default:
		http.NotFound(w, r)
	}
}

const pageHTML = `<!doctype html>
<title>a.test</title>
<h1>The page of a.test</h1>
<script>
window.seen = { page: navigator.userAgent };
onmessage = ev => Object.assign(window.seen, ev.data);
</script>
<iframe src="%s" width="600" height="200"></iframe>
`

const frameHTML = `<!doctype html>
<title>b.test</title>
<h1>The iframe of b.test</h1>
<p id="agent"></p>
<img id="image" src="/image.svg" alt="">
<script>
const agent = navigator.userAgent;
document.getElementById('agent').textContent = agent;
// The image comes first, so that the server has its request when the page reads
// the message of the iframe.
const image = document.getElementById('image');
const loaded = new Promise(resolve => { image.onload = image.onerror = resolve; if (image.complete) resolve(); });
loaded.then(() => parent.postMessage({ iframe: agent }, '*'));
new Worker('/worker.js').onmessage = ev => parent.postMessage({ worker: ev.data }, '*');
</script>
`
