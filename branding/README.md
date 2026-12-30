# House style: Glacier

The style of this Icecast edition. `tokens.css` is the single source for colours, radii and type; the panel and the public pages load it and contain no colours of their own.

**Idea.** An ice core shows history layer by layer. Every mount is a layer in the listener chart, and its thickness is the number of listeners. The logo is three layers of ice, the lowest one lit.

| Name | Light | Dark | Use |
| --- | --- | --- | --- |
| Glacier `--deep` | `#083D4A` | `#041B22` | Menu, public header |
| Meltwater `--melt` | `#0B7285` | `#7FD3DE` | Buttons and links |
| Snow `--panel` | `#E9F4F4` | `#0A323D` | Raised areas |
| Flare `--flare` | `#FF5A36` | `#FF5A36` | Live, and nothing else |
| Ink `--ink` | `#06232B` | `#EAF6F6` | Text |

Rules:

- Flare always means live. Never use it for buttons, warnings or decoration.
- `data-theme` works on any element, so a part of a page can have its own theme (the website player).
- Charts use `--s1` to `--s4` in that order, per mount. The set is checked for colour blindness in both themes. A fifth mount and beyond are grouped as "Other" in `--muted`.
- Good, warning and error always come with text or an icon.
- One typeface: Schibsted Grotesk (SIL Open Font License, `fonts/OFL.txt`). Heavy for figures and headings, regular for text. No proportional tricks: do not switch on tabular figures for running text, they widen the full stops.
- Sentence case, no capitals for labels. Active buttons say what they do.
- Menu on the left. "Powered by RHIS" with the RHIS logo at the bottom right of every page: `logo/rhis-logo.svg` on light, `logo/rhis-logo-wit.svg` on dark. Do not recolour it.

`sketch/sketch.src.html` is the sketch; `python3 sketch/build.py` builds a self-contained copy.
