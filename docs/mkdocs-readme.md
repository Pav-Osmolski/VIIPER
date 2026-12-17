# Build and preview the documentation

[Documentation index](index.md)

Run commands from the **repository root**, where `mkdocs.yml` is located.
Use a Python virtual environment with `mkdocs-material` and `mike` installed:

```powershell
python -m venv .venv
.\.venv\Scripts\python -m pip install mkdocs-material mike
.\.venv\Scripts\python -m mkdocs serve
```

Open the local address printed by MkDocs. On Linux, use `.venv/bin/python`.

```powershell
.\.venv\Scripts\python -m mkdocs build --strict
```

The generated site is written to `site/`; do not commit it as source. Review
build warnings and check new navigation targets. `docs/` holds the maintained
pages; `mkdocs.yml` controls navigation. Repository-level licenses, source tools
and CHANGELOG.md are linked on GitHub where appropriate.

The Deploy Documentation workflow builds the `latest` alias from `main` and
the `stable` alias from stable version tags. The [site home](https://pav-osmolski.github.io/VIIPER/)
opens `stable`. GitHub Actions publishes the full version archive from `gh-pages`
and refreshes [the latest docs](https://pav-osmolski.github.io/VIIPER/latest/)
when a documentation change lands on `main`.

The site includes the standalone Windows install script and per-version commit
lists. Curated release notes live in [CHANGELOG.md](https://github.com/Pav-Osmolski/VIIPER/blob/main/CHANGELOG.md).
Preview and review documentation changes locally before merging.
