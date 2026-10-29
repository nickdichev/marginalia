# marginalia

Serve markdown docs with highlighted code, [Pele](https://pele.run)-rendered
mermaid, and line-anchored comment threads, on your tailnet.

```sh
nix run github:<you>/marginalia -- docs/plans/*.md        # or a dir, or a list file
nix profile install .#                                    # then just `marginalia ...`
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
- `marginalia comments plan.md` (or the **Copy comments** button) prints open
  threads as `path:line` + quote markdown, ready to hand to an agent.

Dev: `nix develop` (vendors pele.js into `web/lib/`), then `go run . <paths>`.
