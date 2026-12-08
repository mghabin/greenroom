# Greenroom's documentation site

The site at <https://mghabin.github.io/greenroom/> (R-3). Its pages are the repository's own Markdown: `docs/`, the README and the project files. They read the same on GitHub, and nothing is written twice.

```sh
cd site
npm ci
npm run dev      # http://localhost:4321/greenroom/
npm run build    # into dist/; stops on a broken link or anchor
npm test         # tests for the page generator
```

- `scripts/pages.mjs` lists every page and the file it comes from. A new Markdown file under `docs/` must be added there, or the build stops.
- `scripts/sync.mjs` writes the pages into `src/content/docs`, which is not committed. Each page gets its title from its first heading, its description from its first paragraph, and a link to edit its source. Links are rewritten for the site: to another page, its URL; to any other file, GitHub. A link to a path that does not exist stops it.
- When the site builds, [starlight-links-validator](https://github.com/HiDeoo/starlight-links-validator) checks every link and anchor between pages.
- Astro installs sharp to optimise images, and the sharp packages that carry libvips are under LGPL-3.0-or-later. They run only while the site builds and are never part of the site or a release; dependency review allows them by name (DESIGN §15).

CI builds the site on every push and publishes it to GitHub Pages from `main`.
