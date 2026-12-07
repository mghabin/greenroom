# Security policy

Greenroom is a test tool that signs tokens and runs attack checks, so we take its own security seriously.

## Reporting a vulnerability

Please **do not open a public issue**. Report it privately at https://github.com/mghabin/greenroom/security/advisories/new, GitHub's private vulnerability reporting: the **Security** tab, then **Report a vulnerability**.

We acknowledge reports within 7 days and aim to ship a fix or mitigation within 30 days for high-severity issues.

## Disclosure

We disclose in coordination with the reporter. Once a fix is released, we publish a GitHub security advisory that describes the vulnerability, the affected and fixed versions, and credits the reporter unless they prefer otherwise. Please give us the time above before disclosing it yourself.

## Scope

In scope: anything that lets Greenroom be reached or abused beyond its intended local use, for example bypassing the Host allow list, leaking signing keys, signing content for audiences other than registered tools, or reaching hosts outside the scenario.

Out of scope: findings that need the user to deliberately expose Greenroom to an untrusted network with `--addr` and `--allow-host`.

## Supported versions

Until v1.0, only the latest release gets security fixes.
