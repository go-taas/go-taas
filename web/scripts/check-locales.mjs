#!/usr/bin/env node
// Locale parity check: every key in the Chinese catalogue must exist in the
// English catalogue and vice versa. A missing key renders as a bare key in
// one language, which is what this check prevents.
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const KEY = /^\s*'([^']+)':/gm;

function keysOf(file) {
  return new Set([...readFileSync(join(root, file), 'utf8').matchAll(KEY)].map((m) => m[1]));
}

const zh = keysOf('src/locales/zh.ts');
const en = keysOf('src/locales/en.ts');
const missingInEn = [...zh].filter((k) => !en.has(k)).sort();
const missingInZh = [...en].filter((k) => !zh.has(k)).sort();

if (missingInEn.length || missingInZh.length) {
  if (missingInEn.length) console.error('missing in en.ts:\n  ' + missingInEn.join('\n  '));
  if (missingInZh.length) console.error('missing in zh.ts:\n  ' + missingInZh.join('\n  '));
  process.exit(1);
}
console.log(`locale parity ok (${zh.size} keys)`);
