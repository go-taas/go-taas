# Architecture diagrams

`architecture-en.png` and `architecture-zh.png` are the platform architecture
diagrams embedded in the root `README.md` / `README.zh-cn.md`.

- `architecture-*.svg` — the rendered source (editable directly).
- `generate.py` — regenerates both SVGs and PNGs (requires `cairosvg`):

  ```bash
  python3 assets/architecture/generate.py     # writes SVG + PNG next to it
  ```

The diagram is a hand-authored flat-icon style SVG: five layers (access,
north-south ingress, control plane, data plane, middleware & storage and
platform dependencies), with the 26 in-process modules grouped by domain
inside the `TaaS Server` box.

## Copies in the site

The docs site is deployed with `site/` as its web root, so the same PNGs are
also published from `site/assets/architecture/`. When a diagram changes, update
both copies:

```bash
cp assets/architecture/architecture-*.png site/assets/architecture/
```
