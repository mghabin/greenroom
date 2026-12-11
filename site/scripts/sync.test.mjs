// Tests for sync.mjs; npm test runs them.

import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { allPages, page, plain, repoRoot, rewriteTarget, split, sync, transform } from './sync.mjs';

const slugOf = new Map([
	['README.md', 'index'],
	['docs/reference/checks.md', 'reference/checks'],
	['docs/tutorials/dotnet-tool.md', 'tutorials/dotnet-tool'],
]);
const files = new Set(['docs/DESIGN.md', 'samples/dotnet-tool/Program.cs', 'LICENSE']);
const dirs = new Set(['samples/dotnet-tool', 'docs']);
const kindOf = (p) => (files.has(p) ? 'file' : dirs.has(p) ? 'dir' : null);
const rewrite = (target, source = 'docs/tutorials/dotnet-tool.md') => rewriteTarget(target, source, slugOf, kindOf);

test('a link to another page becomes its URL on the site, with its anchor', () => {
	assert.equal(rewrite('../reference/checks.md'), '/greenroom/reference/checks/');
	assert.equal(rewrite('../reference/checks.md#sec-01'), '/greenroom/reference/checks/#sec-01');
	assert.equal(rewrite('../../README.md#quick-start'), '/greenroom/#quick-start');
	assert.equal(rewrite('docs/reference/checks.md', 'README.md'), '/greenroom/reference/checks/');
});

test('a link to any other file or directory goes to GitHub', () => {
	assert.equal(rewrite('../../samples/dotnet-tool/Program.cs'), 'https://github.com/mghabin/greenroom/blob/main/samples/dotnet-tool/Program.cs');
	assert.equal(rewrite('../../samples/dotnet-tool/'), 'https://github.com/mghabin/greenroom/tree/main/samples/dotnet-tool');
	assert.equal(rewrite('../DESIGN.md#14-ci-and-releases'), 'https://github.com/mghabin/greenroom/blob/main/docs/DESIGN.md#14-ci-and-releases');
	assert.equal(rewrite('/LICENSE'), 'https://github.com/mghabin/greenroom/blob/main/LICENSE');
});

test('external links and anchors stay as they are', () => {
	for (const t of ['https://example.com/x.md', 'mailto:a@example.org', '#install', '//cdn.example.org/x']) {
		assert.equal(rewrite(t), t);
	}
});

test('a link to a path that does not exist, or outside the repository, stops the build', () => {
	assert.throws(() => rewrite('../missing.md'), /docs\/missing\.md, which does not exist/);
	assert.throws(() => rewrite('../../../elsewhere.md'), /leaves the repository/);
});

test('code spans and fenced blocks keep their links as written', () => {
	const md = [
		'See [checks](../reference/checks.md) and `[x](../missing.md)`.',
		'``[y](../missing.md)`` then [z](../../LICENSE "Licence").',
		'```md',
		'[in a fence](../missing.md)',
		'```',
		'[after](<../reference/checks.md>)',
	].join('\n');
	const out = transform(md, 'docs/tutorials/dotnet-tool.md', slugOf, kindOf).split('\n');
	assert.equal(out[0], 'See [checks](/greenroom/reference/checks/) and `[x](../missing.md)`.');
	assert.equal(out[1], '``[y](../missing.md)`` then [z](https://github.com/mghabin/greenroom/blob/main/LICENSE "Licence").');
	assert.equal(out[3], '[in a fence](../missing.md)');
	assert.equal(out[5], '[after](</greenroom/reference/checks/>)');
});

test('a mermaid diagram gets a note pointing at GitHub, which draws it', () => {
	const out = transform('```mermaid\ngraph LR\n```', 'docs/DESIGN.md', slugOf, kindOf);
	assert.match(out, /^:::note\[Diagram\]\nGitHub draws this diagram: \[see it in docs\/DESIGN\.md\]\(https:\/\/github\.com\/mghabin\/greenroom\/blob\/main\/docs\/DESIGN\.md\)\.\n:::\n\n```mermaid/);
});

test('the title comes from the first heading and the description from the first paragraph', () => {
	const s = split('<!-- Generated from x. -->\n\n# The `greenroom` CLI\n\n**Bold** and [a link](x.md) and `code`.\nSecond line.\n\n## Next', 'x.md');
	assert.equal(s.title, 'The greenroom CLI');
	assert.equal(s.description, 'Bold and a link and code. Second line.');
	assert.deepEqual(s.head, ['<!-- Generated from x. -->', '']);
	assert.equal(split('# T\n\n- a list\n', 'x.md').description, '');
	assert.equal(split('# T\n\n| a | b |\n', 'x.md').description, '');
	assert.throws(() => split('no heading', 'x.md'), /no level-one heading/);
	assert.equal(split('```\n# not a heading\n```\n# Real\n', 'x.md').title, 'Real');
});

test('plain text keeps words with underscores and asterisks inside them', () => {
	assert.equal(plain('Use *client_id* and **2 * 3**, `a_b`'), 'Use client_id and 2 * 3, a_b');
});

test('a generated page has no edit link; a written one links to its source', () => {
	const generated = page({ source: 'docs/reference/checks.md', slug: 'reference/checks', order: 3 }, '<!-- Generated from y. -->\n\n# Checks\n\nText.\n', slugOf, kindOf);
	assert.match(generated, /^---\ntitle: "Checks"\ndescription: "Text."\neditUrl: false\nsidebar:\n {2}order: 3\n---\n/);
	const written = page({ source: 'docs/tutorials/dotnet-tool.md', slug: 'tutorials/dotnet-tool', label: 'Short' }, '# Long title\n\nText.\n', slugOf, kindOf);
	assert.match(written, /editUrl: "https:\/\/github\.com\/mghabin\/greenroom\/edit\/main\/docs\/tutorials\/dotnet-tool\.md"\nsidebar:\n {2}label: "Short"\n/);
});

test('the home page puts its first paragraph in the hero', () => {
	const out = page({ source: 'README.md', slug: 'index', hero: true }, '# Greenroom\n\n**A mock LMS.** Fast.\n\n## Quick start\n', slugOf, kindOf);
	assert.match(out, /hero:\n {2}tagline: "A mock LMS\. Fast\."/);
	assert.match(out, /---\n\n## Quick start\n$/);
});

test('every Markdown file under docs/ is on the site', () => {
	const root = mkdtempSync(join(tmpdir(), 'site-'));
	mkdirSync(join(root, 'docs', 'adr'), { recursive: true });
	writeFileSync(join(root, 'docs', 'adr', '001-one.md'), '# ADR-001: One\n');
	writeFileSync(join(root, 'docs', 'stray.md'), '# Stray\n');
	assert.throws(() => allPages(root), /docs\/stray\.md: not on the docs site/);
});

test('the repository syncs: every page, every link resolved', () => {
	const out = mkdtempSync(join(tmpdir(), 'pages-'));
	const count = sync(repoRoot, out);
	assert.ok(count >= 20, `only ${count} pages`);
	const home = readFileSync(join(out, 'index.md'), 'utf8');
	assert.match(home, /^---\ntitle: "Greenroom"\n/);
	// The README's first paragraph is the hero's tagline, so a badge goes after it.
	assert.match(home, /\nhero:\n {2}tagline: "A mock LMS for testing LTI® 1\.3 tools\. /);
	assert.ok(readFileSync(join(out, 'explanation', 'adr', 'index.md'), 'utf8').includes('label: "All decisions"'));
});
