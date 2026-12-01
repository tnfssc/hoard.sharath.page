// node --test skills/hoard-app/validate.test.mjs
// Runs the cases shared with the Go validator (server/internal/cli).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import zlib from 'node:zlib';
import { fileURLToPath } from 'node:url';
import { nodeSyntax, packTarGz, parseTar, validate, walkDir } from './validate.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const casesFile = path.join(here, '../../server/internal/cli/testdata/validate-cases.json');
const { cases } = JSON.parse(fs.readFileSync(casesFile, 'utf8'));

function writeCase(c) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'hoard-case-'));
  const write = (p, body) => {
    fs.mkdirSync(path.dirname(path.join(dir, p)), { recursive: true });
    fs.writeFileSync(path.join(dir, p), body);
  };
  for (const [p, body] of Object.entries(c.files ?? {})) write(p, body);
  for (const [p, target] of Object.entries(c.symlinks ?? {})) fs.symlinkSync(target, path.join(dir, p));
  if (c.generate) for (let i = 0; i < c.generate.count; i++) write(`${c.generate.prefix}${i}.txt`, 'x');
  return dir;
}

const pairs = (issues) => issues.map((i) => [i.code, i.path]).sort((a, b) => (a.join() < b.join() ? -1 : 1));
const sorted = (p) => [...p].sort((a, b) => (a.join() < b.join() ? -1 : 1));

for (const c of cases) {
  test(c.name, () => {
    const dir = writeCase(c);
    try {
      const r = validate(walkDir(dir));
      assert.deepEqual(pairs(r.errors), sorted(c.expect.errors), JSON.stringify(r.errors, null, 1));
      assert.deepEqual(pairs(r.warnings), sorted(c.expect.warnings), JSON.stringify(r.warnings, null, 1));
      assert.deepEqual(r.functions, c.expect.functions);
      if (r.errors.length === 0 && !c.symlinks && !c.generate) {
        // A packed bundle must validate the same as its directory.
        const back = validate(parseTar(zlib.gunzipSync(packTarGz(r))));
        const noHidden = (is) => pairs(is).filter(([code]) => code !== 'hidden_skipped');
        assert.deepEqual(noHidden(back.errors), noHidden(r.errors));
        assert.deepEqual(noHidden(back.warnings), noHidden(r.warnings));
        assert.equal(back.files, r.files);
        assert.equal(back.bytes, r.bytes);
      }
    } finally {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  });
}

test('syntax errors are reported with a line', () => {
  const check = nodeSyntax();
  assert.equal(check('api/a.js', Buffer.from("export default () => new Response('x');")), null);
  assert.match(check('api/a.js', Buffer.from("export default () => new Response('x' ;\n")), /syntax error at line 1/);
});
