// sync.mjs turns the repository's Markdown into the docs site's pages
// (R-3). Each file listed in pages.mjs is written to src/content/docs with
// the front matter Starlight needs: its title from its first heading, a
// description from its first paragraph, and a link to edit it on GitHub.
// Its links are rewritten for the site: a link to another page becomes that
// page's URL, a link to any other file in the repository goes to GitHub,
// and a link to a path that does not exist stops the build. Code blocks and
// code spans are left as they are.
//
// It uses only Node's standard library, so it runs, and its tests run,
// before npm ci: node scripts/sync.mjs, and npm test.

import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { dirname, join, posix } from 'node:path';
import { fileURLToPath } from 'node:url';
import { adrPages, base, branch, pages as listed, repository } from './pages.mjs';

const siteDir = join(dirname(fileURLToPath(import.meta.url)), '..');
export const repoRoot = join(siteDir, '..');
const outDir = join(siteDir, 'src', 'content', 'docs');

// allPages returns every page, the ADRs included, and checks that each
// Markdown file under docs/ has one.
export function allPages(root) {
	const pages = [...listed, ...adrPages(readdirSync(join(root, 'docs', 'adr')))];
	const sources = new Set(pages.map((p) => p.source));
	const missing = markdownFiles(root, 'docs').filter((f) => !sources.has(f));
	if (missing.length > 0) {
		throw new Error(`${missing.join(', ')}: not on the docs site. Add each to site/scripts/pages.mjs.`);
	}
	for (const p of pages) {
		if (!existsSync(join(root, p.source))) {
			throw new Error(`site/scripts/pages.mjs lists ${p.source}, which does not exist.`);
		}
	}
	return pages;
}

function markdownFiles(root, dir) {
	return readdirSync(join(root, dir), { withFileTypes: true }).flatMap((e) => {
		const path = `${dir}/${e.name}`;
		if (e.isDirectory()) return markdownFiles(root, path);
		return e.name.endsWith('.md') ? [path] : [];
	});
}

// pageURL is a page's address on the site, under the base path.
export function pageURL(slug, fragment = '') {
	return (slug === 'index' ? `${base}/` : `${base}/${slug}/`) + fragment;
}

// githubURL is where GitHub shows a file or a directory of the repository.
export function githubURL(path, kind, action = kind === 'dir' ? 'tree' : 'blob') {
	return `${repository}/${action}/${branch}/${path}`;
}

// rewriteTarget maps one link target in source to its address on the site.
// kindOf(path) says whether a repository path is a 'file', a 'dir' or
// missing (null).
export function rewriteTarget(target, source, slugOf, kindOf) {
	if (/^[a-z][a-z0-9+.-]*:/i.test(target) || target.startsWith('#') || target.startsWith('//')) {
		return target;
	}
	const cut = target.search(/[?#]/);
	const rawPath = cut === -1 ? target : target.slice(0, cut);
	const rest = cut === -1 ? '' : target.slice(cut);
	if (rawPath === '') return target;
	const joined = rawPath.startsWith('/') ? rawPath.slice(1) : posix.join(posix.dirname(source), rawPath);
	const path = posix.normalize(decodeURIComponent(joined)).replace(/\/$/, '');
	if (path === '..' || path.startsWith('../')) {
		throw new Error(`${source}: the link ${target} leaves the repository.`);
	}
	if (slugOf.has(path)) {
		return pageURL(slugOf.get(path), rest.startsWith('#') ? rest : '');
	}
	const kind = path === '.' ? 'dir' : kindOf(path);
	if (kind === null) {
		throw new Error(`${source}: the link ${target} points at ${path}, which does not exist.`);
	}
	return githubURL(path === '.' ? '' : path, kind) + rest;
}

const linkTarget = /\]\(\s*(<[^>]*>|[^\s()]+)((?:\s+(?:"[^"]*"|'[^']*'|\([^)]*\)))?\s*)\)/g;

// rewriteText rewrites the inline links in a piece of Markdown text that
// holds no code.
function rewriteText(text, rewrite) {
	return text.replace(linkTarget, (_, target, title) => {
		const bracketed = target.startsWith('<');
		const inner = bracketed ? target.slice(1, -1) : target;
		const out = rewrite(inner);
		return `](${bracketed ? `<${out}>` : out}${title})`;
	});
}

// rewriteLine rewrites the links in one line outside a fenced block,
// leaving its code spans alone.
function rewriteLine(line, rewrite) {
	let out = '';
	let i = 0;
	while (i < line.length) {
		const tick = line.indexOf('`', i);
		if (tick === -1) {
			out += rewriteText(line.slice(i), rewrite);
			break;
		}
		out += rewriteText(line.slice(i, tick), rewrite);
		let run = tick;
		while (line[run] === '`') run++;
		const fence = line.slice(tick, run);
		const close = findRun(line, fence, run);
		if (close === -1) {
			out += line.slice(tick);
			break;
		}
		out += line.slice(tick, close + fence.length);
		i = close + fence.length;
	}
	return out;
}

// findRun finds the next run of exactly as many backticks as fence.
function findRun(line, fence, from) {
	for (let i = line.indexOf(fence, from); i !== -1; i = line.indexOf(fence, i + 1)) {
		if (line[i - 1] !== '`' && line[i + fence.length] !== '`') return i;
	}
	return -1;
}

const fenceOpen = /^ {0,3}(`{3,}|~{3,})\s*([^`\s]*)/;

// transform rewrites a page's Markdown: links outside code, and a note
// before each mermaid diagram, which GitHub draws and the site shows as
// source.
export function transform(markdown, source, slugOf, kindOf) {
	const rewrite = (target) => rewriteTarget(target, source, slugOf, kindOf);
	const lines = markdown.split('\n');
	const out = [];
	let fence = null;
	for (const line of lines) {
		if (fence) {
			out.push(line);
			const m = line.match(/^ {0,3}(`{3,}|~{3,})\s*$/);
			if (m && m[1][0] === fence[0] && m[1].length >= fence.length) fence = null;
			continue;
		}
		const open = line.match(fenceOpen);
		if (open) {
			fence = open[1];
			if (open[2] === 'mermaid') {
				out.push(':::note[Diagram]', `GitHub draws this diagram: [see it in ${source}](${githubURL(source, 'file')}).`, ':::', '');
			}
			out.push(line);
			continue;
		}
		out.push(rewriteLine(line, rewrite));
	}
	return out.join('\n');
}

// plain strips inline Markdown from a line of text.
export function plain(text) {
	return text
		.replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
		.replace(/`+([^`]*)`+/g, '$1')
		.replace(/(\*\*|__)(.*?)\1/g, '$2')
		.replace(/(^|[^*\w])\*([^*\s][^*]*?)\*(?!\*)/g, '$1$2')
		.replace(/(^|\W)_([^_\s][^_]*?)_(?!\w)/g, '$1$2')
		.replace(/\s+/g, ' ')
		.trim();
}

// split takes a page's title, its first heading, and its first paragraph
// out of its Markdown, and returns them with the body that is left.
export function split(markdown, source) {
	const lines = markdown.split('\n');
	let fence = null;
	let h1 = -1;
	for (let i = 0; i < lines.length; i++) {
		const open = lines[i].match(fenceOpen);
		if (fence) {
			if (/^ {0,3}(`{3,}|~{3,})\s*$/.test(lines[i])) fence = null;
		} else if (open) {
			fence = open[1];
		} else if (/^# \S/.test(lines[i])) {
			h1 = i;
			break;
		}
	}
	if (h1 === -1) throw new Error(`${source}: no level-one heading to take the title from.`);
	const title = plain(lines[h1].replace(/^# /, '').replace(/\s+#+\s*$/, ''));
	const before = lines.slice(0, h1);
	const after = lines.slice(h1 + 1);
	let start = 0;
	while (start < after.length && after[start].trim() === '') start++;
	let end = start;
	while (end < after.length && after[end].trim() !== '') end++;
	const first = after.slice(start, end);
	const isParagraph = first.length > 0 && !/^\s*(#{1,6}\s|[|>]|[*+-]\s|\d+[.)]\s|`{3}|~{3}|<)/.test(first[0]);
	return {
		title,
		description: isParagraph ? plain(first.join(' ')) : '',
		head: before,
		firstParagraph: isParagraph ? { start: start, end: end } : null,
		rest: after,
	};
}

function yamlString(s) {
	return JSON.stringify(s);
}

// page builds one page: front matter and body.
export function page(entry, markdown, slugOf, kindOf) {
	const { title, description, head, firstParagraph, rest } = split(markdown, entry.source);
	const generated = head.some((l) => l.startsWith('<!-- Generated'));
	let bodyLines = rest;
	if (entry.hero && firstParagraph) {
		bodyLines = [...rest.slice(0, firstParagraph.start), ...rest.slice(firstParagraph.end)];
	}
	const body = transform([...head, ...bodyLines].join('\n'), entry.source, slugOf, kindOf).replace(/^\n+/, '');
	const fm = ['---', `title: ${yamlString(title)}`];
	if (description) fm.push(`description: ${yamlString(description.length > 300 ? `${description.slice(0, 297).replace(/\s+\S*$/, '')}…` : description)}`);
	fm.push(`editUrl: ${generated ? 'false' : yamlString(githubURL(entry.source, 'file', 'edit'))}`);
	if (entry.order !== undefined || entry.label) {
		fm.push('sidebar:');
		if (entry.label) fm.push(`  label: ${yamlString(entry.label)}`);
		if (entry.order !== undefined) fm.push(`  order: ${entry.order}`);
	}
	if (entry.hero) {
		fm.push(
			'hero:',
			`  tagline: ${yamlString(description)}`,
			'  actions:',
			'    - text: Quick start',
			`      link: ${yamlString('#quick-start')}`,
			'      icon: right-arrow',
			'    - text: Tutorials',
			`      link: ${yamlString(pageURL('tutorials/dotnet-tool'))}`,
			'      variant: minimal',
			'    - text: GitHub',
			`      link: ${yamlString(repository)}`,
			'      icon: external',
			'      variant: minimal',
		);
	}
	fm.push('---', '');
	return `${fm.join('\n')}\n${body.replace(/\n*$/, '\n')}`;
}

function kindIn(root) {
	return (path) => {
		const full = join(root, path);
		if (!existsSync(full)) return null;
		return statSync(full).isDirectory() ? 'dir' : 'file';
	};
}

// sync writes every page to dir, replacing what was there.
export function sync(root = repoRoot, dir = outDir) {
	const pages = allPages(root);
	const slugOf = new Map(pages.map((p) => [p.source, p.slug]));
	const kindOf = kindIn(root);
	rmSync(dir, { recursive: true, force: true });
	for (const entry of pages) {
		// A page with pages under it is its directory's index, so the
		// sidebar groups them.
		const parent = pages.some((p) => p.slug.startsWith(`${entry.slug}/`));
		const file = join(dir, parent ? `${entry.slug}/index.md` : `${entry.slug}.md`);
		mkdirSync(dirname(file), { recursive: true });
		writeFileSync(file, page(entry, readFileSync(join(root, entry.source), 'utf8'), slugOf, kindOf));
	}
	return pages.length;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === process.argv[1]) {
	try {
		console.log(`sync: ${sync()} pages from the repository's Markdown`);
	} catch (err) {
		console.error(`sync: ${err.message}`);
		process.exit(1);
	}
}
