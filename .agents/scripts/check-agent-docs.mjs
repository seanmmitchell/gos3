// Checks the agent docs and review-loop files stay small, routed and linked.
// Usage: node .agents/scripts/check-agent-docs.mjs   (no dependencies)
import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..');
const errors = [];
const fail = (msg) => errors.push(msg);
const read = (path) => readFileSync(join(root, path), 'utf8').replaceAll('\r\n', '\n');
const frontmatter = (text, key) => text.match(new RegExp(`^${key}: (.+)$`, 'm'))?.[1];

for (const path of ['AGENTS.md', 'CLAUDE.md', 'LLM.md', 'CONTRIBUTING.md']) {
  if (!existsSync(join(root, path))) fail(`${path} is missing`);
}
if (errors.length === 0) {
  const agents = read('AGENTS.md');
  if (read('CLAUDE.md') !== agents) fail('CLAUDE.md must be an exact copy of AGENTS.md');
  if (Buffer.byteLength(agents) > 1024) fail('AGENTS.md must stay under 1 KiB: it only routes');
  for (const target of ['LLM.md', 'CONTRIBUTING.md']) {
    if (!agents.includes(`](${target})`)) fail(`AGENTS.md must link to ${target}`);
  }
  const sections = [...read('LLM.md').matchAll(/^## (.+)$/gm)].map((m) => m[1].trim());
  if (sections[0] !== 'Start here' || sections[1] !== 'What NOT to Do') {
    fail('LLM.md must open with "## Start here" then "## What NOT to Do"');
  }
}

const shared = '.agents/skills/review-loop/SKILL.md';
const stub = '.claude/skills/review-loop/SKILL.md';
for (const key of ['name', 'description']) {
  const a = frontmatter(read(shared), key);
  if (!a || a !== frontmatter(read(stub), key)) fail(`${stub} ${key} must match ${shared}`);
}
if (!read(stub).includes(`../../../${shared}`)) fail(`${stub} must forward to ${shared}`);
for (const adapter of ['.claude/agents/reviewer.md', '.codex/agents/reviewer.toml']) {
  if (!read(adapter).includes('.agents/review/reviewer.md')) fail(`${adapter} must point at .agents/review/reviewer.md`);
}

const config = JSON.parse(read('.github/pr-evidence.json'));
for (const key of ['uiPaths', 'allowMedia']) {
  if (!Array.isArray(config[key]) || !config[key].every((p) => typeof p === 'string')) {
    fail(`.github/pr-evidence.json: ${key} must be an array of strings`);
  }
}

// Every relative link an agent might follow must resolve.
const docs = ['AGENTS.md', 'CLAUDE.md', 'LLM.md', 'CONTRIBUTING.md'];
const walk = (dir) => {
  if (!existsSync(join(root, dir))) return;
  for (const entry of readdirSync(join(root, dir), { withFileTypes: true })) {
    const path = `${dir}/${entry.name}`;
    if (entry.isDirectory()) walk(path);
    else if (path.endsWith('.md')) docs.push(path);
  }
};
['.agents', '.claude/skills', '.claude/agents'].forEach(walk);
for (const doc of docs) {
  const text = read(doc).replace(/```[\s\S]*?```/g, '');
  for (const m of text.matchAll(/\]\((?:<([^>]+)>|([^)\s]+))(?:\s+"[^"]*")?\)/g)) {
    const href = m[1] ?? m[2];
    const target = href.split('#')[0];
    if (!target || /^[a-z][a-z0-9+.-]*:/i.test(target)) continue;
    if (!existsSync(resolve(root, dirname(doc), target))) fail(`${doc}: broken link ${href}`);
  }
}

if (errors.length) {
  for (const msg of errors) console.error(`agent docs: ${msg}`);
  process.exit(1);
}
console.log(`agent docs: routing, review-loop adapters and ${docs.length} documents' links OK`);
