# Using

The program connects to a browser that is already running. The browser must
have a remote debugging port. By default the program starts a local test site
and reads its home page, so it needs no internet.

The simplest way is the flag `-start`. The program then starts a headless
Chrome on a free port, connects to it and stops it at the end. It looks for
`google-chrome`, `google-chrome-stable`, `chromium`, `chromium-browser`,
`chrome` and `headless-shell` on the `PATH`.

```sh
$ go run ./remote -start
```

To use a browser that you start yourself, start Google Chrome with a debugging
port:

```sh
$ google-chrome-stable --remote-debugging-port=9222
```

Or start `headless-shell`:

```sh
$ podman run --rm --detach --publish 9222:9222 docker.io/chromedp/headless-shell:latest
```

Then run the program from the root of the repository:

```sh
$ go run ./remote
```

The flag `-url` sets the URL of the browser. The default is
`ws://127.0.0.1:9222`. Do not use it with `-start`.

```sh
$ go run ./remote -url ws://127.0.0.1:9222
```

With a bare address of the debugging port, such as `ws://127.0.0.1:9222` or
`http://127.0.0.1:9222/`, the program asks the port at `/json/version` for the
websocket address of the browser. The program uses any other address as it is.
That is the case of the websocket address of Chrome, such as
`ws://127.0.0.1:9222/devtools/browser/ID`, and of the complete address of a
hosted service, with a path or a query of its own:

```sh
$ go run ./remote -url 'wss://browser.example.com/session/ID?token=TOKEN'
```

Before chromedp v0.24.2, such an address needed the option
`remote.NoModifyURL`, because the allocator sent its query to
`/json/version`. v0.24.2 removed the option, and no address needs it. If a
program uses it, remove it from the call of `remote.NewAllocator`. The program
does not print the address in an error, because the query can hold a token.

The flag `-nav` sets the page to read. The default is the home page of the local
test site. The local site listens on `127.0.0.1` of this computer, so a browser
in a container cannot reach it. Give such a browser a page that it can reach
with this flag. The program then does not start the local site.
