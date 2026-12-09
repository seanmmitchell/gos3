import assert from 'node:assert/strict';
import { mkdtempSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { committedMedia, countPreviews, evaluate, globToRegExp, main, optedOut, prAllowed, uiChanges } from './pr-evidence.mjs';

const img = (src) => `<a href="${src}"><img src="${src}" alt="x" style="max-width: 100%;"></a>`;
const A = 'https://github.com/user-attachments/assets/0f5c1c7e-1111-4a4a-9b9b-aaaaaaaaaaaa';
const B = 'https://private-user-images.githubusercontent.com/123/456-bbbb.png?jwt=abc&amp;x=1';
const config = { uiPaths: ['web/app/**', 'extension/popup.{html,js}'], allowMedia: ['web/public/logo.png', 'docs/shots/*.png'] };
const previews = (n) => Array.from({ length: n }, (_, i) => img(`${A.slice(0, -2)}${String(i).padStart(2, '0')}`)).join('');

test('globs', () => {
  assert.ok(globToRegExp('web/app/**').test('web/app/pages/a.vue'));
  assert.ok(!globToRegExp('web/app/**').test('web/application.ts'));
  assert.ok(globToRegExp('**/*.svg').test('a/b/c.svg'));
  assert.ok(globToRegExp('**/*.svg').test('c.svg'));
  assert.ok(globToRegExp('web/*.config.ts').test('web/nuxt.config.ts'));
  assert.ok(!globToRegExp('web/*.config.ts').test('web/x/nuxt.config.ts'));
  assert.ok(globToRegExp('extension/popup.{html,js}').test('extension/popup.js'));
  assert.ok(!globToRegExp('extension/popup.{html,js}').test('extension/popup.css'));
  assert.ok(globToRegExp('a.b').test('a.b') && !globToRegExp('a.b').test('axb'));
  assert.ok(globToRegExp('a?c').test('abc') && !globToRegExp('a?c').test('a/c'));
  assert.ok(!globToRegExp('docs/a.png').test('docs/a.png.bak'));
});

test('committed media outside the allowlist fails, removals pass', () => {
  const files = [
    { filename: 'docs/shot.PNG', status: 'added' },
    { filename: 'web/public/logo.png', status: 'modified' },
    { filename: 'docs/old.png', status: 'removed' },
    { filename: 'clip.webm', status: 'renamed', previous_filename: 'old.webm' },
    { filename: 'notes.png.txt', status: 'added' },
    { filename: 'main.go', status: 'modified' },
  ];
  assert.deepEqual(committedMedia(files, config.allowMedia), ['docs/shot.PNG', 'clip.webm']);
});

test('UI paths match old and new names', () => {
  const files = [{ filename: 'web/x.ts', status: 'renamed', previous_filename: 'web/app/x.ts' }, { filename: 'go.mod', status: 'modified' }];
  assert.deepEqual(uiChanges(files, config.uiPaths), ['web/app/x.ts']);
});

test('a PR may allowlist only exact paths it adds', () => {
  const files = [{ filename: 'docs/new.png', status: 'added' }, { filename: 'docs/gone.png', status: 'removed' }];
  const head = { allowMedia: ['docs/new.png', 'docs/gone.png', 'docs/**', 'other.png', 'web/public/logo.png'] };
  assert.deepEqual(prAllowed(files, config, head), ['docs/new.png']);
  assert.deepEqual(prAllowed(files, config, null), []);
});

test('previews count attachments only, once each', () => {
  assert.equal(countPreviews(img(A) + img(A)), 1);
  assert.equal(countPreviews(img(A) + img(B)), 2);
  assert.equal(countPreviews(`<video src="${A}" controls></video>`), 1);
  assert.equal(countPreviews(img('https://github.com/owner/repo/assets/123/abc-def')), 1);
  assert.equal(countPreviews(img('https://example.com/a.png')), 0);
  assert.equal(countPreviews(img('https://example.com/user-attachments/assets/abc')), 0);
  assert.equal(countPreviews(img('https://github.com/o/r/raw/main/docs/a.png')), 0);
  assert.equal(countPreviews(img('https://raw.githubusercontent.com/o/r/main/a.png')), 0);
  assert.equal(countPreviews('<img class="emoji" src="https://github.githubassets.com/images/icons/emoji/x.png">'), 0);
  assert.equal(countPreviews(`<a href="${A}">link only</a>`), 0);
  assert.equal(countPreviews(undefined), 0);
});

test('opt-out box', () => {
  assert.ok(optedOut('## UI evidence\n- [x] No rendered UI change'));
  assert.ok(optedOut('- [X] No rendered UI change: a reducer only'));
  assert.ok(!optedOut('- [ ] No rendered UI change'));
  assert.ok(!optedOut('text - [x] No rendered UI change'));
  assert.ok(!optedOut('- [x] No rendered UI changes yet'));
});

test('evaluate', () => {
  const ui = [{ filename: 'web/app/pages/index.vue', status: 'modified' }];
  assert.equal(evaluate({ files: ui, body: '', html: '', config }).errors.length, 1);
  assert.deepEqual(evaluate({ files: ui, body: '', html: img(A), config }).errors, []);
  assert.deepEqual(evaluate({ files: ui, body: '', html: previews(5), config }).errors, []);
  assert.match(evaluate({ files: ui, body: '', html: previews(6), config }).errors[0], /keep the 5 most critical/);
  assert.match(evaluate({ files: [{ filename: 'main.go', status: 'modified' }], body: '', html: previews(6), config }).errors[0], /keep the 5 most critical/);
  assert.deepEqual(evaluate({ files: ui, body: '- [x] No rendered UI change', html: '', config }).errors, []);
  assert.deepEqual(evaluate({ files: [{ filename: 'main.go', status: 'modified' }], body: '', html: '', config }).errors, []);
  assert.match(evaluate({ files: [], body: '', html: '', config }).errors[0], /no changed files/);
});

test('main reads paginated files, merges the PR allowlist and sets the exit code', () => {
  const dir = mkdtempSync(join(tmpdir(), 'pr-evidence-'));
  const cfg = join(dir, 'base.json');
  writeFileSync(cfg, JSON.stringify(config));
  const run = (pages, { body = '', html = '', head = null } = {}) => {
    const calls = [];
    const gh = (args) => {
      calls.push(args.at(-1));
      if (args.includes('--slurp')) return JSON.stringify(pages);
      if (args.at(-1).includes('/contents/')) return JSON.stringify(head);
      return JSON.stringify({ body, body_html: html, head: { sha: 'abc123' } });
    };
    const out = [];
    const code = main(['--repo', 'o/r', '--pr', '7', '--config', cfg], { gh, log: (m) => out.push(m), error: (m) => out.push(m) });
    return { code, out, calls };
  };
  const shot = { filename: 'docs/new.png', status: 'added' };
  const cfgFile = { filename: '.github/pr-evidence.json', status: 'modified' };
  assert.equal(run([[{ filename: 'main.go', status: 'modified' }], [shot]]).code, 1, 'media on page 2 is found');
  assert.equal(run([[{ filename: 'main.go', status: 'modified' }]]).code, 0);
  const allowed = run([[shot, cfgFile]], { head: { uiPaths: [], allowMedia: ['docs/new.png'] } });
  assert.equal(allowed.code, 0);
  assert.ok(allowed.calls.some((c) => c.endsWith('?ref=abc123')));
  assert.equal(run([[shot]], { head: { allowMedia: ['docs/new.png'] } }).code, 1, 'config not in the diff: head copy ignored');
  const ui = { filename: 'web/app/page.vue', status: 'modified' };
  const loose = run([[shot, ui, cfgFile]], { head: { uiPaths: [], allowMedia: ['docs/**'] } });
  assert.equal(loose.code, 1, 'the PR copy cannot add globs or drop uiPaths');
  assert.equal(loose.out.filter((m) => /not committed|no attached preview/.test(m)).length, 2);
  assert.equal(main([], { gh: () => '[]', error: () => {} }), 2);
});
