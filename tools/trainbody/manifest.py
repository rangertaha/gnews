#!/usr/bin/env python3
"""Builds trainbody's manifest of labelled pages.

  manifest.py OUT --aeb DIR [--dragnet DIR --dragnet-names a.html,b.html] [--fixtures REPO]

--aeb: the ScrapingHub article-extraction-benchmark (ground-truth.json, html/).
--dragnet: seomoz/dragnet_data unpacked (HTML/, Corrected/); only the named
  pages are used, so the pages kept back for evaluation stay unseen.
--fixtures: this repository, for e2e/compare's labelled fixtures.
"""
import argparse, gzip, json, re, sys
from pathlib import Path


def main():
    a = argparse.ArgumentParser()
    a.add_argument("out")
    a.add_argument("--aeb")
    a.add_argument("--dragnet")
    a.add_argument("--dragnet-names", default="")
    a.add_argument("--fixtures")
    a.add_argument("--work", default="/tmp/trainbody-pages")
    o = a.parse_args()
    work = Path(o.work)
    work.mkdir(parents=True, exist_ok=True)
    rows = []
    if o.aeb:
        aeb = Path(o.aeb)
        gt = json.loads((aeb / "ground-truth.json").read_text())
        for k, v in sorted(gt.items()):
            f = work / f"aeb-{k[:16]}.html"
            if not f.exists():
                f.write_bytes(gzip.decompress((aeb / "html" / f"{k}.html.gz").read_bytes()))
            rows.append({"file": str(f), "url": v["url"], "gold": v["articleBody"]})
    if o.dragnet:
        d = Path(o.dragnet)
        for name in filter(None, o.dragnet_names.split(",")):
            gold = (d / "Corrected" / f"{name}.corrected.txt").read_text(errors="replace")
            gold = re.split(r"!@#\$%[$%^&*()]*\s+COMMENTS", gold, maxsplit=1)[0]
            rows.append({"file": str(d / "HTML" / name), "url": f"https://dragnet.example/{name}", "gold": gold})
    if o.fixtures:
        from bs4 import BeautifulSoup
        repo = Path(o.fixtures)
        src = (repo / "e2e/compare/compare_test.go").read_text()
        tdir = repo / "e2e/compare/testdata"
        strlit = r'(?:"((?:[^"\\]|\\.)*)"|`([^`]*)`)'
        body = src.split("var fixtures = []fixture{", 1)[1].split("\n}\n", 1)[0]
        for block in re.split(r"\n\t\{\n", body):
            f = {}
            for key in ("File", "URL", "Gold", "Language"):
                m = re.search(key + r":\s*" + strlit, block)
                if m:
                    f[key] = json.loads(f'"{m.group(1)}"') if m.group(1) is not None else m.group(2)
            if not {"File", "URL", "Gold"} <= f.keys():
                continue
            path = (tdir / f["File"]).resolve()
            soup = BeautifulSoup(path.read_text(errors="replace"), "html.parser")
            gold = "\n\n".join(" ".join(el.get_text().split()) for el in soup.select(f["Gold"]))
            rows.append({"file": str(path), "url": f["URL"], "gold": gold, "lang": f.get("Language", "")})
    with open(o.out, "w") as w:
        for r in rows:
            w.write(json.dumps(r) + "\n")
    print(f"{len(rows)} pages -> {o.out}", file=sys.stderr)


if __name__ == "__main__":
    main()
