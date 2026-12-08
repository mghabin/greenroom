// @ts-check
// Greenroom's documentation site (R-3). npm run build writes the pages from
// the repository's Markdown (scripts/sync.mjs), builds them with Astro
// Starlight, and checks every link and anchor between them. CI builds it on
// every push and publishes it to GitHub Pages from main.
import starlight from '@astrojs/starlight';
import { defineConfig, passthroughImageService } from 'astro/config';
import starlightLinksValidator from 'starlight-links-validator';
import { base, repository, site } from './scripts/pages.mjs';

export default defineConfig({
	site,
	base,
	trailingSlash: 'always',
	// The site has no images to optimise, so Astro needs no image library:
	// see no-sharp/.
	image: { service: passthroughImageService() },
	integrations: [
		starlight({
			title: 'Greenroom',
			description:
				'A mock LMS for testing LTI® 1.3 tools: launch your tool, see every step of the exchange, and run security checks in CI or from a coding agent.',
			social: [{ icon: 'github', label: 'GitHub', href: repository }],
			customCss: ['./src/styles/theme.css'],
			sidebar: [
				{ label: 'Tutorials', items: [{ autogenerate: { directory: 'tutorials' } }] },
				{ label: 'How-to guides', items: [{ autogenerate: { directory: 'how-to' } }] },
				{ label: 'Reference', items: [{ autogenerate: { directory: 'reference' } }] },
				{
					label: 'Explanation',
					items: [
						'explanation/design',
						{ label: 'Decisions', collapsed: true, items: [{ autogenerate: { directory: 'explanation/adr' } }] },
					],
				},
				{ label: 'Project', items: [{ autogenerate: { directory: 'project' } }] },
			],
			plugins: [starlightLinksValidator()],
		}),
	],
});
