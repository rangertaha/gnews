# Sphinx configuration for the newspaper documentation.
# Build locally with `make docs` (output in docs/_build/html).

import datetime
import os
import re
import subprocess
import sys

sys.path.insert(0, os.path.dirname(__file__))
import compare_history  # noqa: E402

# Generated from the compare-history branch (see compare_history.py).
compare_history.write(os.path.dirname(__file__))

project = "newspaper"
author = "Rangertaha"
copyright = f"{datetime.date.today().year}, {author}"


def _version() -> str:
    """Latest git tag, or "dev"."""
    try:
        tag = subprocess.check_output(
            ["git", "describe", "--tags", "--abbrev=0"],
            stderr=subprocess.DEVNULL,
            text=True,
        ).strip()
        return re.sub(r"^v", "", tag)
    except Exception:
        return "dev"


release = os.environ.get("READTHEDOCS_VERSION_NAME") or _version()
version = release

extensions = [
    "myst_parser",
    "sphinx.ext.githubpages",
    "sphinx_copybutton",
]

myst_enable_extensions = ["colon_fence", "deflist", "fieldlist", "tasklist"]
myst_heading_anchors = 3

source_suffix = {".md": "markdown"}
master_doc = "index"
exclude_patterns = ["_build", "Thumbs.db", ".DS_Store", "requirements.txt", "compare_history.py"]

html_theme = "sphinx_rtd_theme"
html_title = "newspaper documentation"
html_static_path = ["_static"]
html_theme_options = {
    "navigation_depth": 3,
    "collapse_navigation": False,
}
html_context = {
    "display_github": True,
    "github_user": "rangertaha",
    "github_repo": "newspaper",
    "github_version": "main",
    "conf_py_path": "/docs/",
}

pygments_style = "sphinx"
