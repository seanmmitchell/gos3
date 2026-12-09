// PR evidence check (see CONTRIBUTING.md, "Screenshots and recordings").
//  1. A PR may not add or change image or video files outside allowMedia.
//  2. A PR that touches uiPaths must attach 1 to 5 previews to its description,
//     unless the "No rendered UI change" box is ticked.
// The config comes from --config (the base branch's copy in CI). The PR's own copy may
// only add exact paths to allowMedia, for files the PR itself adds or changes, so a new
// documentation picture is listed in the same PR and judged by its review.
// Usage: node .github/scripts/pr-evidence.mjs --repo owner/name --pr 123 [--config path]
// Needs gh with a token that can read the pull request. No npm dependencies.
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

export const MAX_PREVIEWS = 5;
// Raster images and video. SVG is left out: it is source, like the icons an app ships.
const MEDIA = /\.(png|jpe?g|gif|webp|avif|bmp|tiff?|ico|apng|heic|mp4|mov|webm|mkv|m4v|avi|mpe?g|ogv)$/i;
const ATTACHMENT_HOSTS = ['user-images.githubusercontent.com', 'private-user-images.githubusercontent.com'];
const CONFIG_PATH = '.github/pr-evidence.json';

// Glob to RegExp: "**" crosses directories, "*" and "?" do not, "{a,b}" is alternation.
export function globToRegExp(glob) {
  let re = '';
  let braces = 0;
  for (let i = 0; i < glob.length; i++) {
    const c = glob[i];
    if (c === '*' && glob[i + 1] === '*') {
      i++;
      if (glob[i + 1] === '/') { i++; re += '(?:.*/)?'; } else re += '.*';
    } else if (c === '*') re += '[^/]*';
    else if (c === '?') re += '[^/]';
    else if (c === '{') { braces++; re += '(?:'; }
    else if (c === '}' && braces) { braces--; re += ')'; }
    else if (c === ',' && braces) re += '|';
    else re += c.replace(/[.+^$(){}|[\]\\]/g, '\\$&');
  }
  return new RegExp(`^${re}$`);
}

export const matchesAny = (path, globs) => globs.some((g) => globToRegExp(g).test(path));
export const isMedia = (path) => MEDIA.test(path);

// Files is the GitHub "list pull request files" payload.
export function committedMedia(files, allowMedia) {
  return files
    .filter((f) => f.status !== 'removed' && isMedia(f.filename) && !matchesAny(f.filename, allowMedia))
    .map((f) => f.filename);
}

export function uiChanges(files, uiPaths) {
  return files
    .flatMap((f) => [f.filename, f.previous_filename].filter(Boolean))
    .filter((path) => matchesAny(path, uiPaths));
}

// allowMedia entries the PR's own config adds that name, exactly, a file the PR adds or changes.
export function prAllowed(files, base, head) {
  const touched = new Set(files.filter((f) => f.status !== 'removed').map((f) => f.filename));
  return (head?.allowMedia ?? []).filter((p) => touched.has(p) && !base.allowMedia.includes(p));
}

function isAttachment(src) {
  let url;
  try { url = new URL(src.replaceAll('&amp;', '&')); } catch { return null; }
  const host = url.hostname;
  const attached = (host === 'github.com' && /^\/user-attachments\/assets\/[^/]+\/?$/.test(url.pathname))
    || ATTACHMENT_HOSTS.includes(host)
    || (host === 'github.com' && /^\/[^/]+\/[^/]+\/assets\/\d+\/[^/]+$/.test(url.pathname));
  return attached ? `${host}${url.pathname}` : null;
}

// Counts distinct images and videos attached to the rendered (HTML) description.
export function countPreviews(html) {
  const seen = new Set();
  for (const [, tag] of (html ?? '').matchAll(/<(?:img|video|source)\b([^>]*)>/gi)) {
    for (const [, src] of tag.matchAll(/\b(?:src|data-canonical-src)="([^"]+)"/gi)) {
      const key = isAttachment(src);
      if (key) { seen.add(key); break; }
    }
  }
  return seen.size;
}

export const optedOut = (body) => /^\s*[-*] \[[xX]\] No rendered UI change\b/m.test(body ?? '');

export function evaluate({ files, body, html, config }) {
  const errors = [];
  const notes = [];
  if (files.length === 0) errors.push('the pull request lists no changed files; refusing to pass an empty diff');
  const media = committedMedia(files, config.allowMedia);
  if (media.length) {
    errors.push(`screenshots and recordings must be attached to the PR, not committed: ${media.join(', ')}`);
  }
  const ui = uiChanges(files, config.uiPaths);
  const previews = countPreviews(html);
  if (previews > MAX_PREVIEWS) {
    errors.push(`${previews} previews attached; keep the ${MAX_PREVIEWS} most critical`);
  } else if (ui.length && previews === 0) {
    if (optedOut(body)) notes.push(`UI paths changed (${ui.length}), "No rendered UI change" is ticked`);
    else errors.push(`UI paths changed (${ui.slice(0, 5).join(', ')}${ui.length > 5 ? ', ...' : ''}) but the description has no attached preview. Attach 1-${MAX_PREVIEWS} with \`gh pr edit --attach\`, or tick "No rendered UI change"`);
  } else if (ui.length) notes.push(`UI paths changed (${ui.length}); ${previews} preview(s) attached`);
  return { errors, notes };
}

function ghCli(args) {
  return execFileSync('gh', args, { encoding: 'utf8', maxBuffer: 64 * 1024 * 1024, stdio: ['ignore', 'pipe', 'pipe'] });
}

export function main(argv, { gh = ghCli, log = console.log, error = console.error } = {}) {
  const opt = (name, fallback) => {
    const i = argv.indexOf(`--${name}`);
    return i >= 0 ? argv[i + 1] : fallback;
  };
  const repo = opt('repo', process.env.GITHUB_REPOSITORY);
  const pr = opt('pr', process.env.PR_NUMBER);
  if (!repo || !/^\d+$/.test(pr ?? '')) {
    error(`usage: pr-evidence.mjs --repo owner/name --pr <number> [--config ${CONFIG_PATH}]`);
    return 2;
  }
  const base = JSON.parse(readFileSync(opt('config', CONFIG_PATH), 'utf8'));
  const files = JSON.parse(gh(['api', '--paginate', '--slurp', `repos/${repo}/pulls/${pr}/files?per_page=100`])).flat();
  const pull = JSON.parse(gh(['api', '-H', 'Accept: application/vnd.github.full+json', `repos/${repo}/pulls/${pr}`]));
  let head = null;
  if (files.some((f) => f.filename === CONFIG_PATH && f.status !== 'removed')) {
    head = JSON.parse(gh(['api', '-H', 'Accept: application/vnd.github.raw+json', `repos/${repo}/contents/${CONFIG_PATH}?ref=${pull.head.sha}`]));
  }
  const added = prAllowed(files, base, head);
  if (added.length) log(`pr-evidence: this PR allowlists ${added.join(', ')}; the review decides whether the page needs it`);
  const config = { uiPaths: base.uiPaths, allowMedia: [...base.allowMedia, ...added] };
  const { errors, notes } = evaluate({ files, body: pull.body, html: pull.body_html, config });
  for (const n of notes) log(`pr-evidence: ${n}`);
  for (const e of errors) error(`pr-evidence: ${e}`);
  if (!errors.length) log(`pr-evidence: OK (${files.length} files)`);
  return errors.length ? 1 : 0;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) process.exit(main(process.argv.slice(2)));
