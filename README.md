# marginalia

> [!WARNING]
> **This is personal, vibecoded software.** It's public only so I can
> `nix run` it across my own machines. It's not supported, may change or break
> without notice, and I'm not taking contributions (issues or PRs). You're
> welcome to fork it and adjust it however you like.

Serve markdown docs with highlighted code, [Pele](https://pele.run)-rendered
mermaid, and line-anchored comment threads, on your tailnet.

![marginalia showing a plan doc with a mermaid diagram and comment threads](docs/screenshot-light.png)

<details>
<summary>Dark mode</summary>

![marginalia in dark mode with highlighted code and comment threads](docs/screenshot-dark.png)

</details>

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

Dev: `nix develop` (vendors pele.js into `web/lib/`), then `go run . <paths>`.
