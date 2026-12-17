// Every page of the docs site and the Markdown file it comes from (R-3).
// The repository's Markdown stays the one source, readable on GitHub;
// sync.mjs turns each file into a page. A Markdown file under docs/ that is
// not listed here, and is not an ADR, fails the build, so no page goes
// missing from the site. Within a section, order sets the sidebar order.

export const repository = 'https://github.com/mghabin/greenroom';
export const branch = 'main';
export const site = 'https://mghabin.github.io';
export const base = '/greenroom';

export const pages = [
	{ source: 'README.md', slug: 'index', hero: true },

	{ source: 'docs/tutorials/dotnet-tool.md', slug: 'tutorials/dotnet-tool', order: 1 },
	{ source: 'docs/tutorials/python-tool.md', slug: 'tutorials/python-tool', order: 2 },

	{ source: 'docs/how-to/connect-your-own-tool.md', slug: 'how-to/connect-your-own-tool', order: 1 },
	{ source: 'docs/how-to/use-with-ai-agents.md', slug: 'how-to/use-with-ai-agents', order: 2 },

	{ source: 'docs/reference/commands.md', slug: 'reference/commands', order: 1 },
	{ source: 'docs/reference/scenario.md', slug: 'reference/scenario', order: 2 },
	{ source: 'docs/reference/checks.md', slug: 'reference/checks', order: 3 },
	{ source: 'docs/reference/mcp.md', slug: 'reference/mcp', order: 4 },

	{ source: 'docs/DESIGN.md', slug: 'explanation/design', order: 1, label: 'Design' },
	{ source: 'docs/adr/README.md', slug: 'explanation/adr', order: 0, label: 'All decisions' },
	// Each docs/adr/NNN-name.md becomes explanation/adr/NNN-name; see adrPages.

	{ source: 'docs/REQUIREMENTS.md', slug: 'project/requirements', order: 1, label: 'Requirements' },
	{ source: 'CHANGELOG.md', slug: 'project/changelog', order: 2 },
	{ source: 'CONTRIBUTING.md', slug: 'project/contributing', order: 3, label: 'Contributing' },
	{ source: 'SECURITY.md', slug: 'project/security', order: 4, label: 'Security policy' },
	{ source: 'CODE_OF_CONDUCT.md', slug: 'project/code-of-conduct', order: 5, label: 'Code of conduct' },
];

// adrPages lists the architecture decision records found in docs/adr.
export function adrPages(files) {
	return files
		.filter((f) => /^\d{3}-[a-z0-9-]+\.md$/.test(f))
		.sort()
		.map((f) => ({
			source: `docs/adr/${f}`,
			slug: `explanation/adr/${f.replace(/\.md$/, '')}`,
			order: Number(f.slice(0, 3)),
		}));
}
