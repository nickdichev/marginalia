# marginalia

> [!WARNING]
> **This is personal, vibecoded software.** It's public only so I can
> `nix run` it across my own machines. It's not supported, may change or break
> without notice, and I'm not taking contributions (issues or PRs). You're
> welcome to fork it and adjust it however you like.

Serve markdown docs with highlighted code, [Pele](https://pele.run)-rendered
mermaid, and line-anchored comment threads, on your tailnet.

![marginalia in light and dark mode: a plan doc with a mermaid diagram and comment threads](docs/screenshot.png)

## How I use it

I point it at plan/design docs an agent wrote, read them on any device on my
tailnet, leave comments inline, then hand the comments back to the agent.

```sh
nix run github:nickdichev/marginalia -- docs/plans/*.md   # or a dir, or a list file
marginalia comments docs/plans/foo.md                     # dump open threads for an agent
```

- A list file can be pasted straight in: `1. Imports: /path/to/plan.md` per line;
  the label before the colon becomes the doc's name in the sidebar.
- `tailscale serve` runs in the foreground on `--ts-port` (default 8443) and is
  removed on exit. `--tailscale=false` to stay local. If serve says access
  denied: `sudo tailscale set --operator=$USER`.
- Comments are stored in `$XDG_DATA_HOME/marginalia/comments/`, keyed by
  absolute path, so checkouts stay clean. Tailnet users are named from
  `Tailscale-User-Name`.
- Select text, or hover a block and click **+**, to comment. Files reload live.
- `marginalia comments` (or the **Copy comments** button) prints open threads
  as `path:line` + quote markdown.
- **Delete** on a doc, or **Select** on the index (shift-click for ranges),
  removes the `.md` files from disk along with their comments. It asks to
  confirm first, and it can't be undone.

## Configuration

There's no config file; everything is a flag. Flags can go before or after the
paths.

| Command | Flag | Default | |
|---|---|---|---|
| `serve` (default) | `--port` | `7717` | local HTTP port |
| | `--addr` | `127.0.0.1` | bind address |
| | `--tailscale` | `true` | run `tailscale serve` for the tailnet |
| | `--ts-port` | `8443` | tailnet HTTPS port |
| | `--author` | `$USER` | name on comments made locally (not via tailnet) |
| | `--data` | `$XDG_DATA_HOME/marginalia` | comment store |
| `comments` | `--all` | `false` | include resolved threads |
| | `--data` | same as above | comment store |

With no paths, `serve` uses the current directory.

## Architecture

```mermaid
flowchart LR
  subgraph disk
    md[markdown files]
    store[(comments/*.json)]
  end
  subgraph marginalia [marginalia - one Go binary]
    lib[Library<br/>scan + poll 700ms]
    render[Render<br/>goldmark + chroma]
    api[HTTP API + SSE]
  end
  ts[tailscale serve] -->|HTTPS + user headers| api
  browser[browser<br/>app.js + pele] --> ts
  browser -. local .-> api
  md --> lib --> render --> api
  api <--> store
```

- **Library** expands paths, directories (recursive) and list files into a doc
  set, and rescans every 700ms. Changes go to browsers over SSE (`/api/events`),
  so docs and comments update live.
- **Render** runs on the server: goldmark (GFM) with chroma highlighting and a
  small frontmatter reader. It tags every block with its source line
  (`data-line`), which is what comments attach to. It also rewrites links
  between served docs, and serves relative images via `/f/{id}/...`. Mermaid
  blocks are left as source.
- **Frontend** is plain HTML/CSS/JS embedded in the binary. It renders mermaid
  in the browser with [Pele](https://pele.run), and handles selection-to-comment,
  threads, the TOC and theme.
- **Store** writes one JSON file per doc, named after a hash of its absolute
  path, outside the repo. A thread has a line range, the quoted text, a resolved
  flag and comments.
- **Tailscale**: the server only listens on localhost. `tailscale serve` runs as
  a child process and proxies the tailnet to it; it's removed when marginalia
  exits. The comment author comes from the `Tailscale-User-Name` header.

## Directory structure

```
main.go         CLI: serve / comments subcommands, flags
library.go      doc discovery: files, dirs, list files; change detection
render.go       markdown → HTML, line anchors, link rewriting, chroma
server.go       HTTP routes, JSON API, SSE live reload
store.go        comment threads on disk, markdown export
tailscale.go    runs `tailscale serve` as a child process
web/            embedded frontend (index.html, app.js, app.css)
web/lib/        pele.js, vendored by Nix at build time (gitignored)
docs/           README screenshot
flake.nix       package, app and dev shell
```

## Development

```sh
nix develop          # Go toolchain; vendors pele.js into web/lib/
go run . <paths>     # or: nix build && ./result/bin/marginalia <paths>
```

If Go dependencies change, update `vendorHash` in `flake.nix`.

## License

[MIT](LICENSE)
