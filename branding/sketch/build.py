"""Inline tokens, font and logos into one self-contained sketch.html."""
import base64, pathlib
b = pathlib.Path(__file__).resolve().parent.parent
f = base64.b64encode((b/'fonts/schibsted-grotesk-latin-wght-normal.woff2').read_bytes()).decode()
css = (b/'tokens.css').read_text().replace('fonts/schibsted-grotesk-latin-wght-normal.woff2', 'data:font/woff2;base64,'+f)
h = (b/'sketch/sketch.src.html').read_text().replace('/*TOKENS*/', css)
h = h.replace('<!--LOGOW-->', (b/'logo/rhis-logo-wit.svg').read_text()).replace('<!--LOGO-->', (b/'logo/rhis-logo.svg').read_text())
(b/'sketch/sketch.html').write_text(h)
