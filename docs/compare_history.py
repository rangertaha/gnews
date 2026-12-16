"""Render the newspaper4k comparison history (one run per release) as a docs page.

The compare workflow commits one ``history/<date>.json`` summary and one
``history/<date>.md`` report per run to the ``compare-history`` branch. The
docs build checks that branch out and points ``COMPARE_HISTORY_DIR`` at its
``history`` folder; without it the page says where the history lives.
"""

import json
import os
from pathlib import Path

REPORTS = "https://github.com/rangertaha/newspaper/blob/compare-history/history"

HEADER = """# Benchmark history

Every week a scheduled workflow runs `make compare-live` against fresh Google
News articles and the offline fixtures, and keeps the result here, newest first.
How the numbers are measured is described in [benchmarks](benchmarks.md). Live
pages differ from week to week, so compare the two tools within a row rather
than one row with another.

"""


def render(history_dir: str | None) -> str:
    runs = []
    if history_dir and Path(history_dir).is_dir():
        for f in sorted(Path(history_dir).glob("*.json"), reverse=True):
            try:
                runs.append((f.stem, json.loads(f.read_text())))
            except (OSError, ValueError):
                continue
    if not runs:
        return HEADER + (
            "No runs are included in this build. The reports are on the "
            f"[compare-history branch]({REPORTS})."
        ) + "\n"

    rows = [
        "| week | live pages extracted (go / py) | fixture text F1 (go / py) "
        "| live time per page (go / py) | text agreement | newspaper4k | report |",
        "|---|---|---|---|---|---|---|",
    ]
    for stem, r in runs:
        g, p = r["tools"]["go"], r["tools"]["py"]
        rows.append(
            f"| {r['date'][:10]} "
            f"| {g['live_ok']} / {p['live_ok']} of {r['live']} "
            f"| {g['fixture_f1']:.3f} / {p['fixture_f1']:.3f} "
            f"| {g['live_mean_ms']} / {p['live_mean_ms']} ms "
            f"| {r['text_agreement']:.2f} "
            f"| {r['newspaper4k']} "
            f"| [report]({REPORTS}/{stem}.md) |"
        )
    return HEADER + "\n".join(rows) + "\n"


def write(docs_dir: str) -> None:
    """Write user_guide/benchmark_history.md, leaving it alone if unchanged."""
    out = Path(docs_dir) / "user_guide" / "benchmark_history.md"
    text = render(os.environ.get("COMPARE_HISTORY_DIR"))
    if not out.exists() or out.read_text() != text:
        out.write_text(text)
