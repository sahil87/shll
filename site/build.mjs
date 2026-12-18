#!/usr/bin/env node
/**
 * build.mjs — zero-dependency Node 22 GitHub Pages generator for https://shll.ai
 * (owned by shllai/shll-cli).
 *
 * Fail-closed on shll-owned plumbing (`versions-policy.json`, `scripts/install.sh`,
 * `scripts/link.sh`, and GitHub Releases API latest tags) BEFORE `dist/` is
 * touched so a broken release fetch or truncated script never overwrites live
 * Pages. Best-effort on `hexokit.com` redirects and `/llms*.txt` with graceful
 * fallback to committed `site/fixtures/shll-ai-paths.txt`, and NEVER fetches
 * `map.keep` (`/install`, `/link`, `/versions.json`) from `hexokit.com`.
 *
 * Usage:
 *   node site/build.mjs [--out <dir>] [--origin <url>] [--github-api <url>]
 *                       [--floor <path>] [--policy <path>]
 *                       [--install <path>] [--link <path>]
 */
import { mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  AGENT_ENDPOINTS,
  CNAME,
  FETCH_TIMEOUT_MS,
  GITHUB_API_ORIGIN,
  GITHUB_OWNER,
  HEXOKIT_ORIGIN,
  ROBOTS_TXT,
  buildFallbackMap,
  buildVersionsManifest,
  isFileLike,
  isLocallyOwned,
  mergeFloorPaths,
  render404,
  renderSecurityTxt,
  renderStub,
  uniqueReposFromPolicy,
  validateAgentCopy,
  validateLocalScript,
  validateMap,
  validatePolicy,
} from './lib.mjs';

const SITE_DIR = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(SITE_DIR, '..');

const FLAG_KEYS = {
  '--out': 'out',
  '--origin': 'origin',
  '--github-api': 'githubApi',
  '--floor': 'floor',
  '--policy': 'policy',
  '--install': 'install',
  '--link': 'link',
};

function parseArgs(argv) {
  const args = {
    out: path.join(REPO_ROOT, 'dist'),
    origin: HEXOKIT_ORIGIN,
    githubApi: GITHUB_API_ORIGIN,
    floor: path.join(SITE_DIR, 'fixtures', 'shll-ai-paths.txt'),
    policy: path.join(REPO_ROOT, 'versions-policy.json'),
    install: path.join(REPO_ROOT, 'scripts', 'install.sh'),
    link: path.join(REPO_ROOT, 'scripts', 'link.sh'),
  };
  for (let i = 0; i < argv.length; i += 2) {
    const flag = argv[i];
    const value = argv[i + 1];
    const key = FLAG_KEYS[flag];
    if (!key || value === undefined) {
      throw new Error(
        `usage: node site/build.mjs [--out <dir>] [--origin <url>] [--github-api <url>] [--floor <path>] [--policy <path>] [--install <path>] [--link <path>] — bad argument '${flag}'`,
      );
    }
    args[key] = value;
  }
  args.origin = args.origin.replace(/\/+$/, '');
  args.githubApi = args.githubApi.replace(/\/+$/, '');
  return args;
}

/** GET `url` as raw bytes without following redirects. */
async function fetchStrictBytes(url) {
  const res = await fetch(url, {
    redirect: 'manual',
    signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
  });
  if (!res.ok) {
    throw new Error(`fetch ${url} → HTTP ${res.status}`);
  }
  return new Uint8Array(await res.arrayBuffer());
}

/** Fetch the latest GitHub release tag_name for `shllai/<repo>` (fail-closed). */
async function fetchLatestReleaseTag(githubApi, repo, token) {
  const url = `${githubApi}/repos/${GITHUB_OWNER}/${repo}/releases/latest`;
  const headers = {
    Accept: 'application/vnd.github+json',
    'User-Agent': 'shll-pages-build',
  };
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  const res = await fetch(url, {
    headers,
    signal: AbortSignal.timeout(FETCH_TIMEOUT_MS),
  });
  if (!res.ok) {
    throw new Error(`GitHub release fetch ${url} → HTTP ${res.status}`);
  }
  let payload;
  try {
    payload = await res.json();
  } catch {
    throw new Error(`GitHub release fetch ${url} → not valid JSON`);
  }
  if (typeof payload?.tag_name !== 'string' || payload.tag_name.trim() === '') {
    throw new Error(`GitHub release fetch ${url} → missing tag_name`);
  }
  return payload.tag_name;
}

async function fetchAllReleaseTags(githubApi, repos, token) {
  const entries = await Promise.all(
    repos.map(async (repo) => [repo, await fetchLatestReleaseTag(githubApi, repo, token)]),
  );
  return Object.fromEntries(entries);
}

async function resolveRedirectMap(origin, floorText) {
  const url = `${origin}/shll-ai-redirects.json`;
  try {
    const bytes = await fetchStrictBytes(url);
    let parsed;
    try {
      parsed = JSON.parse(new TextDecoder().decode(bytes));
    } catch {
      throw new Error(`fetch ${url} → not valid JSON`);
    }
    validateMap(parsed);
    const { map, supplemented } = mergeFloorPaths(parsed, floorText);
    if (supplemented.length > 0) {
      console.error(
        `warning: supplemented ${supplemented.length} floor path(s) missing from ${url}: ${supplemented.slice(0, 5).join(', ')}`,
      );
    }
    return { map, usedFallback: false };
  } catch (err) {
    console.error(`warning: ${err.message}; falling back to committed floor`);
    return { map: buildFallbackMap(floorText), usedFallback: true };
  }
}

async function fetchAgentCopies(origin, map) {
  // Never fetch locally owned endpoints (/install, /link, /versions.json) or map.keep.
  const candidates = new Set([
    ...AGENT_ENDPOINTS,
    ...Object.keys(map.redirects).filter(isFileLike),
  ]);
  const copyPaths = [...candidates].filter((p) => !isLocallyOwned(p)).sort();

  const decoder = new TextDecoder();
  const copies = new Map();
  await Promise.all(
    copyPaths.map(async (copyPath) => {
      try {
        const bytes = await fetchStrictBytes(origin + copyPath);
        validateAgentCopy(copyPath, decoder.decode(bytes));
        copies.set(copyPath, bytes);
      } catch (err) {
        console.error(`warning: skipping ${copyPath} (${err.message})`);
      }
    }),
  );
  return copies;
}

async function emitSite({ out, installBytes, linkBytes, manifest, map, agentCopies }) {
  await rm(out, { recursive: true, force: true });
  await mkdir(out, { recursive: true });

  await writeFile(path.join(out, 'CNAME'), `${CNAME}\n`);
  await writeFile(path.join(out, 'install'), installBytes);
  await writeFile(path.join(out, 'link'), linkBytes);
  await writeFile(path.join(out, 'versions.json'), `${JSON.stringify(manifest, null, 2)}\n`);

  let stubs = 0;
  for (const [key, target] of Object.entries(map.redirects)) {
    if (isFileLike(key) || isLocallyOwned(key)) continue;
    const dest = key === '/' ? path.join(out, 'index.html') : path.join(out, key.slice(1), 'index.html');
    await mkdir(path.dirname(dest), { recursive: true });
    await writeFile(dest, renderStub(target));
    stubs += 1;
  }

  for (const [copyPath, bytes] of agentCopies) {
    const dest = path.join(out, copyPath.slice(1));
    await mkdir(path.dirname(dest), { recursive: true });
    await writeFile(dest, bytes);
  }

  await writeFile(path.join(out, '404.html'), render404(map.to, map.rules));
  await writeFile(path.join(out, 'robots.txt'), ROBOTS_TXT);
  await mkdir(path.join(out, '.well-known'), { recursive: true });
  await writeFile(path.join(out, '.well-known', 'security.txt'), renderSecurityTxt());

  return { stubs, tools: Object.keys(manifest.tools).length, agentCopies: agentCopies.size };
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  const decoder = new TextDecoder();

  // 1. Fail-closed local inputs (validated before any network calls or disk writes).
  const [policyText, installBytes, linkBytes, floorText] = await Promise.all([
    readFile(args.policy, 'utf8'),
    readFile(args.install),
    readFile(args.link),
    readFile(args.floor, 'utf8'),
  ]);

  let rawPolicy;
  try {
    rawPolicy = JSON.parse(policyText);
  } catch {
    throw new Error(`${args.policy}: not valid JSON`);
  }
  const policy = validatePolicy(rawPolicy);
  validateLocalScript('/install', decoder.decode(installBytes));
  validateLocalScript('/link', decoder.decode(linkBytes));

  // 2. Fail-closed GitHub Releases API resolution for versions.json.
  const repos = uniqueReposFromPolicy(policy);
  const token = (process.env.GITHUB_TOKEN ?? '').trim();
  const latestByRepo = await fetchAllReleaseTags(args.githubApi, repos, token);
  const manifest = buildVersionsManifest(policy, latestByRepo);

  // 3. Best-effort hexokit.com redirects + agent endpoints (graceful fallback).
  const { map, usedFallback } = await resolveRedirectMap(args.origin, floorText);
  const agentCopies = await fetchAgentCopies(args.origin, map);

  // 4. Emit validated site into `args.out`.
  const counts = await emitSite({
    out: args.out,
    installBytes,
    linkBytes,
    manifest,
    map,
    agentCopies,
  });

  console.log(
    `built shll.ai: ${counts.tools} tools, ${counts.stubs} stubs, ${counts.agentCopies} agent copies${usedFallback ? ' (fallback map)' : ''}`,
  );
}

main().catch((err) => {
  console.error(`build failed: ${err.message}`);
  process.exit(1);
});
