"""The site's privacy policy and terms (site.toml generate): PRIVACY.md and TERMS.md as reading pages, at the
addresses Google's OAuth consent screen links to (privacy.html, terms.html)."""
import os


def pages(root, b, meta):
    out = {}
    for src, dst in (("PRIVACY.md", "privacy.html"), ("TERMS.md", "terms.html")):
        md = open(os.path.join(root, src), encoding="utf-8").read()
        title, _, body = md.partition("\n")
        out[dst] = b.page(meta, title.lstrip("# ").strip(), b.markdown(body)).encode()
    return out
