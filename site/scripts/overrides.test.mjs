// Tests for package.json's overrides; npm test runs them.
//
// An override replaces the version of a dependency that the packages asking
// for it name, to take a security fix they have not adopted yet. One that is
// no longer needed hides what the packages really ask for, so these tests
// fail as soon as every package asking for an overridden dependency asks for
// the override's version or later: remove the override then.
//
// css-what ^8.1.0: 8.1.0 is the first release without GHSA-4x64-245j-54h4.
// svgo 4.1.0, which Astro loads, and its css-select 6.0.0 still ask for
// ^7.0.0. Astro runs svgo only when a site turns on its SVG optimiser, which
// this one does not, but the fix costs nothing and keeps the alert list clear.

import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const read = (name) => JSON.parse(readFileSync(new URL(`../${name}`, import.meta.url), 'utf8'));
const overrides = Object.entries(read('package.json').overrides ?? {});
const { packages } = read('package-lock.json');

// The lowest version a caret range such as ^7.0.0 accepts, as [major, minor, patch].
const floor = (range) => {
	const m = /^\^(\d+)\.(\d+)\.(\d+)$/.exec(range);
	assert.ok(m, `${range} is not a caret range such as ^1.2.3: check this override by hand`);
	return m.slice(1).map(Number);
};
const compare = (a, b) => a[0] - b[0] || a[1] - b[1] || a[2] - b[2];
const accepts = (range, version) => {
	const low = floor(range);
	const v = version.split('.').map(Number);
	return v[0] === low[0] && compare(v, low) >= 0;
};

// Every package in the lock file that asks for name, with the range it asks for.
const requests = (name) =>
	Object.entries(packages)
		.filter(([location]) => location !== '')
		.flatMap(([location, meta]) =>
			['dependencies', 'optionalDependencies', 'peerDependencies']
				.map((kind) => meta[kind]?.[name])
				.filter(Boolean)
				.map((range) => ({ requester: location.replace(/^.*node_modules\//, ''), range })),
		);

test('each override is a caret range for one dependency', () => {
	for (const [name, range] of overrides) {
		assert.equal(typeof range, 'string', `${name}: only flat overrides are read here`);
		floor(range);
	}
});

test('the lock file installs the overridden version', () => {
	for (const [name, range] of overrides) {
		const installed = Object.entries(packages).filter(([location]) => location.endsWith(`node_modules/${name}`));
		assert.ok(installed.length > 0, `${name} is not in package-lock.json: remove its override`);
		for (const [location, { version }] of installed) {
			assert.ok(accepts(range, version), `${location} is ${version}, outside the override's ${range}`);
		}
	}
});

test('each override is still needed', () => {
	for (const [name, range] of overrides) {
		const asks = requests(name);
		assert.ok(asks.length > 0, `nothing asks for ${name} any more: remove its override`);
		const older = asks.filter((a) => compare(floor(a.range), floor(range)) < 0);
		const all = asks.map((a) => `${a.requester} ${a.range}`).join(', ');
		assert.ok(older.length > 0, `every package asking for ${name} now asks for ${range} or later (${all}): remove its override`);
	}
});
