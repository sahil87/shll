/**
 * lib.mjs — pure, zero-dependency Node 22 logic for publishing https://shll.ai
 * from shllai/shll-cli via GitHub Pages.
 *
 * Keeps all validation, manifest assembly, redirect-map normalization, fallback
 * synthesis, and HTML/text rendering free of disk and network I/O so
 * `node --test site/build.test.mjs` can exercise every contract hermetically.
 */

export const MANIFEST_SCHEMA = 1;
export const MAP_SCHEMA = 1;
export const NOTIFY_VALUES = ['never', 'patch', 'minor'];

export const SHLL_AI_ORIGIN = 'https://shll.ai';
export const HEXOKIT_ORIGIN = 'https://hexokit.com';
export const GITHUB_API_ORIGIN = 'https://api.github.com';
export const GITHUB_OWNER = 'shllai';

/**
 * Paths owned and emitted locally by shllai/shll-cli. These MUST NEVER be fetched
 * from hexokit.com (even if upstream lists them in `map.keep`).
 */
export const LOCAL_OWNED_PATHS = ['/install', '/link', '/versions.json'];

/** Best-effort file-like agent endpoints copied from hexokit.com when available. */
export const AGENT_ENDPOINTS = ['/llms.txt', '/llms-full.txt'];

export const CNAME = 'shll.ai';
export const FETCH_TIMEOUT_MS = 20_000;
export const SECURITY_EXPIRY_MONTHS = 6;
export const ROBOTS_TXT = 'User-agent: *\nAllow: /\n';

/**
 * Canonical fallback rewrite rules ported from hexokit-website's
 * `shll-ai-redirects.ts`. Used when hexokit.com/shll-ai-redirects.json is
 * unreachable or invalid so an upstream hiccup never blocks publishing fresh
 * versions.json, install, or link.
 */
export const DEFAULT_REDIRECT_RULES = [
  ['^/tools/?$', '/toolkit/'],
  ['^/(?:tools/)?run-kit/overview/?$', '/docs/'],
  ['^/(?:tools/)?run-kit(/.*)?$', '/docs$1'],
  ['^/tools/hexokit/overview/?$', '/docs/'],
  ['^/tools/hexokit(/.*)?$', '/docs$1'],
  ['^/tools/([^/]+)/overview/?$', '/$1/'],
  ['^/tools/([^/]+)(/.*)?$', '/$1$2'],
  ['^/getting-started/overview/?$', '/toolkit/'],
  ['^/getting-started(/.*)?$', '/toolkit$1'],
  ['^(/.*)$', '$1'],
];

const POLICY_ENTRY_KEYS = new Set(['notify', 'formula', 'envelope']);
const SLUG_RE = /^[a-z0-9][a-z0-9._-]*$/;
const SEMVER_RE = /^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;
const TMUX_VER_RE = /^\d+\.\d+[a-z]?(?:-hk\d+)?$/;

function isPlainObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

/**
 * Strict-validate parsed `versions-policy.json` (fail-closed).
 * Mirrors hexokit-website's `VersionsPolicySchema`: unknown keys or invalid
 * `notify` thresholds throw immediately.
 */
export function validatePolicy(raw) {
  if (!isPlainObject(raw) || Object.keys(raw).length === 0) {
    throw new Error('versions-policy.json: must be a non-empty JSON object');
  }
  const policy = {};
  for (const [slug, entry] of Object.entries(raw)) {
    if (!SLUG_RE.test(slug)) {
      throw new Error(`versions-policy.json: invalid tool slug ${JSON.stringify(slug)}`);
    }
    if (!isPlainObject(entry)) {
      throw new Error(`versions-policy.json: entry '${slug}' must be an object`);
    }
    for (const key of Object.keys(entry)) {
      if (!POLICY_ENTRY_KEYS.has(key)) {
        throw new Error(`versions-policy.json: entry '${slug}' has unknown key '${key}'`);
      }
    }
    if (!NOTIFY_VALUES.includes(entry.notify)) {
      throw new Error(
        `versions-policy.json: entry '${slug}' notify must be one of ${NOTIFY_VALUES.join(', ')}, got ${JSON.stringify(entry.notify)}`,
      );
    }
    if (entry.formula !== undefined && (typeof entry.formula !== 'string' || entry.formula.length === 0)) {
      throw new Error(`versions-policy.json: entry '${slug}' formula must be a non-empty string`);
    }
    if (entry.envelope !== undefined && (typeof entry.envelope !== 'string' || !SLUG_RE.test(entry.envelope))) {
      throw new Error(`versions-policy.json: entry '${slug}' envelope must be a valid repo slug`);
    }
    policy[slug] = { ...entry };
  }
  return policy;
}

/** Return the deduplicated list of GitHub repository names referenced by `policy`. */
export function uniqueReposFromPolicy(policy) {
  const seen = new Set();
  for (const [slug, entry] of Object.entries(policy)) {
    seen.add(entry.envelope ?? slug);
  }
  return [...seen];
}

/** Strip a single leading `v` from a release tag (idempotent). */
export function stripVersionPrefix(tag) {
  if (typeof tag !== 'string') return '';
  return tag.startsWith('v') ? tag.slice(1) : tag;
}

/** Return true iff `version` is a bare semver string (no leading `v`). */
export function isValidSemver(version) {
  return typeof version === 'string' && SEMVER_RE.test(version);
}

/** Return true iff `version` is a bare tmux release version (e.g. `3.8a-hk3`, `3.8a`). */
export function isValidTmuxVersion(version) {
  return typeof version === 'string' && TMUX_VER_RE.test(version);
}

/** Return true iff `version` is valid for `slug` in schema-1 `versions.json`. */
export function isValidManifestVersion(version, slug) {
  if (isValidSemver(version)) return true;
  return slug === 'tmux' && isValidTmuxVersion(version);
}

/**
 * Assemble schema-1 `versions.json` from validated `policy` and a map of
 * `{ [repo]: rawTagOrVersion }`. Fails closed if any repo is missing or
 * produces an invalid version.
 */
export function buildVersionsManifest(policy, latestByRepo, now = new Date()) {
  const tools = {};
  for (const [slug, entry] of Object.entries(policy)) {
    const repo = entry.envelope ?? slug;
    const rawTag = latestByRepo[repo];
    if (typeof rawTag !== 'string' || rawTag.trim() === '') {
      throw new Error(`versions manifest: missing latest release version for repo '${repo}' (tool '${slug}')`);
    }
    const latest = stripVersionPrefix(rawTag.trim());
    if (!isValidManifestVersion(latest, slug)) {
      throw new Error(
        `versions manifest: invalid semver for repo '${repo}' (tool '${slug}'): ${JSON.stringify(rawTag)}`,
      );
    }
    tools[slug] = {
      latest,
      notify: entry.notify,
      formula: entry.formula ?? slug,
    };
  }
  return {
    schema: MANIFEST_SCHEMA,
    generated_at: now.toISOString().replace(/\.\d{3}Z$/, 'Z'),
    tools,
  };
}

/**
 * Fail-closed check for locally emitted POSIX shell scripts (`install`, `link`):
 * non-empty, starts with `#!/bin/sh`, and last non-empty line is `main "$@"`.
 */
export function validateLocalScript(name, text) {
  if (typeof text !== 'string' || text.length === 0) {
    throw new Error(`local script ${name}: file is empty`);
  }
  if (!text.startsWith('#!/bin/sh\n') && !text.startsWith('#!/bin/sh\r\n')) {
    throw new Error(`local script ${name}: must begin with '#!/bin/sh'`);
  }
  const lines = text.split(/\r?\n/);
  let lastNonEmpty = '';
  for (let i = lines.length - 1; i >= 0; i -= 1) {
    if (lines[i].trim() !== '') {
      lastNonEmpty = lines[i];
      break;
    }
  }
  if (lastNonEmpty !== 'main "$@"') {
    throw new Error(`local script ${name}: last non-empty line must be 'main "$@"', got ${JSON.stringify(lastNonEmpty)}`);
  }
}

/**
 * Canonicalize a URL path: collapse duplicate slashes, ensure leading slash,
 * keep trailing slash on page-like paths (`/` stays `/`), and keep file-like
 * paths (dot in last segment) bare.
 */
export function canonicalPath(pathname) {
  let p = pathname.replace(/\/{2,}/g, '/');
  if (!p.startsWith('/')) p = `/${p}`;
  p = p.replace(/\/+$/, '');
  if (p === '') return '/';
  const last = p.split('/').pop() ?? '';
  return last.includes('.') ? p : `${p}/`;
}

/** Apply the first matching `[regexSource, replacement]` rule to `pathname`. */
export function applyRules(rules, pathname) {
  const request = canonicalPath(pathname);
  for (const [source, replacement] of rules) {
    const re = new RegExp(source);
    if (re.test(request)) return canonicalPath(request.replace(re, replacement));
  }
  return request;
}

/** Return true iff `pathname`'s last segment contains a dot (file-like path). */
export function isFileLike(pathname) {
  const last = pathname.split('/').pop() ?? '';
  return last.includes('.');
}

const OWNED_SET = new Set(LOCAL_OWNED_PATHS.flatMap((p) => [p, canonicalPath(p)]));

/** Return true iff `pathname` collides with a locally owned shll.ai endpoint. */
export function isLocallyOwned(pathname) {
  return OWNED_SET.has(pathname) || OWNED_SET.has(canonicalPath(pathname));
}

/** HTML-escape text for attribute and body contexts. */
export function escapeHtml(text) {
  return text
    .replaceAll('&', '&amp;')
    .replaceAll('<', '&lt;')
    .replaceAll('>', '&gt;')
    .replaceAll('"', '&quot;');
}

function validateMapHeader(map) {
  if (!isPlainObject(map)) {
    throw new Error('redirect map: not a JSON object');
  }
  if (map.schema !== MAP_SCHEMA) {
    throw new Error(`redirect map: schema must be ${MAP_SCHEMA}, got ${JSON.stringify(map.schema)}`);
  }
  if (map.from !== SHLL_AI_ORIGIN) {
    throw new Error(`redirect map: from must be '${SHLL_AI_ORIGIN}', got ${JSON.stringify(map.from)}`);
  }
  let toUrl;
  try {
    toUrl = new URL(map.to);
  } catch {
    throw new Error(`redirect map: to is not a valid URL: ${JSON.stringify(map.to)}`);
  }
  if (toUrl.protocol !== 'https:' || toUrl.origin !== map.to || map.to !== HEXOKIT_ORIGIN) {
    throw new Error(`redirect map: to must be '${HEXOKIT_ORIGIN}', got ${JSON.stringify(map.to)}`);
  }
  // Deliberately ignore `map.keep`: shll owns /install, /link, and /versions.json
  // locally and must stay resilient when hexokit.com removes /versions.json (W1).
}

function validateRedirects(map) {
  if (!isPlainObject(map.redirects)) {
    throw new Error('redirect map: redirects must be an object');
  }
  for (const [key, value] of Object.entries(map.redirects)) {
    const canonical = canonicalPath(key);
    if (key !== canonical) {
      throw new Error(`redirect map: redirects key '${key}' is not canonical (expected '${canonical}')`);
    }
    if (key.split('/').some((segment) => segment === '.' || segment === '..')) {
      throw new Error(`redirect map: redirects key '${key}' contains a dot segment (path traversal)`);
    }
    if (isLocallyOwned(key)) {
      throw new Error(`redirect map: redirects key '${key}' collides with a locally owned path`);
    }
    if (typeof value !== 'string' || !value.startsWith(`${map.to}/`)) {
      throw new Error(
        `redirect map: redirects['${key}'] is not an absolute URL on ${map.to}: ${JSON.stringify(value)}`,
      );
    }
  }
}

function validateRules(rules) {
  if (!Array.isArray(rules) || rules.length === 0) {
    throw new Error('redirect map: rules must be a non-empty array');
  }
  for (const rule of rules) {
    if (!Array.isArray(rule) || rule.length !== 2 || typeof rule[0] !== 'string' || typeof rule[1] !== 'string') {
      throw new Error(`redirect map: rules entries must be [string, string] pairs, got ${JSON.stringify(rule)}`);
    }
    try {
      new RegExp(rule[0]);
    } catch {
      throw new Error(`redirect map: rules regex does not compile: ${JSON.stringify(rule[0])}`);
    }
  }
  const last = rules[rules.length - 1];
  if (last[0] !== '^(/.*)$' || last[1] !== '$1') {
    throw new Error(
      `redirect map: rules must end with the identity catch-all ['^(/.*)$', '$1'], got ${JSON.stringify(last)}`,
    );
  }
}

/**
 * Validate a redirect map fetched from hexokit.com. Ignores `map.keep`, rejects
 * collisions with locally owned paths, and checks the rules equivalence invariant.
 */
export function validateMap(map) {
  validateMapHeader(map);
  validateRedirects(map);
  validateRules(map.rules);
  for (const [key, value] of Object.entries(map.redirects)) {
    const derived = map.to + applyRules(map.rules, key);
    if (derived !== value) {
      throw new Error(
        `redirect map: equivalence invariant broken for key '${key}': rules derive '${derived}', map says '${value}'`,
      );
    }
  }
}

/** Parse non-blank, non-comment canonical page paths from `shll-ai-paths.txt`. */
function parseFloorPaths(floorText) {
  const paths = new Set(['/']);
  for (const line of floorText.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (trimmed === '' || trimmed.startsWith('#')) continue;
    const p = canonicalPath(trimmed);
    if (isLocallyOwned(p) || isFileLike(p)) continue;
    paths.add(p);
  }
  return [...paths].sort();
}

/**
 * Synthesize a fallback redirect map from committed `shll-ai-paths.txt` when
 * hexokit.com/shll-ai-redirects.json is unavailable or invalid.
 */
export function buildFallbackMap(floorText, to = HEXOKIT_ORIGIN, rules = DEFAULT_REDIRECT_RULES) {
  const redirects = {};
  for (const p of parseFloorPaths(floorText)) {
    redirects[p] = to + applyRules(rules, p);
  }
  return {
    schema: MAP_SCHEMA,
    from: SHLL_AI_ORIGIN,
    to,
    keep: [],
    redirects,
    rules: rules.map(([src, rep]) => [src, rep]),
  };
}

/**
 * Ensure every non-file-like, non-owned floor path has a redirect entry.
 * Returns a new map object and the list of supplemented paths (empty when the
 * fetched map already covered the entire floor).
 */
export function mergeFloorPaths(map, floorText) {
  const redirects = { ...map.redirects };
  const supplemented = [];
  for (const p of parseFloorPaths(floorText)) {
    if (redirects[p] === undefined) {
      redirects[p] = map.to + applyRules(map.rules, p);
      supplemented.push(p);
    }
  }
  return { map: { ...map, redirects }, supplemented };
}

/** Validate a best-effort text copy (`/llms.txt`, `/llms-full.txt`). */
export function validateAgentCopy(copyPath, text) {
  if (typeof text !== 'string' || text.length === 0 || text.trimStart().startsWith('<')) {
    throw new Error(`agent copy ${copyPath}: empty or HTML body at a text path`);
  }
}

/** Render a permanent redirect stub page for `target`. */
export function renderStub(target) {
  const escaped = escapeHtml(target);
  const jsUrl = JSON.stringify(target).replaceAll('<', '\\u003c');
  return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="0; url=${escaped}">
<link rel="canonical" href="${escaped}">
<title>Moved to hexokit.com</title>
<style>:root{color-scheme:light dark}body{font:16px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;margin:3rem auto;max-width:36rem;padding:0 1rem}a:focus-visible{outline:2px solid currentColor;outline-offset:2px}</style>
</head>
<body>
<p>shll.ai has moved. This page is now at <a href="${escaped}">${escaped}</a>.</p>
<script>location.replace(${jsUrl})</script>
</body>
</html>
`;
}

/** Render the `404.html` catch-all embedding `to`, `rules`, and inline path logic. */
export function render404(to, rules) {
  const mapJson = JSON.stringify({ to, rules }).replaceAll('<', '\\u003c');
  const home = escapeHtml(`${to}/`);
  return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Moved to hexokit.com</title>
<style>:root{color-scheme:light dark}body{font:16px/1.5 ui-monospace,SFMono-Regular,Menlo,monospace;margin:3rem auto;max-width:36rem;padding:0 1rem}a:focus-visible{outline:2px solid currentColor;outline-offset:2px}</style>
</head>
<body>
<p>shll.ai has moved to hexokit.com. This page is now at <a id="target" href="${home}">${home}</a>.</p>
<script>
const MAP = ${mapJson};
${canonicalPath.toString()}
${applyRules.toString()}
const target = MAP.to + applyRules(MAP.rules, location.pathname) + location.search + location.hash;
const link = document.getElementById('target');
link.href = target;
link.textContent = target;
location.replace(target);
</script>
</body>
</html>
`;
}

/** Render RFC 9116 `/.well-known/security.txt` canonicalized to `https://shll.ai`. */
export function renderSecurityTxt(now = new Date()) {
  const expires = new Date(now);
  expires.setUTCMonth(expires.getUTCMonth() + SECURITY_EXPIRY_MONTHS);
  return [
    'Contact: https://github.com/shllai/.github/security/advisories/new',
    `Expires: ${expires.toISOString()}`,
    'Canonical: https://shll.ai/.well-known/security.txt',
    'Policy: https://github.com/shllai/.github/blob/main/SECURITY.md',
    'Preferred-Languages: en',
    '',
  ].join('\n');
}
